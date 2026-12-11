package api

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/sunshow/siphongear/internal/apikey"
	"github.com/sunshow/siphongear/internal/auth"
	"github.com/sunshow/siphongear/internal/crypto"
	"github.com/sunshow/siphongear/internal/events"
	"github.com/sunshow/siphongear/internal/runner"
	"github.com/sunshow/siphongear/internal/scheduler"
	_ "github.com/sunshow/siphongear/internal/steps"
	"github.com/sunshow/siphongear/internal/store"
	"github.com/sunshow/siphongear/internal/store/models"
)

type pushTestEnv struct {
	db     *gorm.DB
	router *gin.Engine
	jwt    *auth.JWT
}

func setupPushTestEnv(t *testing.T) *pushTestEnv {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "push.db") + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	cipher, err := crypto.New("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	bus := events.NewBus()
	jwtSvc := auth.NewJWT("test-jwt-secret-key", 24)
	r := runner.New(db, cipher, bus, nil, 4)
	sch := scheduler.New(db, r, bus)
	srv := &Server{
		DB:             db,
		JWT:            jwtSvc,
		Cipher:         cipher,
		Runner:         r,
		Scheduler:      sch,
		APIKeyVerifier: apikey.NewVerifier(db),
	}
	return &pushTestEnv{
		db:     db,
		router: NewRouter(srv),
		jwt:    jwtSvc,
	}
}

func (e *pushTestEnv) createAPIKey(t *testing.T, name, scopes, allowedIDs string) string {
	t.Helper()
	gen, err := apikey.Generate()
	if err != nil {
		t.Fatal(err)
	}
	row := models.APIKey{
		Name:                name,
		Prefix:              gen.Prefix,
		SecretHash:          gen.SecretHash,
		Scopes:              scopes,
		AllowedCollectorIDs: allowedIDs,
		Enabled:             true,
	}
	if err := e.db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	return gen.Plaintext
}

func TestPublicPushPermissionsAndDirectMode(t *testing.T) {
	env := setupPushTestEnv(t)

	site := models.Site{Name: "CF Site", BaseURL: "https://cf.example.com"}
	if err := env.db.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	col1 := models.Collector{
		SiteID:       site.ID,
		Name:         "Direct Push Collector",
		ScheduleType: "push",
		Enabled:      true,
	}
	col2 := models.Collector{
		SiteID:       site.ID,
		Name:         "Other Collector",
		ScheduleType: "push",
		Enabled:      true,
	}
	if err := env.db.Create(&col1).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.db.Create(&col2).Error; err != nil {
		t.Fatal(err)
	}
	ind1 := models.Indicator{CollectorID: col1.ID, Key: "balance", Name: "Balance", Type: "number", Unit: "USD"}
	ind2 := models.Indicator{CollectorID: col2.ID, Key: "balance", Name: "Other Balance", Type: "number"}
	if err := env.db.Create(&ind1).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.db.Create(&ind2).Error; err != nil {
		t.Fatal(err)
	}

	legacyReadOnlyKey := env.createAPIKey(t, "legacy-readonly", "", "")
	pushOnlyScopedKey := env.createAPIKey(t, "push-col1", "push", fmt.Sprintf("%d", col1.ID))
	readScopedKey := env.createAPIKey(t, "read-col1", "read", fmt.Sprintf("%d", col1.ID))

	// 1) Legacy read-only key must be rejected with 403 on push.
	{
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/public/collectors/%d/push", col1.ID),
			bytes.NewBufferString(`{"indicators":{"balance":42.5}}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Key", legacyReadOnlyKey)
		w := httptest.NewRecorder()
		env.router.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("legacy read-only push status = %d, want 403; body=%s", w.Code, w.Body.String())
		}
	}

	// 2) Push-only key must be rejected with 403 on GET /api/public/indicators.
	{
		req := httptest.NewRequest(http.MethodGet, "/api/public/indicators", nil)
		req.Header.Set("X-API-Key", pushOnlyScopedKey)
		w := httptest.NewRecorder()
		env.router.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("push-only key GET indicators status = %d, want 403", w.Code)
		}
	}

	// 3) Scoped push key denied on col2 (403), allowed on col1 (200) with numeric string coercion.
	{
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/public/collectors/%d/push", col2.ID),
			bytes.NewBufferString(`{"indicators":{"balance":10}}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Key", pushOnlyScopedKey)
		w := httptest.NewRecorder()
		env.router.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("push to unauthorized collector status = %d, want 403", w.Code)
		}
	}
	{
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/public/collectors/%d/push", col1.ID),
			bytes.NewBufferString(`{"indicators":{"balance":"88.75","extra_unmatched":1}}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Key", pushOnlyScopedKey)
		w := httptest.NewRecorder()
		env.router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("push col1 status = %d, body=%s", w.Code, w.Body.String())
		}
		var resp map[string]any
		if err := sonic.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		inds, _ := resp["indicators"].(map[string]any)
		if inds["balance"] != 88.75 {
			t.Fatalf("coerced balance = %v (%T), want 88.75", inds["balance"], inds["balance"])
		}
	}

	// Verify DataPoint persisted as ValueNum and scoped read key only sees col1.
	var dp models.DataPoint
	if err := env.db.Where("collector_id = ? AND indicator_id = ?", col1.ID, ind1.ID).First(&dp).Error; err != nil {
		t.Fatalf("expected datapoint: %v", err)
	}
	if dp.ValueNum == nil || *dp.ValueNum != 88.75 {
		t.Fatalf("dp.ValueNum = %v, want 88.75", dp.ValueNum)
	}

	{
		req := httptest.NewRequest(http.MethodGet, "/api/public/indicators", nil)
		req.Header.Set("X-API-Key", readScopedKey)
		w := httptest.NewRecorder()
		env.router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("GET indicators status = %d, body=%s", w.Code, w.Body.String())
		}
		var cards []dashboardCard
		if err := sonic.Unmarshal(w.Body.Bytes(), &cards); err != nil {
			t.Fatal(err)
		}
		if len(cards) != 1 || cards[0].CollectorID != col1.ID {
			t.Fatalf("expected only col1 card for scoped read key, got %+v", cards)
		}
	}
}

func TestPublicPushRawHTMLPipelineAndFailureReport(t *testing.T) {
	env := setupPushTestEnv(t)

	pipelineJSON := `{
		"steps": [
			{"kind": "parse.html"},
			{"kind": "extract.css", "config": {
				"mappings": [
					{"name": "balance", "path": "#credits", "type": "number"}
				]
			}}
		]
	}`
	col := models.Collector{
		Name:         "HTML Pipeline Push Collector",
		PipelineJSON: pipelineJSON,
		ScheduleType: "push",
		Enabled:      true,
	}
	if err := env.db.Create(&col).Error; err != nil {
		t.Fatal(err)
	}
	// Note: Indicator is only in DB (not in pipeline_json.indicators), verifying
	// Runner's automatic DB indicator binding as well!
	ind := models.Indicator{CollectorID: col.ID, Key: "balance", Name: "Credits", Type: "number"}
	if err := env.db.Create(&ind).Error; err != nil {
		t.Fatal(err)
	}

	pushKey := env.createAPIKey(t, "html-pusher", "push,read", "")

	// 1) Push raw HTML directly with Content-Type: text/html.
	{
		html := `<html><body><div id="credits">256.5</div></body></html>`
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/public/collectors/%d/push", col.ID),
			bytes.NewBufferString(html))
		req.Header.Set("Content-Type", "text/html; charset=utf-8")
		req.Header.Set("X-API-Key", pushKey)
		w := httptest.NewRecorder()
		env.router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("HTML push status = %d, body=%s", w.Code, w.Body.String())
		}
	}

	var updated models.Collector
	if err := env.db.First(&updated, col.ID).Error; err != nil {
		t.Fatal(err)
	}
	if updated.LastStatus != "success" || updated.LastSuccessAt == nil {
		t.Fatalf("expected success and LastSuccessAt set, got status=%q last_success_at=%v", updated.LastStatus, updated.LastSuccessAt)
	}
	prevSuccessAt := *updated.LastSuccessAt

	var dp models.DataPoint
	if err := env.db.Where("collector_id = ?", col.ID).First(&dp).Error; err != nil {
		t.Fatal(err)
	}
	if dp.ValueNum == nil || *dp.ValueNum != 256.5 {
		t.Fatalf("extracted balance = %v, want 256.5", dp.ValueNum)
	}

	// 2) Push explicit failure report; LastStatus becomes failed while LastSuccessAt is preserved.
	time.Sleep(10 * time.Millisecond)
	{
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/public/collectors/%d/push", col.ID),
			bytes.NewBufferString(`{"status":"failed","error":"Cloudflare Turnstile blocked browser"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Key", pushKey)
		w := httptest.NewRecorder()
		env.router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("failure report status = %d, body=%s", w.Code, w.Body.String())
		}
	}

	if err := env.db.First(&updated, col.ID).Error; err != nil {
		t.Fatal(err)
	}
	if updated.LastStatus != "failed" {
		t.Fatalf("last_status = %q, want failed", updated.LastStatus)
	}
	if updated.LastSuccessAt == nil || !updated.LastSuccessAt.Equal(prevSuccessAt) {
		t.Fatalf("LastSuccessAt changed on failed push: got %v, want %v", updated.LastSuccessAt, prevSuccessAt)
	}

	// 3) Disable collector -> external push gets 409 Conflict, while JWT dry-run still works.
	if err := env.db.Model(&models.Collector{}).Where("id = ?", col.ID).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	{
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/public/collectors/%d/push", col.ID),
			bytes.NewBufferString(`<html><body><div id="credits">300</div></body></html>`))
		req.Header.Set("Content-Type", "text/html")
		req.Header.Set("X-API-Key", pushKey)
		w := httptest.NewRecorder()
		env.router.ServeHTTP(w, req)
		if w.Code != http.StatusConflict {
			t.Fatalf("disabled collector public push status = %d, want 409", w.Code)
		}
	}
	{
		jwtToken, err := env.jwt.Sign(1, "admin")
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/collectors/%d/push?dry_run=1&raw=1", col.ID),
			bytes.NewBufferString(`<html><body><div id="credits">512.25</div></body></html>`))
		req.Header.Set("Content-Type", "text/html")
		req.Header.Set("Authorization", "Bearer "+jwtToken)
		w := httptest.NewRecorder()
		env.router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("UI dry-run push on disabled collector status = %d, body=%s", w.Code, w.Body.String())
		}
		var resp map[string]any
		_ = sonic.Unmarshal(w.Body.Bytes(), &resp)
		inds, _ := resp["indicators"].(map[string]any)
		if inds["balance"] != 512.25 {
			t.Fatalf("dry-run balance = %v, want 512.25", inds["balance"])
		}
	}
}

// Regression test: pushing {"indicators":{"balance":95.98}} (or flat {"balance":95.98})
// to an existing collector that still has fetch.http steps configured in its
// pipeline must NOT execute fetch.http against the upstream site; it must
// directly persist the pushed indicator value.
func TestPublicPushDirectIndicatorsSkipsExistingFetchPipeline(t *testing.T) {
	env := setupPushTestEnv(t)

	upstreamHits := 0
	cfServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits++
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`turnstile verification failed`))
	}))
	defer cfServer.Close()

	pipelineWithFetch := fmt.Sprintf(`{
		"steps": [
			{"kind": "fetch.http", "config": {"method": "GET", "url": %q}},
			{"kind": "parse.json"},
			{"kind": "extract.jsonpath", "config": {
				"mappings": [{"name": "balance", "path": "$.data.balance", "type": "number"}]
			}}
		],
		"indicators": [{"key": "balance"}]
	}`, cfServer.URL)

	col := models.Collector{
		Name:         "ccCode Collector with Legacy Fetch Pipeline",
		PipelineJSON: pipelineWithFetch,
		ScheduleType: "push",
		Enabled:      true,
	}
	if err := env.db.Create(&col).Error; err != nil {
		t.Fatal(err)
	}
	ind := models.Indicator{CollectorID: col.ID, Key: "balance", Name: "Balance", Type: "number", Unit: "USD"}
	if err := env.db.Create(&ind).Error; err != nil {
		t.Fatal(err)
	}

	pushKey := env.createAPIKey(t, "cccode-agent", "push,read", "")

	// 1) Envelope direct push: {"indicators":{"balance":95.98}}
	{
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/public/collectors/%d/push", col.ID),
			bytes.NewBufferString(`{"indicators":{"balance":95.98}}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Key", pushKey)
		w := httptest.NewRecorder()
		env.router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("direct push status = %d, want 200; body=%s", w.Code, w.Body.String())
		}
	}

	// 2) Flat shorthand direct push: {"balance":96.50}
	{
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/public/collectors/%d/push", col.ID),
			bytes.NewBufferString(`{"balance":96.50}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Key", pushKey)
		w := httptest.NewRecorder()
		env.router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("flat direct push status = %d, want 200; body=%s", w.Code, w.Body.String())
		}
	}

	if upstreamHits != 0 {
		t.Fatalf("expected 0 upstream HTTP requests during direct indicator push, got %d", upstreamHits)
	}

	var dps []models.DataPoint
	if err := env.db.Where("collector_id = ? AND indicator_id = ?", col.ID, ind.ID).Order("id asc").Find(&dps).Error; err != nil {
		t.Fatal(err)
	}
	if len(dps) != 2 {
		t.Fatalf("datapoints count = %d, want 2", len(dps))
	}
	if dps[0].ValueNum == nil || *dps[0].ValueNum != 95.98 {
		t.Fatalf("dp[0] = %v, want 95.98", dps[0].ValueNum)
	}
	if dps[1].ValueNum == nil || *dps[1].ValueNum != 96.50 {
		t.Fatalf("dp[1] = %v, want 96.50", dps[1].ValueNum)
	}
}
