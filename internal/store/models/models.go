package models

import (
	"time"

	"gorm.io/gorm"
)

type User struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	Username     string    `gorm:"uniqueIndex;size:64" json:"username"`
	PasswordHash string    `gorm:"size:255" json:"-"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type Site struct {
	ID        uint           `gorm:"primaryKey" json:"id"`
	Name      string         `gorm:"size:128;index" json:"name"`
	BaseURL   string         `gorm:"size:512" json:"base_url"`
	Tags      string         `gorm:"size:255" json:"tags"`
	Notes     string         `gorm:"type:text" json:"notes"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`
}

type Credential struct {
	ID        uint           `gorm:"primaryKey" json:"id"`
	SiteID    uint           `gorm:"index" json:"site_id"`
	Name      string         `gorm:"size:128" json:"name"`
	Type      string         `gorm:"size:32" json:"type"`
	Payload   string         `gorm:"type:text" json:"-"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`
}

type Collector struct {
	ID               uint           `gorm:"primaryKey" json:"id"`
	SiteID           uint           `gorm:"index" json:"site_id"`
	Name             string         `gorm:"size:128;index" json:"name"`
	Description      string         `gorm:"type:text" json:"description"`
	PipelineJSON     string         `gorm:"type:text" json:"pipeline_json"`
	ScheduleType     string         `gorm:"size:16" json:"schedule_type"` // none|interval|cron|event|push
	ScheduleSpec     string         `gorm:"size:128" json:"schedule_spec"`
	StaleTimeout     string         `gorm:"size:32" json:"stale_timeout"`
	NotifyChannelIDs string         `gorm:"size:255" json:"notify_channel_ids"`
	Enabled          bool           `gorm:"index" json:"enabled"`
	Timeout          int            `json:"timeout"`
	LastRunAt        *time.Time     `json:"last_run_at"`
	LastSuccessAt    *time.Time     `json:"last_success_at"`
	LastStatus       string         `gorm:"size:16" json:"last_status"`
	CreatedAt        time.Time      `json:"created_at"`
	UpdatedAt        time.Time      `json:"updated_at"`
	DeletedAt        gorm.DeletedAt `gorm:"index" json:"-"`
}

type Indicator struct {
	ID          uint           `gorm:"primaryKey" json:"id"`
	CollectorID uint           `gorm:"index" json:"collector_id"`
	Key         string         `gorm:"size:64" json:"key"`
	Name        string         `gorm:"size:128" json:"name"`
	Type        string         `gorm:"size:16" json:"type"` // number|string|bool|json
	Unit        string         `gorm:"size:32" json:"unit"`
	Display     string         `gorm:"size:16" json:"display"` // gauge|line|table
	Hidden      bool           `gorm:"index" json:"hidden"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `gorm:"index" json:"-"`
}

type Run struct {
	ID          uint64     `gorm:"primaryKey" json:"id"`
	CollectorID uint       `gorm:"index;index:idx_runs_collector_started,priority:1" json:"collector_id"`
	Trigger     string     `gorm:"size:16" json:"trigger"`
	Status      string     `gorm:"size:16;index" json:"status"`
	StartedAt   time.Time  `gorm:"index;index:idx_runs_collector_started,priority:2" json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at"`
	DurationMS  int64      `json:"duration_ms"`
	Error       string     `gorm:"type:text" json:"error"`
}

type StepLog struct {
	ID         uint64    `gorm:"primaryKey" json:"id"`
	RunID      uint64    `gorm:"index" json:"run_id"`
	Index      int       `json:"index"`
	Kind       string    `gorm:"size:64" json:"kind"`
	Snippet    string    `gorm:"type:text" json:"snippet"`
	DurationMS int64     `json:"duration_ms"`
	Error      string    `gorm:"type:text" json:"error"`
	CreatedAt  time.Time `json:"created_at"`
}

type DataPoint struct {
	ID          uint64    `gorm:"primaryKey" json:"id"`
	CollectorID uint      `gorm:"index:idx_dp_collector_indicator_ts,priority:1" json:"collector_id"`
	IndicatorID uint      `gorm:"index:idx_dp_collector_indicator_ts,priority:2" json:"indicator_id"`
	RunID       uint64    `gorm:"index" json:"run_id"`
	ValueNum    *float64  `json:"value_num"`
	ValueStr    *string   `json:"value_str"`
	ValueJSON   *string   `gorm:"type:text" json:"value_json"`
	Ts          time.Time `gorm:"index:idx_dp_collector_indicator_ts,priority:3" json:"ts"`
}

// Session persists reusable login state (cookies, selected vars and the user
// agent) for a collector. Payload is AES-GCM encrypted; values are never
// returned by the API. The runner reuses the row across scheduled runs so a
// password-login site does not see a brand-new device on every run.
type Session struct {
	ID          uint       `gorm:"primaryKey" json:"id"`
	SessionKey  string     `gorm:"column:session_key;uniqueIndex;size:191" json:"key"`
	CollectorID uint       `gorm:"index" json:"collector_id"`
	Payload     string     `gorm:"type:text" json:"-"`
	CookieCount int        `json:"cookie_count"`
	VarKeys     string     `gorm:"size:255" json:"var_keys"`
	LoginCount  int        `json:"login_count"`
	LastLoginAt *time.Time `json:"last_login_at"`
	LastUsedAt  *time.Time `json:"last_used_at"`
	ExpiresAt   *time.Time `json:"expires_at"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

type CollectorTemplate struct {
	ID          uint           `gorm:"primaryKey" json:"id"`
	Name        string         `gorm:"uniqueIndex;size:128" json:"name"`
	Description string         `gorm:"type:text" json:"description"`
	Spec        string         `gorm:"type:text" json:"-"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `gorm:"index" json:"-"`
}

type ThresholdRule struct {
	ID                uint           `gorm:"primaryKey" json:"id"`
	Name              string         `gorm:"size:128;index" json:"name"`
	Enabled           bool           `gorm:"index" json:"enabled"`
	Priority          int            `gorm:"index" json:"priority"`
	IndicatorKey      string         `gorm:"size:64;index" json:"indicator_key"`
	TargetType        string         `gorm:"size:16" json:"target_type"`
	TargetTags        string         `gorm:"size:255" json:"target_tags"`
	TargetIndicatorID uint           `gorm:"index" json:"target_indicator_id"`
	ExcludeTags       string         `gorm:"size:255" json:"exclude_tags"`
	ConditionJSON     string         `gorm:"type:text" json:"condition_json"`
	ActionJSON        string         `gorm:"type:text" json:"action_json"`
	NotifyChannelIDs  string         `gorm:"size:255" json:"notify_channel_ids"`
	NotifyTitleTpl    string         `gorm:"size:512" json:"notify_title_tpl"`
	NotifyBodyTpl     string         `gorm:"type:text"  json:"notify_body_tpl"`
	CreatedAt         time.Time      `json:"created_at"`
	UpdatedAt         time.Time      `json:"updated_at"`
	DeletedAt         gorm.DeletedAt `gorm:"index" json:"-"`
}

type NotificationChannel struct {
	ID        uint           `gorm:"primaryKey" json:"id"`
	Name      string         `gorm:"uniqueIndex;size:128" json:"name"`
	Type      string         `gorm:"size:32;index" json:"type"`
	Enabled   bool           `gorm:"index" json:"enabled"`
	Payload   string         `gorm:"type:text" json:"-"`
	Notes     string         `gorm:"type:text" json:"notes"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"-"`
}

type NotificationLog struct {
	ID          uint64    `gorm:"primaryKey" json:"id"`
	ChannelID   uint      `gorm:"index" json:"channel_id"`
	RuleID      uint      `gorm:"index" json:"rule_id"`
	CollectorID uint      `gorm:"index" json:"collector_id"`
	IndicatorID uint      `gorm:"index" json:"indicator_id"`
	Severity    string    `gorm:"size:16" json:"severity"`
	Title       string    `gorm:"size:255" json:"title"`
	Snippet     string    `gorm:"type:text" json:"snippet"`
	Status      string    `gorm:"size:16;index" json:"status"`
	Error       string    `gorm:"type:text" json:"error"`
	CreatedAt   time.Time `gorm:"index" json:"created_at"`
}

type RuleNotificationState struct {
	RuleID      uint      `gorm:"primaryKey" json:"rule_id"`
	IndicatorID uint      `gorm:"primaryKey" json:"indicator_id"`
	Matched     bool      `json:"matched"`
	LastEventAt time.Time `json:"last_event_at"`
}

type CollectorAlertState struct {
	CollectorID uint      `gorm:"primaryKey" json:"collector_id"`
	Alerted     bool      `json:"alerted"`
	Kind        string    `gorm:"size:32" json:"kind"` // stale|failed
	Message     string    `gorm:"type:text" json:"message"`
	LastEventAt time.Time `json:"last_event_at"`
}

type APIKey struct {
	ID                  uint           `gorm:"primaryKey" json:"id"`
	Name                string         `gorm:"size:128;index" json:"name"`
	Prefix              string         `gorm:"uniqueIndex;size:16" json:"prefix"`
	SecretHash          string         `gorm:"size:255" json:"-"`
	Scopes              string         `gorm:"size:128" json:"scopes"`
	AllowedCollectorIDs string         `gorm:"size:512" json:"allowed_collector_ids"`
	Enabled             bool           `gorm:"index" json:"enabled"`
	LastUsedAt          *time.Time     `json:"last_used_at"`
	Notes               string         `gorm:"type:text" json:"notes"`
	CreatedAt           time.Time      `json:"created_at"`
	UpdatedAt           time.Time      `json:"updated_at"`
	DeletedAt           gorm.DeletedAt `gorm:"index" json:"-"`
}
