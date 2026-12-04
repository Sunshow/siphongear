package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"

	"github.com/sunshow/siphongear/internal/notify"
	"github.com/sunshow/siphongear/internal/rules"
	"github.com/sunshow/siphongear/internal/store/models"
)

type ruleIn struct {
	Name              string            `json:"name"`
	Enabled           bool              `json:"enabled"`
	Priority          int               `json:"priority"`
	IndicatorKey      string            `json:"indicator_key"`
	TargetType        string            `json:"target_type"`
	TargetTags        []string          `json:"target_tags"`
	TargetIndicatorID uint              `json:"target_indicator_id"`
	ExcludeTags       []string          `json:"exclude_tags"`
	Conditions        []rules.Condition `json:"conditions"`
	Actions           []rules.Action    `json:"actions"`
	NotifyChannelIDs  []uint            `json:"notify_channel_ids"`
	NotifyTitleTpl    string            `json:"notify_title_tpl"`
	NotifyBodyTpl     string            `json:"notify_body_tpl"`
}

type ruleTargetIndicator struct {
	ID            uint   `json:"id"`
	Key           string `json:"key"`
	Name          string `json:"name"`
	Unit          string `json:"unit"`
	CollectorID   uint   `json:"collector_id"`
	CollectorName string `json:"collector_name"`
	SiteID        uint   `json:"site_id"`
	SiteName      string `json:"site_name"`
}

type ruleOut struct {
	models.ThresholdRule
	TargetTagsArr       []string             `json:"target_tags_arr"`
	ExcludeTagsArr      []string             `json:"exclude_tags_arr"`
	TargetIndicator     *ruleTargetIndicator `json:"target_indicator,omitempty"`
	Conditions          []rules.Condition    `json:"conditions"`
	Actions             []rules.Action       `json:"actions"`
	NotifyChannelIDsArr []uint               `json:"notify_channel_ids_arr"`
}

func toRuleOut(r models.ThresholdRule, ti *ruleTargetIndicator) ruleOut {
	conds, _ := rules.ParseConditions(r.ConditionJSON)
	acts, _ := rules.ParseActions(r.ActionJSON)
	return ruleOut{
		ThresholdRule:       r,
		TargetTagsArr:       rules.ParseTargetTags(r.TargetTags),
		ExcludeTagsArr:      rules.ParseTargetTags(r.ExcludeTags),
		TargetIndicator:     ti,
		Conditions:          conds,
		Actions:             acts,
		NotifyChannelIDsArr: notify.ParseChannelIDs(r.NotifyChannelIDs),
	}
}

func (s *Server) loadRuleTargetIndicators(rows []models.ThresholdRule) map[uint]*ruleTargetIndicator {
	idSet := make(map[uint]struct{})
	ids := make([]uint, 0)
	for _, r := range rows {
		if r.TargetType == rules.TargetIndicator && r.TargetIndicatorID != 0 {
			if _, ok := idSet[r.TargetIndicatorID]; !ok {
				idSet[r.TargetIndicatorID] = struct{}{}
				ids = append(ids, r.TargetIndicatorID)
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	var inds []models.Indicator
	if err := s.DB.Where("id IN ?", ids).Find(&inds).Error; err != nil || len(inds) == 0 {
		return nil
	}
	colIDs := make([]uint, 0, len(inds))
	colSeen := make(map[uint]struct{}, len(inds))
	for _, ind := range inds {
		if ind.CollectorID != 0 {
			if _, ok := colSeen[ind.CollectorID]; !ok {
				colSeen[ind.CollectorID] = struct{}{}
				colIDs = append(colIDs, ind.CollectorID)
			}
		}
	}
	colMap := make(map[uint]models.Collector, len(colIDs))
	siteIDs := make([]uint, 0, len(colIDs))
	siteSeen := make(map[uint]struct{}, len(colIDs))
	if len(colIDs) > 0 {
		var cols []models.Collector
		if err := s.DB.Where("id IN ?", colIDs).Find(&cols).Error; err == nil {
			for _, col := range cols {
				colMap[col.ID] = col
				if col.SiteID != 0 {
					if _, ok := siteSeen[col.SiteID]; !ok {
						siteSeen[col.SiteID] = struct{}{}
						siteIDs = append(siteIDs, col.SiteID)
					}
				}
			}
		}
	}
	siteMap := make(map[uint]models.Site, len(siteIDs))
	if len(siteIDs) > 0 {
		var sites []models.Site
		if err := s.DB.Where("id IN ?", siteIDs).Find(&sites).Error; err == nil {
			for _, st := range sites {
				siteMap[st.ID] = st
			}
		}
	}
	out := make(map[uint]*ruleTargetIndicator, len(inds))
	for _, ind := range inds {
		col := colMap[ind.CollectorID]
		st := siteMap[col.SiteID]
		out[ind.ID] = &ruleTargetIndicator{
			ID:            ind.ID,
			Key:           ind.Key,
			Name:          ind.Name,
			Unit:          ind.Unit,
			CollectorID:   ind.CollectorID,
			CollectorName: col.Name,
			SiteID:        col.SiteID,
			SiteName:      st.Name,
		}
	}
	return out
}

func validateRuleIn(in *ruleIn) error {
	in.Name = strings.TrimSpace(in.Name)
	in.IndicatorKey = strings.TrimSpace(in.IndicatorKey)
	in.TargetType = strings.TrimSpace(in.TargetType)
	if in.Name == "" {
		return errBadRequest("name is required")
	}
	switch in.TargetType {
	case rules.TargetAll, rules.TargetTags, rules.TargetIndicator:
	default:
		return errBadRequest("target_type must be 'all', 'tags', or 'indicator'")
	}
	if in.TargetType == rules.TargetIndicator {
		if in.TargetIndicatorID == 0 {
			return errBadRequest("target_indicator_id is required when target_type is 'indicator'")
		}
	} else {
		if in.IndicatorKey == "" {
			return errBadRequest("indicator_key is required")
		}
		if in.TargetType == rules.TargetTags && len(in.TargetTags) == 0 {
			return errBadRequest("target_tags is required when target_type is 'tags'")
		}
	}
	if err := rules.ValidateConditions(in.Conditions); err != nil {
		return errBadRequest(err.Error())
	}
	if err := rules.ValidateActions(in.Actions); err != nil {
		return errBadRequest(err.Error())
	}
	return nil
}

func (s *Server) resolveTargetIndicator(in *ruleIn) error {
	if in.TargetType != rules.TargetIndicator {
		return nil
	}
	var ind models.Indicator
	if err := s.DB.First(&ind, in.TargetIndicatorID).Error; err != nil {
		return errBadRequest("target_indicator_id does not exist")
	}
	if ind.CollectorID != 0 {
		var col models.Collector
		if err := s.DB.First(&col, ind.CollectorID).Error; err != nil {
			return errBadRequest("target_indicator_id collector does not exist")
		}
	}
	if ind.Type != "" && ind.Type != "number" {
		return errBadRequest("target indicator must be numeric")
	}
	in.IndicatorKey = ind.Key
	return nil
}

type httpError struct {
	code int
	msg  string
}

func (e *httpError) Error() string { return e.msg }
func errBadRequest(m string) error { return &httpError{code: 400, msg: m} }

func writeRuleErr(c *gin.Context, err error) {
	if e, ok := err.(*httpError); ok {
		c.JSON(e.code, gin.H{"error": e.msg})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
}

func applyRuleIn(in *ruleIn, row *models.ThresholdRule) error {
	tagsCSV := ""
	excludeCSV := ""
	var targetIndicatorID uint
	if in.TargetType == rules.TargetIndicator {
		targetIndicatorID = in.TargetIndicatorID
	} else {
		if in.TargetType == rules.TargetTags {
			clean := rules.ParseTargetTags(strings.Join(in.TargetTags, ","))
			tagsCSV = strings.Join(clean, ",")
		}
		if len(in.ExcludeTags) > 0 {
			clean := rules.ParseTargetTags(strings.Join(in.ExcludeTags, ","))
			excludeCSV = strings.Join(clean, ",")
		}
	}
	condJSON, err := sonic.MarshalString(in.Conditions)
	if err != nil {
		return err
	}
	actJSON, err := sonic.MarshalString(in.Actions)
	if err != nil {
		return err
	}
	row.Name = in.Name
	row.Enabled = in.Enabled
	row.Priority = in.Priority
	row.IndicatorKey = in.IndicatorKey
	row.TargetType = in.TargetType
	row.TargetTags = tagsCSV
	row.TargetIndicatorID = targetIndicatorID
	row.ExcludeTags = excludeCSV
	row.ConditionJSON = condJSON
	row.ActionJSON = actJSON
	row.NotifyChannelIDs = notify.FormatChannelIDs(in.NotifyChannelIDs)
	row.NotifyTitleTpl = strings.TrimSpace(in.NotifyTitleTpl)
	row.NotifyBodyTpl = strings.TrimRight(in.NotifyBodyTpl, "\n\r\t ")
	return nil
}

func (s *Server) validateNotifyChannelIDs(ids []uint) error {
	if len(ids) == 0 {
		return nil
	}
	var count int64
	if err := s.DB.Model(&models.NotificationChannel{}).Where("id IN ?", ids).Count(&count).Error; err != nil {
		return err
	}
	if int(count) != len(ids) {
		return errBadRequest("one or more notify_channel_ids do not exist")
	}
	return nil
}

func (s *Server) listRules(c *gin.Context) {
	q := s.DB.Order("priority asc, id asc")
	if indStr := strings.TrimSpace(c.Query("indicator_id")); indStr != "" {
		indID, err := strconv.ParseUint(indStr, 10, 64)
		if err != nil || indID == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid indicator_id"})
			return
		}
		q = q.Where("target_type = ? AND target_indicator_id = ?", rules.TargetIndicator, uint(indID))
	}
	var rows []models.ThresholdRule
	if err := q.Find(&rows).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	targetMap := s.loadRuleTargetIndicators(rows)
	out := make([]ruleOut, 0, len(rows))
	for _, r := range rows {
		var ti *ruleTargetIndicator
		if targetMap != nil && r.TargetType == rules.TargetIndicator {
			ti = targetMap[r.TargetIndicatorID]
		}
		out = append(out, toRuleOut(r, ti))
	}
	c.JSON(200, out)
}

func (s *Server) getRule(c *gin.Context) {
	var row models.ThresholdRule
	if err := s.DB.First(&row, c.Param("id")).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	targetMap := s.loadRuleTargetIndicators([]models.ThresholdRule{row})
	var ti *ruleTargetIndicator
	if targetMap != nil {
		ti = targetMap[row.TargetIndicatorID]
	}
	c.JSON(200, toRuleOut(row, ti))
}

func (s *Server) createRule(c *gin.Context) {
	var in ruleIn
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	if err := validateRuleIn(&in); err != nil {
		writeRuleErr(c, err)
		return
	}
	if err := s.resolveTargetIndicator(&in); err != nil {
		writeRuleErr(c, err)
		return
	}
	if err := s.validateNotifyChannelIDs(in.NotifyChannelIDs); err != nil {
		writeRuleErr(c, err)
		return
	}
	var row models.ThresholdRule
	if err := applyRuleIn(&in, &row); err != nil {
		writeRuleErr(c, err)
		return
	}
	if err := s.DB.Create(&row).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	targetMap := s.loadRuleTargetIndicators([]models.ThresholdRule{row})
	var ti *ruleTargetIndicator
	if targetMap != nil {
		ti = targetMap[row.TargetIndicatorID]
	}
	c.JSON(200, toRuleOut(row, ti))
}

func (s *Server) updateRule(c *gin.Context) {
	var row models.ThresholdRule
	if err := s.DB.First(&row, c.Param("id")).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	oldTargetType := row.TargetType
	oldTargetIndicatorID := row.TargetIndicatorID

	var in ruleIn
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	if err := validateRuleIn(&in); err != nil {
		writeRuleErr(c, err)
		return
	}
	if err := s.resolveTargetIndicator(&in); err != nil {
		writeRuleErr(c, err)
		return
	}
	if err := s.validateNotifyChannelIDs(in.NotifyChannelIDs); err != nil {
		writeRuleErr(c, err)
		return
	}
	if err := applyRuleIn(&in, &row); err != nil {
		writeRuleErr(c, err)
		return
	}
	if err := s.DB.Save(&row).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	if oldTargetType == rules.TargetIndicator && oldTargetIndicatorID != 0 &&
		(row.TargetType != rules.TargetIndicator || row.TargetIndicatorID != oldTargetIndicatorID) {
		_ = s.DB.Where("rule_id = ? AND indicator_id = ?", row.ID, oldTargetIndicatorID).
			Delete(&models.RuleNotificationState{}).Error
	}
	targetMap := s.loadRuleTargetIndicators([]models.ThresholdRule{row})
	var ti *ruleTargetIndicator
	if targetMap != nil {
		ti = targetMap[row.TargetIndicatorID]
	}
	c.JSON(200, toRuleOut(row, ti))
}

func (s *Server) deleteRule(c *gin.Context) {
	id := c.Param("id")
	if err := s.DB.Delete(&models.ThresholdRule{}, id).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	if err := s.DB.Where("rule_id = ?", id).Delete(&models.RuleNotificationState{}).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

type rulePreviewIn struct {
	TitleTpl string `json:"title_tpl"`
	BodyTpl  string `json:"body_tpl"`
	Severity string `json:"severity"`
}

func (s *Server) previewRuleNotify(c *gin.Context) {
	var in rulePreviewIn
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	msg, titleErr, bodyErr := notify.PreviewMessage(in.TitleTpl, in.BodyTpl, in.Severity)
	c.JSON(200, gin.H{
		"title":     msg.Title,
		"body":      msg.Body,
		"severity":  msg.Severity,
		"title_err": titleErr,
		"body_err":  bodyErr,
	})
}
