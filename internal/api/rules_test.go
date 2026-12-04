package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/sunshow/siphongear/internal/rules"
	"github.com/sunshow/siphongear/internal/store"
	"github.com/sunshow/siphongear/internal/store/models"
)

func openRulesTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "rules.db") + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	return db
}

func seedCardFixture(t *testing.T, db *gorm.DB, siteName, tags, colName, key, indName, unit string, value float64) (models.Site, models.Collector, models.Indicator) {
	t.Helper()
	site := models.Site{Name: siteName, BaseURL: "https://example.com", Tags: tags}
	if err := db.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	col := models.Collector{SiteID: site.ID, Name: colName, Enabled: true, LastStatus: "success"}
	if err := db.Create(&col).Error; err != nil {
		t.Fatal(err)
	}
	ind := models.Indicator{CollectorID: col.ID, Key: key, Name: indName, Type: "number", Unit: unit, Display: "line"}
	if err := db.Create(&ind).Error; err != nil {
		t.Fatal(err)
	}
	v := value
	dp := models.DataPoint{CollectorID: col.ID, IndicatorID: ind.ID, ValueNum: &v, Ts: time.Now()}
	if err := db.Create(&dp).Error; err != nil {
		t.Fatal(err)
	}
	return site, col, ind
}

func doJSONReq(t *testing.T, method, path string, body any, handler gin.HandlerFunc, params ...gin.Param) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		b, err := sonic.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		buf.Write(b)
	}
	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(method, path, &buf)
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Params = params
	handler(ctx)
	return rec
}

func TestIndicatorRuleCRUDAndValidation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := openRulesTestDB(t)
	s := &Server{DB: db}

	site, col, ind := seedCardFixture(t, db, "DeepSeek", "prod", "deepseek-main", "balance", "余额", "CNY", 30)
	strInd := models.Indicator{CollectorID: col.ID, Key: "currency", Name: "Currency", Type: "string"}
	if err := db.Create(&strInd).Error; err != nil {
		t.Fatal(err)
	}

	// Missing target_indicator_id -> 400
	rec := doJSONReq(t, http.MethodPost, "/api/v1/rules", map[string]any{
		"name":        "missing target",
		"enabled":     true,
		"target_type": rules.TargetIndicator,
		"conditions":  []rules.Condition{{Type: rules.ConditionCompare, Op: "lt", Value: 10}},
		"actions":     []rules.Action{{Type: rules.ActionIndicatorColor}},
	}, s.createRule)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("missing target_indicator_id status = %d, want 400 (%s)", rec.Code, rec.Body.String())
	}

	// Non-numeric indicator -> 400
	rec = doJSONReq(t, http.MethodPost, "/api/v1/rules", map[string]any{
		"name":                "non numeric",
		"enabled":             true,
		"target_type":         rules.TargetIndicator,
		"target_indicator_id": strInd.ID,
		"conditions":          []rules.Condition{{Type: rules.ConditionCompare, Op: "lt", Value: 10}},
		"actions":             []rules.Action{{Type: rules.ActionIndicatorColor}},
	}, s.createRule)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("non-numeric indicator status = %d, want 400 (%s)", rec.Code, rec.Body.String())
	}

	// Valid create (omits indicator_key and passes stale tags — server syncs key & clears tags)
	rec = doJSONReq(t, http.MethodPost, "/api/v1/rules", map[string]any{
		"name":                "DeepSeek low",
		"enabled":             true,
		"priority":            50,
		"target_type":         rules.TargetIndicator,
		"target_indicator_id": ind.ID,
		"target_tags":         []string{"prod"},
		"exclude_tags":        []string{"skip"},
		"conditions":          []rules.Condition{{Type: rules.ConditionCompare, Op: "lt", Value: 20}},
		"actions":             []rules.Action{{Type: rules.ActionIndicatorColor}},
	}, s.createRule)
	if rec.Code != http.StatusOK {
		t.Fatalf("createRule status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var created ruleOut
	if err := sonic.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.IndicatorKey != "balance" {
		t.Fatalf("indicator_key = %q, want balance", created.IndicatorKey)
	}
	if created.TargetIndicatorID != ind.ID {
		t.Fatalf("target_indicator_id = %d, want %d", created.TargetIndicatorID, ind.ID)
	}
	if created.TargetTags != "" || created.ExcludeTags != "" {
		t.Fatalf("expected tags cleared for indicator rule, got target=%q excl=%q", created.TargetTags, created.ExcludeTags)
	}
	if created.TargetIndicator == nil || created.TargetIndicator.SiteName != site.Name || created.TargetIndicator.CollectorName != col.Name {
		t.Fatalf("unexpected target_indicator metadata: %+v", created.TargetIndicator)
	}

	// Filter list by indicator_id
	rec = doJSONReq(t, http.MethodGet, "/api/v1/rules?indicator_id="+strconv.FormatUint(uint64(ind.ID), 10), nil, s.listRules)
	if rec.Code != http.StatusOK {
		t.Fatalf("listRules status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var listed []ruleOut
	if err := sonic.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].ID != created.ID {
		t.Fatalf("listRules filtered = %+v, want 1 rule ID=%d", listed, created.ID)
	}

	// Renaming indicator key syncs indicator-targeted rules
	rec = doJSONReq(t, http.MethodPut, "/api/v1/indicators/"+strconv.FormatUint(uint64(ind.ID), 10), models.Indicator{
		Key:     "credits",
		Name:    "积分",
		Type:    "number",
		Unit:    "CNY",
		Display: "line",
	}, s.updateIndicator, gin.Param{Key: "id", Value: strconv.FormatUint(uint64(ind.ID), 10)})
	if rec.Code != http.StatusOK {
		t.Fatalf("updateIndicator status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var refreshed models.ThresholdRule
	if err := db.First(&refreshed, created.ID).Error; err != nil {
		t.Fatal(err)
	}
	if refreshed.IndicatorKey != "credits" {
		t.Fatalf("rule indicator_key after rename = %q, want credits", refreshed.IndicatorKey)
	}

	// Deleting indicator cleans up its dedicated rules
	rec = doJSONReq(t, http.MethodDelete, "/api/v1/indicators/"+strconv.FormatUint(uint64(ind.ID), 10), nil, s.deleteIndicator, gin.Param{Key: "id", Value: strconv.FormatUint(uint64(ind.ID), 10)})
	if rec.Code != http.StatusOK {
		t.Fatalf("deleteIndicator status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var count int64
	db.Model(&models.ThresholdRule{}).Where("id = ?", created.ID).Count(&count)
	if count != 0 {
		t.Fatalf("expected indicator-targeted rule to be deleted with indicator, count = %d", count)
	}
}

func TestDashboardIndicatorRuleOverridesGlobalAndTagRules(t *testing.T) {
	db := openRulesTestDB(t)
	s := &Server{DB: db}

	_, _, indA := seedCardFixture(t, db, "OpenRouter", "usd", "openrouter", "balance", "Balance", "USD", 12)
	_, _, indB := seedCardFixture(t, db, "DeepSeek", "cny", "deepseek", "balance", "Balance", "CNY", 12)

	// Global rule: balance < 50 (would normally match both cards at value 12)
	globalRule := models.ThresholdRule{
		Name:          "Global < 50",
		Enabled:       true,
		Priority:      100,
		IndicatorKey:  "balance",
		TargetType:    rules.TargetAll,
		ConditionJSON: `[{"type":"compare","op":"lt","value":50}]`,
		ActionJSON:    `[{"type":"indicator_color"}]`,
	}
	if err := db.Create(&globalRule).Error; err != nil {
		t.Fatal(err)
	}

	// Indicator-specific rule on indA: balance < 5 (value 12 is OK under < 5, should override global < 50!)
	cardRule := models.ThresholdRule{
		Name:              "OpenRouter < 5",
		Enabled:           true,
		Priority:          50,
		IndicatorKey:      "balance",
		TargetType:        rules.TargetIndicator,
		TargetIndicatorID: indA.ID,
		ConditionJSON:     `[{"type":"compare","op":"lt","value":5}]`,
		ActionJSON:        `[{"type":"indicator_color"}]`,
	}
	if err := db.Create(&cardRule).Error; err != nil {
		t.Fatal(err)
	}

	cards, err := s.buildDashboardCards(dashboardFilter{})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[uint]dashboardCard{}
	for _, c := range cards {
		byID[c.IndicatorID] = c
	}

	if byID[indA.ID].MatchedRule != nil {
		t.Fatalf("indA should NOT match global rule when overridden by enabled card rule, got %+v", byID[indA.ID].MatchedRule)
	}
	if byID[indB.ID].MatchedRule == nil || byID[indB.ID].MatchedRule.ID != globalRule.ID {
		t.Fatalf("indB should match global rule %d, got %+v", globalRule.ID, byID[indB.ID].MatchedRule)
	}

	// Lower threshold breach on indA (add higher-priority rule < 20): should match indA's card rule
	cardRule2 := models.ThresholdRule{
		Name:              "OpenRouter < 20",
		Enabled:           true,
		Priority:          10,
		IndicatorKey:      "balance",
		TargetType:        rules.TargetIndicator,
		TargetIndicatorID: indA.ID,
		ConditionJSON:     `[{"type":"compare","op":"lt","value":20}]`,
		ActionJSON:        `[{"type":"indicator_color"}]`,
	}
	if err := db.Create(&cardRule2).Error; err != nil {
		t.Fatal(err)
	}
	cards, err = s.buildDashboardCards(dashboardFilter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cards {
		if c.IndicatorID == indA.ID {
			if c.MatchedRule == nil || c.MatchedRule.ID != cardRule2.ID {
				t.Fatalf("indA should match cardRule2 (%d), got %+v", cardRule2.ID, c.MatchedRule)
			}
		}
	}

	// Disable both card rules -> indA falls back to global rule
	if err := db.Model(&models.ThresholdRule{}).Where("target_indicator_id = ?", indA.ID).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	cards, err = s.buildDashboardCards(dashboardFilter{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cards {
		if c.IndicatorID == indA.ID {
			if c.MatchedRule == nil || c.MatchedRule.ID != globalRule.ID {
				t.Fatalf("indA with disabled card rules should fall back to global rule (%d), got %+v", globalRule.ID, c.MatchedRule)
			}
		}
	}
}
