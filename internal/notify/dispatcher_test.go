package notify

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/sunshow/siphongear/internal/crypto"
	"github.com/sunshow/siphongear/internal/events"
	"github.com/sunshow/siphongear/internal/rules"
	"github.com/sunshow/siphongear/internal/store/models"
)

type recordedNotif struct {
	msg Message
}

type mockNotifier struct {
	mu   *sync.Mutex
	sent *[]recordedNotif
	ch   chan struct{}
}

func (m *mockNotifier) Type() string { return "mock_test_notifier" }
func (m *mockNotifier) Send(ctx context.Context, msg Message) error {
	m.mu.Lock()
	*m.sent = append(*m.sent, recordedNotif{msg: msg})
	m.mu.Unlock()
	select {
	case m.ch <- struct{}{}:
	default:
	}
	return nil
}

var (
	mockRegOnce sync.Once
	mockMu      sync.Mutex
	mockSent    []recordedNotif
	mockNotify  = make(chan struct{}, 32)
)

func ensureMockNotifier() {
	mockRegOnce.Do(func() {
		Register(Meta{Type: "mock_test_notifier", Description: "test"}, func(payload map[string]any) (Notifier, error) {
			return &mockNotifier{mu: &mockMu, sent: &mockSent, ch: mockNotify}, nil
		})
	})
}

func resetMockSent() {
	mockMu.Lock()
	mockSent = nil
	mockMu.Unlock()
	for {
		select {
		case <-mockNotify:
		default:
			return
		}
	}
}

func waitMockCount(t *testing.T, want int) []recordedNotif {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		mockMu.Lock()
		n := len(mockSent)
		out := append([]recordedNotif(nil), mockSent...)
		mockMu.Unlock()
		if n >= want {
			return out
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %d notifications, got %d (%+v)", want, n, out)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func openDispatcherTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "notify.db") + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(
		&models.Site{},
		&models.Collector{},
		&models.Indicator{},
		&models.ThresholdRule{},
		&models.NotificationChannel{},
		&models.NotificationLog{},
		&models.RuleNotificationState{},
		&models.CollectorAlertState{},
	); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestDispatcherIndicatorRuleOverridesSharedRule(t *testing.T) {
	ensureMockNotifier()
	resetMockSent()

	db := openDispatcherTestDB(t)
	cipher, err := crypto.New("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	encPayload, err := cipher.EncryptString(`{}`)
	if err != nil {
		t.Fatal(err)
	}

	ch := models.NotificationChannel{
		Name:    "mock",
		Type:    "mock_test_notifier",
		Enabled: true,
		Payload: encPayload,
	}
	if err := db.Create(&ch).Error; err != nil {
		t.Fatal(err)
	}

	site := models.Site{Name: "OpenRouter", Tags: "usd"}
	if err := db.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	col := models.Collector{SiteID: site.ID, Name: "openrouter-bal", Enabled: true}
	if err := db.Create(&col).Error; err != nil {
		t.Fatal(err)
	}
	ind := models.Indicator{CollectorID: col.ID, Key: "balance", Name: "Balance", Type: "number", Unit: "USD"}
	if err := db.Create(&ind).Error; err != nil {
		t.Fatal(err)
	}

	// 1) Global rule: balance < 50
	globalRule := models.ThresholdRule{
		Name:             "Global < 50",
		Enabled:          true,
		Priority:         100,
		IndicatorKey:     "balance",
		TargetType:       rules.TargetAll,
		ConditionJSON:    `[{"type":"compare","op":"lt","value":50}]`,
		ActionJSON:       `[{"type":"indicator_color"}]`,
		NotifyChannelIDs: FormatChannelIDs([]uint{ch.ID}),
	}
	if err := db.Create(&globalRule).Error; err != nil {
		t.Fatal(err)
	}

	bus := events.NewBus()
	d := NewDispatcher(db, cipher, bus)
	ctx := context.Background()

	// Run 1: value 30 -> global rule fires alert
	d.handle(ctx, events.Event{
		Type: "run.completed",
		Payload: map[string]any{
			"collector_id": col.ID,
			"run_id":       uint64(1),
			"status":       "success",
			"indicators":   map[string]any{"balance": 30.0},
		},
	})
	sent := waitMockCount(t, 1)
	if sent[0].msg.Severity != SeverityAlert {
		t.Fatalf("expected alert, got %+v", sent[0].msg)
	}

	// 2) Add indicator-specific override rule: balance < 10
	cardRule := models.ThresholdRule{
		Name:              "OpenRouter < 10",
		Enabled:           true,
		Priority:          50,
		IndicatorKey:      "balance",
		TargetType:        rules.TargetIndicator,
		TargetIndicatorID: ind.ID,
		ConditionJSON:     `[{"type":"compare","op":"lt","value":10}]`,
		ActionJSON:        `[{"type":"indicator_color"}]`,
		NotifyChannelIDs:  FormatChannelIDs([]uint{ch.ID}),
	}
	if err := db.Create(&cardRule).Error; err != nil {
		t.Fatal(err)
	}

	resetMockSent()
	// Run 2: value 30 -> card rule is NOT breached (< 10 is false); global rule is overridden and must NOT send alert or spurious recovery!
	d.handle(ctx, events.Event{
		Type: "run.completed",
		Payload: map[string]any{
			"collector_id": col.ID,
			"run_id":       uint64(2),
			"status":       "success",
			"indicators":   map[string]any{"balance": 30.0},
		},
	})
	time.Sleep(100 * time.Millisecond)
	mockMu.Lock()
	if len(mockSent) != 0 {
		t.Fatalf("expected no notification while overridden and OK, got %+v", mockSent)
	}
	mockMu.Unlock()

	// Verify stale global state was cleared
	var globalStateCount int64
	db.Model(&models.RuleNotificationState{}).
		Where("rule_id = ? AND indicator_id = ?", globalRule.ID, ind.ID).
		Count(&globalStateCount)
	if globalStateCount != 0 {
		t.Fatalf("expected overridden global RuleNotificationState to be deleted, count = %d", globalStateCount)
	}

	// Run 3: value 5 -> card rule triggers alert!
	d.handle(ctx, events.Event{
		Type: "run.completed",
		Payload: map[string]any{
			"collector_id": col.ID,
			"run_id":       uint64(3),
			"status":       "success",
			"indicators":   map[string]any{"balance": 5.0},
		},
	})
	sent = waitMockCount(t, 1)
	if sent[0].msg.Severity != SeverityAlert {
		t.Fatalf("expected card rule alert, got %+v", sent[0].msg)
	}

	// Run 4: value 25 -> card rule recovers!
	resetMockSent()
	d.handle(ctx, events.Event{
		Type: "run.completed",
		Payload: map[string]any{
			"collector_id": col.ID,
			"run_id":       uint64(4),
			"status":       "success",
			"indicators":   map[string]any{"balance": 25.0},
		},
	})
	sent = waitMockCount(t, 1)
	if sent[0].msg.Severity != SeverityRecovery {
		t.Fatalf("expected card rule recovery, got %+v", sent[0].msg)
	}

	// 3) Disable card rule and run with healthy value 60 -> no spurious recovery from global rule!
	if err := db.Model(&cardRule).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	resetMockSent()
	d.handle(ctx, events.Event{
		Type: "run.completed",
		Payload: map[string]any{
			"collector_id": col.ID,
			"run_id":       uint64(5),
			"status":       "success",
			"indicators":   map[string]any{"balance": 60.0},
		},
	})
	time.Sleep(100 * time.Millisecond)
	mockMu.Lock()
	if len(mockSent) != 0 {
		t.Fatalf("expected no spurious recovery after disabling override at healthy value, got %+v", mockSent)
	}
	mockMu.Unlock()

	// Run 6: value 30 with card rule still disabled -> global rule resumes cleanly and alerts!
	d.handle(ctx, events.Event{
		Type: "run.completed",
		Payload: map[string]any{
			"collector_id": col.ID,
			"run_id":       uint64(6),
			"status":       "success",
			"indicators":   map[string]any{"balance": 30.0},
		},
	})
	sent = waitMockCount(t, 1)
	if sent[0].msg.Severity != SeverityAlert {
		t.Fatalf("expected global rule alert after override disabled, got %+v", sent[0].msg)
	}
}
