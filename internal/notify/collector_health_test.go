package notify

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sunshow/siphongear/internal/crypto"
	"github.com/sunshow/siphongear/internal/events"
	"github.com/sunshow/siphongear/internal/store/models"
)

func TestDispatcherPushStaleAndRecovery(t *testing.T) {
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
		Name:    "mock-stale",
		Type:    "mock_test_notifier",
		Enabled: true,
		Payload: encPayload,
	}
	if err := db.Create(&ch).Error; err != nil {
		t.Fatal(err)
	}

	site := models.Site{Name: "cf-site.example"}
	if err := db.Create(&site).Error; err != nil {
		t.Fatal(err)
	}

	base := time.Now().Add(-2 * time.Hour)
	col := models.Collector{
		SiteID:           site.ID,
		Name:             "CF Protected Balance",
		ScheduleType:     "push",
		StaleTimeout:     "30m",
		NotifyChannelIDs: FormatChannelIDs([]uint{ch.ID}),
		Enabled:          true,
		LastSuccessAt:    &base,
		LastRunAt:        &base,
		LastStatus:       "success",
	}
	if err := db.Create(&col).Error; err != nil {
		t.Fatal(err)
	}

	bus := events.NewBus()
	disp := NewDispatcher(db, cipher, bus)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	disp.Start(ctx)

	// Not stale yet (20m after base < 30m threshold).
	disp.CheckStale(ctx, base.Add(20*time.Minute))
	time.Sleep(30 * time.Millisecond)
	mockMu.Lock()
	if len(mockSent) != 0 {
		mockMu.Unlock()
		t.Fatalf("expected 0 alerts before timeout, got %d", len(mockSent))
	}
	mockMu.Unlock()

	// Past threshold (45m > 30m): should mark collector stale and fire once.
	disp.CheckStale(ctx, base.Add(45*time.Minute))
	sent := waitMockCount(t, 1)
	if !strings.Contains(sent[0].msg.Title, "[ALERT]") || !strings.Contains(sent[0].msg.Title, "Push Stale") {
		t.Fatalf("unexpected alert title: %q", sent[0].msg.Title)
	}

	var refreshed models.Collector
	if err := db.First(&refreshed, col.ID).Error; err != nil {
		t.Fatal(err)
	}
	if refreshed.LastStatus != "stale" {
		t.Fatalf("collector last_status = %q, want stale", refreshed.LastStatus)
	}

	// Second stale check must not re-fire while still stale.
	disp.CheckStale(ctx, base.Add(60*time.Minute))
	time.Sleep(40 * time.Millisecond)
	mockMu.Lock()
	if len(mockSent) != 1 {
		mockMu.Unlock()
		t.Fatalf("expected no duplicate stale alert, got %d", len(mockSent))
	}
	mockMu.Unlock()

	// Successful push arrives -> recovery notification fires once.
	bus.Publish("run.completed", map[string]any{
		"collector_id": col.ID,
		"run_id":       uint64(101),
		"status":       "success",
		"indicators":   map[string]any{"balance": 50.0},
	})
	sent = waitMockCount(t, 2)
	if !strings.Contains(sent[1].msg.Title, "[RECOVERY]") || !strings.Contains(sent[1].msg.Title, "Push Recovered") {
		t.Fatalf("unexpected recovery title: %q", sent[1].msg.Title)
	}
}

func TestDispatcherPushFailureAndRecovery(t *testing.T) {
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
		Name:    "mock-fail",
		Type:    "mock_test_notifier",
		Enabled: true,
		Payload: encPayload,
	}
	if err := db.Create(&ch).Error; err != nil {
		t.Fatal(err)
	}

	col := models.Collector{
		Name:             "CF Push Collector",
		ScheduleType:     "push",
		NotifyChannelIDs: FormatChannelIDs([]uint{ch.ID}),
		Enabled:          true,
	}
	if err := db.Create(&col).Error; err != nil {
		t.Fatal(err)
	}

	bus := events.NewBus()
	disp := NewDispatcher(db, cipher, bus)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	disp.Start(ctx)

	bus.Publish("run.failed", map[string]any{
		"collector_id": col.ID,
		"run_id":       uint64(11),
		"trigger":      "push",
		"error":        "Cloudflare 403 challenge",
	})
	sent := waitMockCount(t, 1)
	if !strings.Contains(sent[0].msg.Title, "Push Failed") || !strings.Contains(sent[0].msg.Body, "Cloudflare 403 challenge") {
		t.Fatalf("unexpected failure message: %+v", sent[0].msg)
	}

	// Consecutive failure does not spam.
	bus.Publish("run.failed", map[string]any{
		"collector_id": col.ID,
		"run_id":       uint64(12),
		"trigger":      "push",
		"error":        "Cloudflare 403 challenge",
	})
	time.Sleep(40 * time.Millisecond)
	mockMu.Lock()
	if len(mockSent) != 1 {
		mockMu.Unlock()
		t.Fatalf("expected 1 alert after repeated failure, got %d", len(mockSent))
	}
	mockMu.Unlock()

	// Recovery on next successful push.
	bus.Publish("run.completed", map[string]any{
		"collector_id": col.ID,
		"run_id":       uint64(13),
		"status":       "success",
		"indicators":   map[string]any{},
	})
	sent = waitMockCount(t, 2)
	if !strings.Contains(sent[1].msg.Title, "[RECOVERY]") {
		t.Fatalf("expected recovery notification, got %+v", sent[1].msg)
	}
}
