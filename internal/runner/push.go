package runner

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bytedance/sonic"
	"github.com/rs/zerolog/log"

	"github.com/sunshow/siphongear/internal/pipeline"
	"github.com/sunshow/siphongear/internal/session"
	"github.com/sunshow/siphongear/internal/store/models"
)

var (
	ErrCollectorDisabled = errors.New("collector is disabled")
	ErrEmptyPush         = errors.New("no indicators provided and no raw payload for pipeline execution")
)

// PushInput describes data pushed by an external tool or UI test-push.
type PushInput struct {
	Indicators    map[string]any
	Vars          map[string]any
	Body          []byte
	Object        any
	ContentType   string
	Status        string // "" | "success" | "failed"
	Error         string
	Timestamp     *time.Time
	Source        string
	AllowDisabled bool
}

// PushResult is returned from Runner.Push.
type PushResult struct {
	Run           *models.Run
	Indicators    map[string]any
	PersistedKeys []string
	UnmatchedKeys []string
	StepLogs      []models.StepLog
	Vars          map[string]any
}

func hasEnabledSteps(def pipeline.Definition) bool {
	for _, s := range def.Steps {
		if s.IsEnabled() {
			return true
		}
	}
	return false
}

// Push processes externally reported data for a collector, supporting both
// direct indicator values (no pipeline required) and raw body/object execution
// through the collector's configured pipeline steps, as well as explicit
// failure reports.
func (r *Runner) Push(ctx context.Context, collectorID uint, in PushInput, dryRun bool) (*PushResult, error) {
	release, err := r.acquireCollector(collectorID)
	if err != nil {
		return nil, err
	}
	defer release()

	var c models.Collector
	if err := r.db.WithContext(ctx).First(&c, collectorID).Error; err != nil {
		return nil, err
	}
	if !c.Enabled && !dryRun && !in.AllowDisabled {
		return nil, ErrCollectorDisabled
	}

	def := pipeline.Definition{}
	if c.PipelineJSON != "" {
		if err := sonic.UnmarshalString(c.PipelineJSON, &def); err != nil {
			return nil, fmt.Errorf("parse pipeline: %w", err)
		}
	}
	if err := def.Validate(); err != nil {
		return nil, err
	}

	isFailureReport := strings.EqualFold(strings.TrimSpace(in.Status), "failed") || strings.TrimSpace(in.Error) != ""
	hasSteps := hasEnabledSteps(def)
	hasRawPayload := len(in.Body) > 0 || in.Object != nil
	// Direct indicator pushes ({"indicators": {...}} without body/object) must
	// record the reported values directly without executing pipeline steps (such
	// as leftover fetch.http steps on a collector converted from pull to push).
	shouldRunPipeline := hasSteps && (hasRawPayload || (len(in.Indicators) == 0 && len(in.Vars) > 0))
	if !isFailureReport && !shouldRunPipeline && len(in.Indicators) == 0 {
		return nil, ErrEmptyPush
	}

	started := time.Now()
	dpTs := started
	if in.Timestamp != nil && !in.Timestamp.IsZero() {
		dpTs = *in.Timestamp
	}

	run := &models.Run{
		CollectorID: collectorID,
		Trigger:     "push",
		Status:      "running",
		StartedAt:   started,
	}
	if !dryRun {
		if err := r.db.Create(run).Error; err != nil {
			return nil, err
		}
	}

	var listener pipeline.StepListener
	if !dryRun {
		listener = &stepRecorder{db: r.db, runID: run.ID}
	} else {
		listener = &memListener{}
	}
	collectStepLogs := func() []models.StepLog {
		if l, ok := listener.(*memListener); ok {
			return l.logs
		}
		return nil
	}

	// Explicit external failure report.
	if isFailureReport {
		errMsg := strings.TrimSpace(in.Error)
		if errMsg == "" {
			errMsg = "external push reported failure"
		}
		snippet := "external failure report"
		if in.Source != "" {
			snippet = fmt.Sprintf("source=%s", in.Source)
		}
		listener.OnStepStart(0, "push.report")
		listener.OnStepEnd(0, "push.report", 0, snippet, errors.New(errMsg))

		end := time.Now()
		run.FinishedAt = &end
		run.DurationMS = end.Sub(run.StartedAt).Milliseconds()
		run.Status = "failed"
		run.Error = errMsg

		if !dryRun {
			_ = r.db.Save(run).Error
			_ = r.db.Model(&models.Collector{}).Where("id = ?", collectorID).Updates(map[string]any{
				"last_run_at": end,
				"last_status": run.Status,
			}).Error
			if r.bus != nil {
				r.bus.Publish("run.failed", map[string]any{
					"collector_id": collectorID,
					"run_id":       run.ID,
					"trigger":      "push",
					"error":        errMsg,
				})
			}
		}

		return &PushResult{
			Run:        run,
			Indicators: map[string]any{},
			Vars:       map[string]any{},
			StepLogs:   collectStepLogs(),
		}, nil
	}

	defs := r.loadIndicatorDefs(ctx, collectorID)
	indicators := map[string]any{}
	for k, v := range in.Indicators {
		indicators[k] = v
	}
	finalVars := map[string]any{}
	for k, v := range in.Vars {
		finalVars[k] = v
	}
	for k, v := range in.Indicators {
		finalVars[k] = v
	}

	if shouldRunPipeline {
		timeout := time.Duration(c.Timeout) * time.Second
		if timeout <= 0 {
			timeout = 60 * time.Second
		}
		pipCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()

		logger := log.With().Uint64("run_id", run.ID).Uint("collector_id", collectorID).Logger()
		var sessionStore pipeline.SessionStore
		if r.sessions != nil {
			if dryRun {
				sessionStore = session.NewDryRunStore(r.sessions)
			} else {
				sessionStore = r.sessions
			}
		}
		pCtx := &pipeline.Context{
			Context:      pipCtx,
			RunID:        run.ID,
			CollectorID:  collectorID,
			Trigger:      "push",
			Logger:       logger,
			Credentials:  &credResolver{db: r.db, cipher: r.cipher},
			Sessions:     sessionStore,
			SessionKey:   fmt.Sprintf("collector:%d", collectorID),
			DryRun:       dryRun,
			Now:          started,
			StepListener: listener,
		}

		initial := pipeline.NewPayload()
		initial.Meta["trigger"] = "push"
		if in.ContentType != "" {
			initial.Meta["content_type"] = in.ContentType
		}
		if in.Source != "" {
			initial.Meta["source"] = in.Source
		}
		for k, v := range finalVars {
			initial.Vars[k] = v
		}
		if len(in.Body) > 0 {
			initial.Body = append([]byte(nil), in.Body...)
		}
		if in.Object != nil {
			initial.Object = in.Object
			if len(initial.Body) == 0 {
				if b, err := sonic.Marshal(in.Object); err == nil {
					initial.Body = b
				}
			}
		}

		engine := pipeline.NewEngine()
		res, runErr := engine.Run(pCtx, def, initial)
		if runErr != nil {
			end := time.Now()
			run.FinishedAt = &end
			run.DurationMS = end.Sub(run.StartedAt).Milliseconds()
			run.Status = "failed"
			run.Error = runErr.Error()
			if !dryRun {
				_ = r.db.Save(run).Error
				_ = r.db.Model(&models.Collector{}).Where("id = ?", collectorID).Updates(map[string]any{
					"last_run_at": end,
					"last_status": run.Status,
				}).Error
				if r.bus != nil {
					r.bus.Publish("run.failed", map[string]any{
						"collector_id": collectorID,
						"run_id":       run.ID,
						"trigger":      "push",
						"error":        runErr.Error(),
					})
				}
			}
			return &PushResult{
				Run:        run,
				Indicators: map[string]any{},
				Vars:       finalVars,
				StepLogs:   collectStepLogs(),
			}, runErr
		}

		if res != nil {
			if res.Payload != nil && res.Payload.Vars != nil {
				finalVars = res.Payload.Vars
			}
			for k, v := range res.Indicators {
				indicators[k] = v
			}
			for _, d := range defs {
				if _, explicit := res.Indicators[d.Key]; !explicit {
					if v, ok := finalVars[d.Key]; ok {
						indicators[d.Key] = v
					}
				}
			}
		}
	} else {
		rawJSON, _ := sonic.Marshal(indicators)
		snippet := string(rawJSON)
		if in.Source != "" {
			snippet = fmt.Sprintf("source=%s indicators=%s", in.Source, snippet)
		}
		listener.OnStepStart(0, "push.direct")
		listener.OnStepEnd(0, "push.direct", 0, snippet, nil)
	}

	coerceIndicators(indicators, defs)
	persisted, unmatched := classifyIndicatorKeys(indicators, defs)

	end := time.Now()
	run.FinishedAt = &end
	run.DurationMS = end.Sub(run.StartedAt).Milliseconds()
	run.Status = "success"

	if !dryRun {
		_ = r.db.Save(run).Error
		_ = r.db.Model(&models.Collector{}).Where("id = ?", collectorID).Updates(map[string]any{
			"last_run_at":     end,
			"last_success_at": dpTs,
			"last_status":     run.Status,
		}).Error
		r.persistDataPointsWithDefs(collectorID, run.ID, dpTs, indicators, defs)
		if r.bus != nil {
			r.bus.Publish("run.completed", map[string]any{
				"collector_id": collectorID,
				"run_id":       run.ID,
				"trigger":      "push",
				"status":       run.Status,
				"indicators":   indicators,
			})
		}
	}

	return &PushResult{
		Run:           run,
		Indicators:    indicators,
		PersistedKeys: persisted,
		UnmatchedKeys: unmatched,
		StepLogs:      collectStepLogs(),
		Vars:          finalVars,
	}, nil
}
