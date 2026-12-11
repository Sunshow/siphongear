package api

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/sunshow/siphongear/internal/apikey"
	"github.com/sunshow/siphongear/internal/pipeline"
	"github.com/sunshow/siphongear/internal/runner"
	"github.com/sunshow/siphongear/internal/store/models"
)

const maxPushBodyBytes = 10 << 20 // 10 MiB

func (s *Server) handlePublicIndicators(c *gin.Context) {
	filter := dashboardFilter{
		IndicatorKey: strings.TrimSpace(c.Query("indicator_key")),
		Tag:          strings.TrimSpace(c.Query("tag")),
	}
	if v := c.Query("collector_id"); v != "" {
		if n, err := strconv.ParseUint(v, 10, 64); err == nil {
			filter.CollectorID = uint(n)
		}
	}
	if v := c.Query("site_id"); v != "" {
		if n, err := strconv.ParseUint(v, 10, 64); err == nil {
			filter.SiteID = uint(n)
		}
	}

	key := currentAPIKey(c)
	if key != nil && len(apikey.ParseCollectorIDs(key.AllowedCollectorIDs)) > 0 {
		if filter.CollectorID != 0 && !apikey.AllowsCollector(key, filter.CollectorID) {
			c.JSON(http.StatusForbidden, gin.H{"error": "api key is not permitted for this collector"})
			return
		}
	}

	cards, err := s.buildDashboardCards(filter)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if key != nil && len(apikey.ParseCollectorIDs(key.AllowedCollectorIDs)) > 0 {
		filtered := make([]dashboardCard, 0, len(cards))
		for _, card := range cards {
			if apikey.AllowsCollector(key, card.CollectorID) {
				filtered = append(filtered, card)
			}
		}
		cards = filtered
	}
	c.JSON(200, cards)
}

func (s *Server) handlePublicIndicatorHistory(c *gin.Context) {
	cidStr := c.Param("collector_id")
	cid64, err := strconv.ParseUint(cidStr, 10, 64)
	if err != nil || cid64 == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid collector_id"})
		return
	}
	if key := currentAPIKey(c); key != nil && !apikey.AllowsCollector(key, uint(cid64)) {
		c.JSON(http.StatusForbidden, gin.H{"error": "api key is not permitted for this collector"})
		return
	}
	key := strings.TrimSpace(c.Param("indicator_key"))
	if key == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "indicator_key is required"})
		return
	}
	var ind models.Indicator
	if err := s.DB.Where("collector_id = ? AND key = ?", uint(cid64), key).First(&ind).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "indicator not found"})
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "500"))
	if limit <= 0 {
		limit = 500
	}
	if limit > 5000 {
		limit = 5000
	}
	q := s.DB.Where("indicator_id = ?", ind.ID)
	if from := c.Query("from"); from != "" {
		if t, err := time.Parse(time.RFC3339, from); err == nil {
			q = q.Where("ts >= ?", t)
		}
	}
	if to := c.Query("to"); to != "" {
		if t, err := time.Parse(time.RFC3339, to); err == nil {
			q = q.Where("ts <= ?", t)
		}
	}
	var rows []models.DataPoint
	if err := q.Order("ts asc").Limit(limit).Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, gin.H{
		"indicator": ind,
		"points":    rows,
	})
}

type pushEnvelope struct {
	Indicators  map[string]any `json:"indicators"`
	Vars        map[string]any `json:"vars"`
	Body        string         `json:"body"`
	Object      any            `json:"object"`
	ContentType string         `json:"content_type"`
	Ts          string         `json:"ts"`
	Status      string         `json:"status"`
	Error       string         `json:"error"`
	DryRun      bool           `json:"dry_run"`
}

var envelopeKeys = map[string]struct{}{
	"indicators":   {},
	"vars":         {},
	"body":         {},
	"object":       {},
	"content_type": {},
	"ts":           {},
	"status":       {},
	"error":        {},
	"dry_run":      {},
}

func isEnvelopeMap(m map[string]any) bool {
	if len(m) == 0 {
		return false
	}
	for k := range m {
		if _, ok := envelopeKeys[k]; !ok {
			return false
		}
	}
	// Avoid misclassifying a flat {"status": "<custom-value>"} indicator push
	// unless it explicitly indicates a run status or carries other envelope fields.
	if len(m) == 1 {
		if st, ok := m["status"].(string); ok {
			low := strings.ToLower(strings.TrimSpace(st))
			if low != "failed" && low != "success" {
				return false
			}
		}
	}
	return true
}

func collectorHasEnabledSteps(c models.Collector) bool {
	if strings.TrimSpace(c.PipelineJSON) == "" {
		return false
	}
	var def pipeline.Definition
	if err := sonic.UnmarshalString(c.PipelineJSON, &def); err != nil {
		return false
	}
	for _, st := range def.Steps {
		if st.IsEnabled() {
			return true
		}
	}
	return false
}

// allKeysMatchIndicators reports whether every key in m matches a configured
// indicator key on the collector, allowing flat {"balance": 95.98} shorthand
// even when the collector still retains pull pipeline steps.
func (s *Server) allKeysMatchIndicators(c *gin.Context, collectorID uint, m map[string]any) bool {
	if len(m) == 0 {
		return false
	}
	var defs []models.Indicator
	if err := s.DB.WithContext(c.Request.Context()).Where("collector_id = ?", collectorID).Find(&defs).Error; err != nil || len(defs) == 0 {
		return false
	}
	known := make(map[string]struct{}, len(defs))
	for _, d := range defs {
		known[d.Key] = struct{}{}
	}
	for k := range m {
		if _, ok := known[k]; !ok {
			return false
		}
	}
	return true
}

func parseTruthyQuery(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

func (s *Server) handlePublicPush(c *gin.Context) {
	cid64, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || cid64 == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid collector id"})
		return
	}
	cid := uint(cid64)
	key := currentAPIKey(c)
	if key != nil && !apikey.AllowsCollector(key, cid) {
		c.JSON(http.StatusForbidden, gin.H{"error": "api key is not permitted for this collector"})
		return
	}
	source := "api_key"
	if key != nil {
		source = fmt.Sprintf("api_key:%d(%s)", key.ID, key.Name)
	}
	s.executePush(c, cid, source, false)
}

func (s *Server) pushCollector(c *gin.Context) {
	cid64, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || cid64 == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid collector id"})
		return
	}
	s.executePush(c, uint(cid64), "web_ui", true)
}

func (s *Server) executePush(c *gin.Context, collectorID uint, source string, allowDisabled bool) {
	if s.Runner == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "runner not configured"})
		return
	}

	var col models.Collector
	if err := s.DB.WithContext(c.Request.Context()).First(&col, collectorID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "collector not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	reader := http.MaxBytesReader(c.Writer, c.Request.Body, maxPushBodyBytes)
	rawBytes, err := io.ReadAll(reader)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "push body exceeds 10 MiB limit"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "read body: " + err.Error()})
		return
	}

	dryRun := parseTruthyQuery(c.Query("dry_run"))
	rawMode := parseTruthyQuery(c.Query("raw")) || strings.EqualFold(strings.TrimSpace(c.Query("mode")), "raw")
	ct := strings.ToLower(strings.TrimSpace(c.ContentType()))

	in := runner.PushInput{
		ContentType:   ct,
		Status:        strings.TrimSpace(c.Query("status")),
		Error:         strings.TrimSpace(c.Query("error")),
		Source:        source,
		AllowDisabled: allowDisabled,
	}
	if tsStr := strings.TrimSpace(c.Query("ts")); tsStr != "" {
		t, err := time.Parse(time.RFC3339, tsStr)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid ts (want RFC3339): " + err.Error()})
			return
		}
		in.Timestamp = &t
	}

	isJSON := ct == "application/json" || strings.HasSuffix(ct, "+json") || (ct == "" && len(bytesTrimSpace(rawBytes)) > 0 && (bytesTrimSpace(rawBytes)[0] == '{' || bytesTrimSpace(rawBytes)[0] == '['))

	if rawMode || !isJSON {
		in.Body = rawBytes
		if isJSON && len(bytesTrimSpace(rawBytes)) > 0 {
			var parsed any
			if err := sonic.Unmarshal(rawBytes, &parsed); err == nil {
				in.Object = parsed
			}
		}
	} else if len(bytesTrimSpace(rawBytes)) > 0 {
		var anyVal any
		if err := sonic.Unmarshal(rawBytes, &anyVal); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json: " + err.Error()})
			return
		}
		if m, ok := anyVal.(map[string]any); ok && isEnvelopeMap(m) {
			var env pushEnvelope
			if err := sonic.Unmarshal(rawBytes, &env); err != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid push payload: " + err.Error()})
				return
			}
			if env.DryRun {
				dryRun = true
			}
			in.Indicators = env.Indicators
			in.Vars = env.Vars
			if env.Body != "" {
				in.Body = []byte(env.Body)
			}
			if env.Object != nil {
				in.Object = env.Object
			}
			if env.ContentType != "" {
				in.ContentType = env.ContentType
			}
			if env.Status != "" {
				in.Status = env.Status
			}
			if env.Error != "" {
				in.Error = env.Error
			}
			if strings.TrimSpace(env.Ts) != "" {
				t, err := time.Parse(time.RFC3339, strings.TrimSpace(env.Ts))
				if err != nil {
					c.JSON(http.StatusBadRequest, gin.H{"error": "invalid ts (want RFC3339): " + err.Error()})
					return
				}
				in.Timestamp = &t
			}
			// If body itself is JSON and object wasn't supplied, parse object for convenience.
			if len(in.Body) > 0 && in.Object == nil && strings.Contains(strings.ToLower(in.ContentType), "json") {
				var parsed any
				if sonic.Unmarshal(in.Body, &parsed) == nil {
					in.Object = parsed
				}
			}
		} else if m, ok := anyVal.(map[string]any); ok && (!collectorHasEnabledSteps(col) || s.allKeysMatchIndicators(c, collectorID, m)) {
			in.Indicators = m
		} else {
			in.Body = rawBytes
			in.Object = anyVal
		}
	}

	res, runErr := s.Runner.Push(c.Request.Context(), collectorID, in, dryRun)
	if runErr != nil {
		if errors.Is(runErr, runner.ErrCollectorDisabled) {
			c.JSON(http.StatusConflict, gin.H{"error": runErr.Error()})
			return
		}
		if errors.Is(runErr, runner.ErrEmptyPush) {
			c.JSON(http.StatusBadRequest, gin.H{"error": runErr.Error()})
			return
		}
		if dryRun && res != nil {
			c.JSON(http.StatusOK, gin.H{
				"error":      runErr.Error(),
				"run":        res.Run,
				"step_logs":  res.StepLogs,
				"indicators": res.Indicators,
				"vars":       res.Vars,
			})
			return
		}
		status := http.StatusUnprocessableEntity
		if res == nil {
			status = http.StatusInternalServerError
		}
		resp := gin.H{"error": runErr.Error()}
		if res != nil {
			resp["run"] = res.Run
		}
		c.JSON(status, resp)
		return
	}

	resp := gin.H{
		"run":            res.Run,
		"indicators":     res.Indicators,
		"persisted_keys": res.PersistedKeys,
		"unmatched_keys": res.UnmatchedKeys,
	}
	if dryRun {
		resp["dry_run"] = true
		resp["step_logs"] = res.StepLogs
		resp["vars"] = res.Vars
	}
	c.JSON(http.StatusOK, resp)
}

func bytesTrimSpace(b []byte) []byte {
	start := 0
	for start < len(b) && (b[start] == ' ' || b[start] == '\t' || b[start] == '\n' || b[start] == '\r') {
		start++
	}
	end := len(b)
	for end > start && (b[end-1] == ' ' || b[end-1] == '\t' || b[end-1] == '\n' || b[end-1] == '\r') {
		end--
	}
	return b[start:end]
}
