package apikey

import (
	"crypto/rand"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"github.com/sunshow/siphongear/internal/store/models"
)

const (
	ScopeRead = "read"
	ScopePush = "push"
)

const (
	tokenPrefix    = "sg_"
	prefixLen      = 8
	secretLen      = 32
	bcryptCost     = 10
	lastUsedThrott = time.Minute
)

// alphabet excludes 0/1/I/O for human readability.
const alphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"

// Generated represents a freshly generated key with its plaintext.
// Plaintext is only ever exposed at creation/rotation time.
type Generated struct {
	Prefix     string
	Secret     string
	SecretHash string
	Plaintext  string
}

// Generate creates a brand new (prefix, secret, hash, plaintext) tuple.
func Generate() (*Generated, error) {
	prefix, err := randomString(prefixLen)
	if err != nil {
		return nil, err
	}
	secret, err := randomString(secretLen)
	if err != nil {
		return nil, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(secret), bcryptCost)
	if err != nil {
		return nil, err
	}
	return &Generated{
		Prefix:     prefix,
		Secret:     secret,
		SecretHash: string(hash),
		Plaintext:  tokenPrefix + prefix + "_" + secret,
	}, nil
}

func randomString(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	out := make([]byte, n)
	for i, b := range buf {
		out[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(out), nil
}

// Parse splits a token into (prefix, secret).
func Parse(token string) (prefix, secret string, ok bool) {
	token = strings.TrimSpace(token)
	if !strings.HasPrefix(token, tokenPrefix) {
		return "", "", false
	}
	rest := token[len(tokenPrefix):]
	idx := strings.Index(rest, "_")
	if idx <= 0 || idx == len(rest)-1 {
		return "", "", false
	}
	return rest[:idx], rest[idx+1:], true
}

// MaskedPrefix renders a prefix for UI display: "sg_AB3KXXXX…" -> "sg_AB3K…"
// We just expose the raw prefix; this helper is for completeness.
func MaskedPrefix(prefix string) string {
	if prefix == "" {
		return ""
	}
	return tokenPrefix + prefix + "..."
}

// Verifier wraps DB lookup + bcrypt verification + throttled last_used_at writes.
type Verifier struct {
	db        *gorm.DB
	mu        sync.Mutex
	lastWrite map[uint]time.Time
}

func NewVerifier(db *gorm.DB) *Verifier {
	return &Verifier{db: db, lastWrite: map[uint]time.Time{}}
}

var (
	ErrInvalid  = errors.New("invalid api key")
	ErrDisabled = errors.New("api key disabled")
)

// Verify resolves a token to a usable APIKey row, or returns ErrInvalid / ErrDisabled.
// Side effect: schedules a throttled async update of LastUsedAt.
func (v *Verifier) Verify(token string) (*models.APIKey, error) {
	prefix, secret, ok := Parse(token)
	if !ok {
		return nil, ErrInvalid
	}
	var row models.APIKey
	if err := v.db.Where("prefix = ?", prefix).First(&row).Error; err != nil {
		return nil, ErrInvalid
	}
	if err := bcrypt.CompareHashAndPassword([]byte(row.SecretHash), []byte(secret)); err != nil {
		return nil, ErrInvalid
	}
	if !row.Enabled {
		return nil, ErrDisabled
	}
	v.touch(row.ID)
	return &row, nil
}

func (v *Verifier) touch(id uint) {
	now := time.Now()
	v.mu.Lock()
	last := v.lastWrite[id]
	if now.Sub(last) < lastUsedThrott {
		v.mu.Unlock()
		return
	}
	v.lastWrite[id] = now
	v.mu.Unlock()
	go func() {
		_ = v.db.Model(&models.APIKey{}).
			Where("id = ?", id).
			Update("last_used_at", now).Error
	}()
}

func isKnownScope(s string) bool {
	return s == ScopeRead || s == ScopePush
}

// ParseScopes splits the persisted CSV scopes; an empty string defaults to
// ["read"] so legacy API keys remain read-only.
func ParseScopes(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []string{ScopeRead}
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, p := range parts {
		s := strings.ToLower(strings.TrimSpace(p))
		if !isKnownScope(s) {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	if len(out) == 0 {
		return []string{ScopeRead}
	}
	return out
}

// ValidateAndFormatScopes validates user-supplied scopes and returns the
// canonical CSV string. An empty slice defaults to "read".
func ValidateAndFormatScopes(scopes []string) (string, error) {
	if len(scopes) == 0 {
		return ScopeRead, nil
	}
	out := make([]string, 0, len(scopes))
	seen := make(map[string]struct{}, len(scopes))
	for _, raw := range scopes {
		s := strings.ToLower(strings.TrimSpace(raw))
		if s == "" {
			continue
		}
		if !isKnownScope(s) {
			return "", fmt.Errorf("unknown scope %q (want read or push)", raw)
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	if len(out) == 0 {
		return "", errors.New("at least one scope is required")
	}
	return strings.Join(out, ","), nil
}

// HasScope reports whether the API key grants the requested scope.
func HasScope(key *models.APIKey, want string) bool {
	if key == nil {
		return false
	}
	for _, s := range ParseScopes(key.Scopes) {
		if s == want {
			return true
		}
	}
	return false
}

// ParseCollectorIDs parses a CSV list of collector IDs. Empty means unrestricted.
func ParseCollectorIDs(raw string) []uint {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []uint{}
	}
	parts := strings.Split(raw, ",")
	out := make([]uint, 0, len(parts))
	seen := make(map[uint]struct{}, len(parts))
	for _, p := range parts {
		t := strings.TrimSpace(p)
		if t == "" {
			continue
		}
		n, err := strconv.ParseUint(t, 10, 64)
		if err != nil || n == 0 {
			continue
		}
		id := uint(n)
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// FormatCollectorIDs formats collector IDs into a deduplicated CSV string.
func FormatCollectorIDs(ids []uint) string {
	if len(ids) == 0 {
		return ""
	}
	parts := make([]string, 0, len(ids))
	seen := make(map[uint]struct{}, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		parts = append(parts, strconv.FormatUint(uint64(id), 10))
	}
	return strings.Join(parts, ",")
}

// AllowsCollector reports whether the API key may access the given collector.
// An empty AllowedCollectorIDs grants access to all collectors.
func AllowsCollector(key *models.APIKey, collectorID uint) bool {
	if key == nil || collectorID == 0 {
		return false
	}
	allowed := ParseCollectorIDs(key.AllowedCollectorIDs)
	if len(allowed) == 0 {
		return true
	}
	for _, id := range allowed {
		if id == collectorID {
			return true
		}
	}
	return false
}
