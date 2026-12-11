package notify

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/sunshow/siphongear/internal/events"
	"github.com/sunshow/siphongear/internal/store/models"
)

const (
	AlertKindFailed = "failed"
	AlertKindStale  = "stale"
)

func (d *Dispatcher) handleRunFailed(ctx context.Context, ev events.Event) {
	defer func() {
		if r := recover(); r != nil {
			d.logger.Error().Interface("recover", r).Msg("dispatcher handleRunFailed panic")
		}
	}()

	collectorID, _ := ev.Payload["collector_id"].(uint)
	if collectorID == 0 {
		if cid, ok := ev.Payload["collector_id"].(int); ok {
			collectorID = uint(cid)
		}
	}
	if collectorID == 0 {
		return
	}
	runID, _ := ev.Payload["run_id"].(uint64)
	errMsg, _ := ev.Payload["error"].(string)
	if strings.TrimSpace(errMsg) == "" {
		errMsg = "unknown error"
	}

	var collector models.Collector
	if err := d.db.WithContext(ctx).First(&collector, collectorID).Error; err != nil {
		return
	}
	if collector.ScheduleType != "push" && strings.TrimSpace(collector.NotifyChannelIDs) == "" && strings.TrimSpace(collector.StaleTimeout) == "" {
		return
	}

	var site models.Site
	if collector.SiteID != 0 {
		_ = d.db.WithContext(ctx).First(&site, collector.SiteID).Error
	}

	var st models.CollectorAlertState
	err := d.db.WithContext(ctx).Where("collector_id = ?", collectorID).First(&st).Error
	known := err == nil
	now := time.Now()

	shouldFire := !known || !st.Alerted || st.Kind != AlertKindFailed

	st.CollectorID = collectorID
	st.Alerted = true
	st.Kind = AlertKindFailed
	st.Message = errMsg
	st.LastEventAt = now
	if known {
		_ = d.db.WithContext(ctx).Save(&st).Error
	} else {
		_ = d.db.WithContext(ctx).Create(&st).Error
	}

	if !shouldFire {
		return
	}
	channelIDs := parseChannelIDs(collector.NotifyChannelIDs)
	if len(channelIDs) == 0 {
		return
	}

	msg := buildCollectorHealthMessage(SeverityAlert, AlertKindFailed, collector, site, errMsg, runID, now)
	d.fanout(ctx, 0, 0, collector.ID, channelIDs, msg)
}

// CheckStale inspects enabled collectors configured with a stale_timeout and
// marks/alerts those that have not recorded a successful run within the window.
func (d *Dispatcher) CheckStale(ctx context.Context, now time.Time) {
	defer func() {
		if r := recover(); r != nil {
			d.logger.Error().Interface("recover", r).Msg("dispatcher CheckStale panic")
		}
	}()

	if now.IsZero() {
		now = time.Now()
	}

	var collectors []models.Collector
	if err := d.db.WithContext(ctx).
		Where("enabled = ? AND stale_timeout != ''", true).
		Find(&collectors).Error; err != nil {
		d.logger.Warn().Err(err).Msg("load collectors for stale check failed")
		return
	}

	for _, c := range collectors {
		dur, err := time.ParseDuration(strings.TrimSpace(c.StaleTimeout))
		if err != nil || dur <= 0 {
			continue
		}
		refTime := collectorReferenceTime(c)
		if refTime.IsZero() {
			continue
		}
		elapsed := now.Sub(refTime)
		if elapsed <= dur {
			continue
		}

		if c.LastStatus != "stale" && c.LastStatus != "failed" {
			_ = d.db.WithContext(ctx).
				Model(&models.Collector{}).
				Where("id = ?", c.ID).
				Update("last_status", "stale").Error
		}

		var st models.CollectorAlertState
		err = d.db.WithContext(ctx).Where("collector_id = ?", c.ID).First(&st).Error
		known := err == nil
		if known && st.Alerted {
			continue
		}

		detail := fmt.Sprintf("no successful report for %s (threshold %s)", elapsed.Round(time.Second), strings.TrimSpace(c.StaleTimeout))
		st.CollectorID = c.ID
		st.Alerted = true
		st.Kind = AlertKindStale
		st.Message = detail
		st.LastEventAt = now
		if known {
			_ = d.db.WithContext(ctx).Save(&st).Error
		} else {
			_ = d.db.WithContext(ctx).Create(&st).Error
		}

		channelIDs := parseChannelIDs(c.NotifyChannelIDs)
		if len(channelIDs) == 0 {
			continue
		}
		var site models.Site
		if c.SiteID != 0 {
			_ = d.db.WithContext(ctx).First(&site, c.SiteID).Error
		}
		msg := buildCollectorHealthMessage(SeverityAlert, AlertKindStale, c, site, detail, 0, now)
		d.fanout(ctx, 0, 0, c.ID, channelIDs, msg)
	}
}

func (d *Dispatcher) handleCollectorRecovery(ctx context.Context, collector models.Collector, site models.Site, runID uint64, now time.Time) {
	var st models.CollectorAlertState
	if err := d.db.WithContext(ctx).Where("collector_id = ?", collector.ID).First(&st).Error; err != nil {
		return
	}
	if !st.Alerted {
		return
	}
	prevKind := st.Kind
	prevMsg := st.Message

	st.Alerted = false
	st.Kind = ""
	st.Message = ""
	st.LastEventAt = now
	_ = d.db.WithContext(ctx).Save(&st).Error

	channelIDs := parseChannelIDs(collector.NotifyChannelIDs)
	if len(channelIDs) == 0 {
		return
	}
	detail := "collector reported successfully"
	if prevMsg != "" {
		detail = fmt.Sprintf("recovered from %s (%s)", prevKind, prevMsg)
	} else if prevKind != "" {
		detail = fmt.Sprintf("recovered from %s", prevKind)
	}
	msg := buildCollectorHealthMessage(SeverityRecovery, prevKind, collector, site, detail, runID, now)
	d.fanout(ctx, 0, 0, collector.ID, channelIDs, msg)
}

func collectorReferenceTime(c models.Collector) time.Time {
	if c.LastSuccessAt != nil && !c.LastSuccessAt.IsZero() {
		return *c.LastSuccessAt
	}
	if c.LastRunAt != nil && !c.LastRunAt.IsZero() && c.LastStatus == "success" {
		return *c.LastRunAt
	}
	if !c.UpdatedAt.IsZero() {
		return c.UpdatedAt
	}
	return c.CreatedAt
}

func buildCollectorHealthMessage(severity, kind string, c models.Collector, site models.Site, detail string, runID uint64, ts time.Time) Message {
	var title string
	switch {
	case severity == SeverityRecovery:
		title = fmt.Sprintf("[RECOVERY] %s · Push Recovered", c.Name)
	case kind == AlertKindStale:
		title = fmt.Sprintf("[ALERT] %s · Push Stale", c.Name)
	default:
		title = fmt.Sprintf("[ALERT] %s · Push Failed", c.Name)
	}

	var b strings.Builder
	b.WriteString("**Collector**: " + c.Name + "\n\n")
	if site.Name != "" {
		b.WriteString("**Site**: " + site.Name + "\n\n")
	}
	if kind != "" {
		b.WriteString("**Event**: " + kind + "\n\n")
	}
	if detail != "" {
		b.WriteString("**Detail**: " + detail + "\n\n")
	}
	b.WriteString("**Severity**: " + severity + "\n\n")
	if runID != 0 {
		b.WriteString(fmt.Sprintf("**Run**: #%d\n\n", runID))
	}
	b.WriteString("**At**: " + ts.Format(time.RFC3339))
	return Message{
		Title:    title,
		Body:     b.String(),
		Severity: severity,
	}
}
