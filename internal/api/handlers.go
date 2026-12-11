package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/sunshow/siphongear/internal/auth"
	"github.com/sunshow/siphongear/internal/notify"
	"github.com/sunshow/siphongear/internal/pipeline"
	"github.com/sunshow/siphongear/internal/rules"
	"github.com/sunshow/siphongear/internal/store/models"
)

// ---- auth ----

type loginReq struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

func (s *Server) handleLogin(c *gin.Context) {
	var req loginReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	var u models.User
	if err := s.DB.Where("username = ?", req.Username).First(&u).Error; err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid credentials"})
		return
	}
	if !auth.CheckPassword(req.Password, u.PasswordHash) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid credentials"})
		return
	}
	token, err := s.JWT.Sign(u.ID, u.Username)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"token": token, "user": u})
}

func (s *Server) handleMe(c *gin.Context) {
	uid := c.GetUint(ctxUserID)
	var u models.User
	if err := s.DB.First(&u, uid).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
		return
	}
	c.JSON(200, u)
}

type changePassReq struct {
	Old string `json:"old_password" binding:"required"`
	New string `json:"new_password" binding:"required,min=6"`
}

func (s *Server) handleChangePassword(c *gin.Context) {
	uid := c.GetUint(ctxUserID)
	var req changePassReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	var u models.User
	if err := s.DB.First(&u, uid).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "user not found"})
		return
	}
	if !auth.CheckPassword(req.Old, u.PasswordHash) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "wrong password"})
		return
	}
	hash, err := auth.HashPassword(req.New)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if err := s.DB.Model(&u).Update("password_hash", hash).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

// ---- registry ----

func (s *Server) handleListStepMeta(c *gin.Context) {
	c.JSON(200, pipeline.ListMeta())
}

// ---- sites ----

func (s *Server) listSites(c *gin.Context) {
	var rows []models.Site
	if err := s.DB.Order("id desc").Find(&rows).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, rows)
}

func (s *Server) createSite(c *gin.Context) {
	var row models.Site
	if err := c.ShouldBindJSON(&row); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	row.ID = 0
	if err := s.DB.Create(&row).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, row)
}

func (s *Server) getSite(c *gin.Context) {
	var row models.Site
	if err := s.DB.First(&row, c.Param("id")).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	c.JSON(200, row)
}

func (s *Server) updateSite(c *gin.Context) {
	var row models.Site
	if err := s.DB.First(&row, c.Param("id")).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	oldBaseURL := row.BaseURL
	var update models.Site
	if err := c.ShouldBindJSON(&update); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	update.ID = row.ID
	update.CreatedAt = row.CreatedAt
	if err := s.DB.Save(&update).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}

	updatedCollectors := 0
	if c.Query("propagate_base_url") == "1" &&
		oldBaseURL != "" && update.BaseURL != "" && oldBaseURL != update.BaseURL {
		var cols []models.Collector
		_ = s.DB.Where("site_id = ?", row.ID).Find(&cols).Error
		for _, col := range cols {
			if col.PipelineJSON == "" || !strings.Contains(col.PipelineJSON, oldBaseURL) {
				continue
			}
			np := strings.ReplaceAll(col.PipelineJSON, oldBaseURL, update.BaseURL)
			if err := s.DB.Model(&models.Collector{}).
				Where("id = ?", col.ID).
				Update("pipeline_json", np).Error; err == nil {
				updatedCollectors++
			}
		}
		if updatedCollectors > 0 {
			_ = s.Scheduler.Reload()
		}
	}
	c.JSON(200, gin.H{"site": update, "updated_collectors": updatedCollectors})
}

func (s *Server) deleteSite(c *gin.Context) {
	if err := s.DB.Delete(&models.Site{}, c.Param("id")).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

// ---- credentials ----

type credentialIn struct {
	SiteID  uint           `json:"site_id"`
	Name    string         `json:"name"`
	Type    string         `json:"type"`
	Payload map[string]any `json:"payload"`
}

func (s *Server) listCredentials(c *gin.Context) {
	var rows []models.Credential
	q := s.DB.Order("id desc")
	if sid := c.Query("site_id"); sid != "" {
		q = q.Where("site_id = ?", sid)
	}
	if err := q.Find(&rows).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, rows)
}

func (s *Server) createCredential(c *gin.Context) {
	var in credentialIn
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	plain, _ := sonic.Marshal(in.Payload)
	enc, err := s.Cipher.EncryptString(string(plain))
	if err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	row := models.Credential{
		SiteID:  in.SiteID,
		Name:    in.Name,
		Type:    in.Type,
		Payload: enc,
	}
	if err := s.DB.Create(&row).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, row)
}

func (s *Server) getCredential(c *gin.Context) {
	var row models.Credential
	if err := s.DB.First(&row, c.Param("id")).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	resp := gin.H{
		"id":         row.ID,
		"site_id":    row.SiteID,
		"name":       row.Name,
		"type":       row.Type,
		"created_at": row.CreatedAt,
		"updated_at": row.UpdatedAt,
	}
	if row.Payload != "" {
		plain, err := s.Cipher.DecryptString(row.Payload)
		if err == nil {
			var payload map[string]any
			if sonic.UnmarshalString(plain, &payload) == nil {
				resp["payload"] = payload
			}
		}
	}
	c.JSON(200, resp)
}

func (s *Server) updateCredential(c *gin.Context) {
	var row models.Credential
	if err := s.DB.First(&row, c.Param("id")).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	var in credentialIn
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	row.SiteID = in.SiteID
	row.Name = in.Name
	row.Type = in.Type
	if in.Payload != nil {
		plain, _ := sonic.Marshal(in.Payload)
		enc, err := s.Cipher.EncryptString(string(plain))
		if err != nil {
			c.JSON(500, gin.H{"error": err.Error()})
			return
		}
		row.Payload = enc
	}
	if err := s.DB.Save(&row).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, row)
}

func (s *Server) deleteCredential(c *gin.Context) {
	if err := s.DB.Delete(&models.Credential{}, c.Param("id")).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

// ---- collectors ----

func (s *Server) listCollectors(c *gin.Context) {
	var rows []models.Collector
	q := s.DB.Order("id desc")
	if sid := c.Query("site_id"); sid != "" {
		q = q.Where("site_id = ?", sid)
	}
	if err := q.Find(&rows).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, rows)
}

func (s *Server) createCollector(c *gin.Context) {
	var row models.Collector
	if err := c.ShouldBindJSON(&row); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	row.ID = 0
	row.LastRunAt = nil
	row.LastSuccessAt = nil
	row.LastStatus = ""
	if err := normalizeAndValidateCollector(&row); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	if err := s.DB.Create(&row).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	if s.Scheduler != nil {
		_ = s.Scheduler.Reload()
	}
	c.JSON(200, row)
}

func (s *Server) getCollector(c *gin.Context) {
	var row models.Collector
	if err := s.DB.First(&row, c.Param("id")).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	c.JSON(200, row)
}

func (s *Server) updateCollector(c *gin.Context) {
	var row models.Collector
	if err := s.DB.First(&row, c.Param("id")).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	var in models.Collector
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	if err := normalizeAndValidateCollector(&in); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	in.ID = row.ID
	in.CreatedAt = row.CreatedAt
	in.LastRunAt = row.LastRunAt
	in.LastSuccessAt = row.LastSuccessAt
	in.LastStatus = row.LastStatus
	if row.LastStatus == "stale" && (!in.Enabled || in.StaleTimeout == "") {
		if row.LastSuccessAt != nil {
			in.LastStatus = "success"
		} else {
			in.LastStatus = ""
		}
		_ = s.DB.Where("collector_id = ? AND kind = ?", row.ID, notify.AlertKindStale).
			Delete(&models.CollectorAlertState{}).Error
	}
	if err := s.DB.Save(&in).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	if s.Scheduler != nil {
		_ = s.Scheduler.Reload()
	}
	c.JSON(200, in)
}

func (s *Server) deleteCollector(c *gin.Context) {
	id64, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id64 == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid collector id"})
		return
	}
	id := uint(id64)

	var row models.Collector
	err = s.DB.WithContext(c.Request.Context()).
		Unscoped().
		Select("id", "deleted_at").
		First(&row, id).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	if err == nil && !row.DeletedAt.Valid {
		if err := s.DB.WithContext(c.Request.Context()).Delete(&row).Error; err != nil {
			c.JSON(500, gin.H{"error": err.Error()})
			return
		}
		if s.Scheduler != nil {
			_ = s.Scheduler.Reload()
		}
	}
	if s.Sessions != nil {
		// Sessions hold login secrets for the deleted collector; drop them now
		// instead of waiting for the startup orphan prune.
		if _, err := s.Sessions.DeleteByCollector(c.Request.Context(), id); err != nil {
			c.JSON(500, gin.H{"error": err.Error()})
			return
		}
	}
	if s.CollectorCleaner != nil {
		s.CollectorCleaner.Enqueue(id)
	}
	c.JSON(200, gin.H{"ok": true})
}

func validatePipelineJSON(s string) error {
	if s == "" {
		return nil
	}
	var def pipeline.Definition
	if err := sonic.UnmarshalString(s, &def); err != nil {
		return err
	}
	return def.Validate()
}

func normalizeAndValidateCollector(row *models.Collector) error {
	if err := validatePipelineJSON(row.PipelineJSON); err != nil {
		return err
	}
	row.ScheduleType = strings.TrimSpace(row.ScheduleType)
	switch row.ScheduleType {
	case "", "none", "interval", "cron", "event", "push":
	default:
		return errors.New("invalid schedule_type: " + row.ScheduleType)
	}
	row.StaleTimeout = strings.TrimSpace(row.StaleTimeout)
	if row.StaleTimeout != "" {
		d, err := time.ParseDuration(row.StaleTimeout)
		if err != nil {
			return errors.New("invalid stale_timeout (use duration like 30m, 2h): " + err.Error())
		}
		if d < time.Second {
			return errors.New("stale_timeout must be at least 1s")
		}
	}
	row.NotifyChannelIDs = notify.FormatChannelIDs(notify.ParseChannelIDs(row.NotifyChannelIDs))
	return nil
}

type runReq struct {
	Params map[string]any `json:"params"`
}

func (s *Server) runCollector(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var col models.Collector
	if err := s.DB.WithContext(c.Request.Context()).First(&col, uint(id)).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	if col.ScheduleType == "push" && !collectorHasEnabledSteps(col) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "push collector has no pipeline steps; submit data via /push endpoint"})
		return
	}
	var req runReq
	_ = c.ShouldBindJSON(&req)
	res, err := s.Runner.Trigger(c.Request.Context(), uint(id), "manual", req.Params, false)
	if err != nil {
		c.JSON(500, gin.H{"error": err.Error(), "run": res})
		return
	}
	c.JSON(200, gin.H{"run": res.Run, "indicators": res.Result.Indicators})
}

func (s *Server) dryRunCollector(c *gin.Context) {
	id, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var req runReq
	_ = c.ShouldBindJSON(&req)
	res, err := s.Runner.Trigger(c.Request.Context(), uint(id), "dryrun", req.Params, true)
	if err != nil {
		c.JSON(200, gin.H{"error": err.Error(), "run": res, "step_logs": res.StepLogs})
		return
	}
	c.JSON(200, gin.H{
		"run":        res.Run,
		"step_logs":  res.StepLogs,
		"indicators": res.Result.Indicators,
		"vars":       res.Result.Payload.Vars,
	})
}

func (s *Server) getRun(c *gin.Context) {
	var run models.Run
	if err := s.DB.First(&run, c.Param("id")).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	var logs []models.StepLog
	if err := s.DB.Where("run_id = ?", run.ID).Order("`index` asc").Find(&logs).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	var dps []models.DataPoint
	if err := s.DB.Where("run_id = ?", run.ID).Order("indicator_id asc").Find(&dps).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	var indicators []models.Indicator
	if err := s.DB.Where("collector_id = ?", run.CollectorID).Order("id asc").Find(&indicators).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"run": run, "step_logs": logs, "data_points": dps, "indicators": indicators})
}

// ---- indicators ----

func (s *Server) listIndicators(c *gin.Context) {
	var rows []models.Indicator
	if err := s.DB.Where("collector_id = ?", c.Param("id")).Order("id asc").Find(&rows).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, rows)
}

func (s *Server) createIndicator(c *gin.Context) {
	cid, _ := strconv.ParseUint(c.Param("id"), 10, 64)
	var row models.Indicator
	if err := c.ShouldBindJSON(&row); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	row.ID = 0
	row.CollectorID = uint(cid)
	if err := s.DB.Create(&row).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, row)
}

func (s *Server) updateIndicator(c *gin.Context) {
	var row models.Indicator
	if err := s.DB.First(&row, c.Param("id")).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	var in models.Indicator
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	in.ID = row.ID
	in.CollectorID = row.CollectorID
	in.CreatedAt = row.CreatedAt
	if err := s.DB.Save(&in).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	if in.Key != row.Key {
		_ = s.DB.Model(&models.ThresholdRule{}).
			Where("target_type = ? AND target_indicator_id = ?", rules.TargetIndicator, row.ID).
			Update("indicator_key", in.Key).Error
	}
	c.JSON(200, in)
}

func (s *Server) deleteIndicator(c *gin.Context) {
	id64, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id64 == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid indicator id"})
		return
	}
	id := uint(id64)
	if err := s.DB.Delete(&models.Indicator{}, id).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	var ruleIDs []uint
	if err := s.DB.Model(&models.ThresholdRule{}).
		Where("target_type = ? AND target_indicator_id = ?", rules.TargetIndicator, id).
		Pluck("id", &ruleIDs).Error; err == nil && len(ruleIDs) > 0 {
		_ = s.DB.Where("rule_id IN ?", ruleIDs).Delete(&models.RuleNotificationState{}).Error
		_ = s.DB.Where("id IN ?", ruleIDs).Delete(&models.ThresholdRule{}).Error
	}
	_ = s.DB.Where("indicator_id = ?", id).Delete(&models.RuleNotificationState{}).Error
	c.JSON(200, gin.H{"ok": true})
}

// ---- dashboard ----

type dashboardCard struct {
	CollectorID   uint         `json:"collector_id"`
	CollectorName string       `json:"collector_name"`
	ScheduleType  string       `json:"schedule_type"`
	SiteID        uint         `json:"site_id"`
	SiteName      string       `json:"site_name"`
	SiteBaseURL   string       `json:"site_base_url"`
	IndicatorID   uint         `json:"indicator_id"`
	Key           string       `json:"key"`
	Name          string       `json:"name"`
	Type          string       `json:"type"`
	Unit          string       `json:"unit"`
	Display       string       `json:"display"`
	ValueNum      *float64     `json:"value_num"`
	ValueStr      *string      `json:"value_str"`
	ValueJSON     *string      `json:"value_json"`
	Ts            *time.Time   `json:"ts"`
	PrevValueNum  *float64     `json:"prev_value_num"`
	PrevValueStr  *string      `json:"prev_value_str"`
	PrevValueJSON *string      `json:"prev_value_json"`
	PrevTs        *time.Time   `json:"prev_ts"`
	SiteTags      []string     `json:"site_tags"`
	MatchedRule   *matchedRule `json:"matched_rule,omitempty"`
	LastStatus    string       `json:"last_status"`
}

type matchedRule struct {
	ID       uint     `json:"id"`
	Name     string   `json:"name"`
	Severity string   `json:"severity"`
	Actions  []string `json:"actions"`
}

func parseTags(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, p := range parts {
		t := strings.TrimSpace(p)
		if t == "" {
			continue
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (s *Server) handleDashboard(c *gin.Context) {
	cards, err := s.buildDashboardCards(dashboardFilter{})
	if err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, cards)
}

type dashboardFilter struct {
	CollectorID  uint
	IndicatorKey string
	SiteID       uint
	Tag          string
}

func (s *Server) buildDashboardCards(filter dashboardFilter) ([]dashboardCard, error) {
	q := s.DB.
		Joins("JOIN collectors ON collectors.id = indicators.collector_id AND collectors.deleted_at IS NULL AND collectors.enabled = ?", true).
		Where("indicators.hidden = ?", false)
	if filter.CollectorID != 0 {
		q = q.Where("indicators.collector_id = ?", filter.CollectorID)
	}
	if filter.IndicatorKey != "" {
		q = q.Where("indicators.key = ?", filter.IndicatorKey)
	}
	if filter.SiteID != 0 {
		q = q.Where("collectors.site_id = ?", filter.SiteID)
	}
	var indicators []models.Indicator
	if err := q.Order("indicators.collector_id, indicators.id").Find(&indicators).Error; err != nil {
		return nil, err
	}
	if len(indicators) == 0 {
		return []dashboardCard{}, nil
	}
	type collInfo struct {
		Name         string
		SiteID       uint
		ScheduleType string
		LastStatus   string
	}
	collectorMap := map[uint]collInfo{}
	{
		var cs []models.Collector
		_ = s.DB.Find(&cs).Error
		for _, x := range cs {
			collectorMap[x.ID] = collInfo{
				Name:         x.Name,
				SiteID:       x.SiteID,
				ScheduleType: x.ScheduleType,
				LastStatus:   x.LastStatus,
			}
		}
	}
	type siteInfo struct {
		Name    string
		BaseURL string
		Tags    []string
	}
	siteMap := map[uint]siteInfo{}
	{
		var ss []models.Site
		_ = s.DB.Find(&ss).Error
		for _, x := range ss {
			siteMap[x.ID] = siteInfo{Name: x.Name, BaseURL: x.BaseURL, Tags: parseTags(x.Tags)}
		}
	}

	type ruleEntry struct {
		row        models.ThresholdRule
		conditions []rules.Condition
		actions    []rules.Action
		actionTags []string
		targetSpec rules.TargetSpec
	}
	var sharedRulesByKey map[string][]ruleEntry
	var indicatorRulesByID map[uint][]ruleEntry
	{
		var rs []models.ThresholdRule
		_ = s.DB.Where("enabled = ?", true).Order("priority asc, id asc").Find(&rs).Error
		sharedRulesByKey = make(map[string][]ruleEntry, len(rs))
		indicatorRulesByID = make(map[uint][]ruleEntry)
		for _, r := range rs {
			conds, err := rules.ParseConditions(r.ConditionJSON)
			if err != nil {
				continue
			}
			acts, err := rules.ParseActions(r.ActionJSON)
			if err != nil {
				continue
			}
			actionTags := make([]string, 0, len(acts))
			for _, a := range acts {
				actionTags = append(actionTags, a.Type)
			}
			entry := ruleEntry{
				row:        r,
				conditions: conds,
				actions:    acts,
				actionTags: actionTags,
				targetSpec: rules.TargetSpec{
					TargetType:        r.TargetType,
					TargetTags:        rules.ParseTargetTags(r.TargetTags),
					TargetIndicatorID: r.TargetIndicatorID,
					ExcludeTags:       rules.ParseTargetTags(r.ExcludeTags),
				},
			}
			if r.TargetType == rules.TargetIndicator {
				if r.TargetIndicatorID != 0 {
					indicatorRulesByID[r.TargetIndicatorID] = append(indicatorRulesByID[r.TargetIndicatorID], entry)
				}
				continue
			}
			sharedRulesByKey[r.IndicatorKey] = append(sharedRulesByKey[r.IndicatorKey], entry)
		}
	}

	cards := make([]dashboardCard, 0, len(indicators))
	for _, ind := range indicators {
		var dps []models.DataPoint
		_ = s.DB.Where("indicator_id = ?", ind.ID).Order("ts desc").Limit(2).Find(&dps).Error
		ci := collectorMap[ind.CollectorID]
		si := siteMap[ci.SiteID]
		if filter.Tag != "" {
			matched := false
			for _, t := range si.Tags {
				if t == filter.Tag {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		card := dashboardCard{
			CollectorID:   ind.CollectorID,
			CollectorName: ci.Name,
			ScheduleType:  ci.ScheduleType,
			SiteID:        ci.SiteID,
			SiteName:      si.Name,
			SiteBaseURL:   si.BaseURL,
			IndicatorID:   ind.ID,
			Key:           ind.Key,
			Name:          ind.Name,
			Type:          ind.Type,
			Unit:          ind.Unit,
			Display:       ind.Display,
			SiteTags:      si.Tags,
			LastStatus:    ci.LastStatus,
		}
		if len(dps) >= 1 {
			cur := dps[0]
			card.ValueNum = cur.ValueNum
			card.ValueStr = cur.ValueStr
			card.ValueJSON = cur.ValueJSON
			t := cur.Ts
			card.Ts = &t
		}
		if len(dps) >= 2 {
			prev := dps[1]
			card.PrevValueNum = prev.ValueNum
			card.PrevValueStr = prev.ValueStr
			card.PrevValueJSON = prev.ValueJSON
			pt := prev.Ts
			card.PrevTs = &pt
		}
		if indRules := indicatorRulesByID[ind.ID]; len(indRules) > 0 {
			// Enabled indicator-specific rules override global/tag rules for this indicator.
			for _, re := range indRules {
				if !rules.Evaluate(re.conditions, card.ValueNum) {
					continue
				}
				card.MatchedRule = &matchedRule{
					ID:       re.row.ID,
					Name:     re.row.Name,
					Severity: rules.SeverityWarning,
					Actions:  re.actionTags,
				}
				break
			}
		} else {
			for _, re := range sharedRulesByKey[ind.Key] {
				if !rules.MatchesSharedTarget(re.targetSpec, card.SiteTags) {
					continue
				}
				if !rules.Evaluate(re.conditions, card.ValueNum) {
					continue
				}
				card.MatchedRule = &matchedRule{
					ID:       re.row.ID,
					Name:     re.row.Name,
					Severity: rules.SeverityWarning,
					Actions:  re.actionTags,
				}
				break
			}
		}
		cards = append(cards, card)
	}
	return cards, nil
}
