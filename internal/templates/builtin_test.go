package templates_test

import (
	"context"
	"crypto/md5"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bytedance/sonic"
	"github.com/rs/zerolog"

	"github.com/sunshow/siphongear/internal/pipeline"
	_ "github.com/sunshow/siphongear/internal/steps"
	"github.com/sunshow/siphongear/internal/templates"
)

// staticResolver serves the plaintext credential payloads used by a test.
type staticResolver map[uint]map[string]any

func (r staticResolver) Resolve(_ context.Context, id uint) (map[string]any, error) {
	return r[id], nil
}

// buildDefinition renders {{BASE_URL}} the way the web wizard does and binds
// the credential ID, then round-trips through JSON like a persisted collector.
func buildDefinition(t *testing.T, name, baseURL string, credentialID uint) pipeline.Definition {
	t.Helper()
	tpl, ok := templates.Get(name)
	if !ok {
		t.Fatalf("template %q not registered", name)
	}
	raw, err := sonic.Marshal(tpl.Pipeline)
	if err != nil {
		t.Fatalf("marshal pipeline: %v", err)
	}
	rendered := strings.ReplaceAll(string(raw), "{{BASE_URL}}", baseURL)

	var def pipeline.Definition
	if err := sonic.UnmarshalString(rendered, &def); err != nil {
		t.Fatalf("unmarshal pipeline: %v", err)
	}
	for i := range def.Steps {
		if def.Steps[i].Kind == "input.credential" {
			def.Steps[i].Config["credential_id"] = float64(credentialID)
		}
	}
	if err := def.Validate(); err != nil {
		t.Fatalf("validate pipeline: %v", err)
	}
	return def
}

func runPipeline(t *testing.T, def pipeline.Definition, creds staticResolver) (map[string]any, error) {
	t.Helper()
	ctx := &pipeline.Context{
		Context:     context.Background(),
		Logger:      zerolog.Nop(),
		Credentials: creds,
		Now:         time.Now(),
	}
	res, err := pipeline.NewEngine().Run(ctx, def, pipeline.NewPayload())
	if err != nil {
		return nil, err
	}
	return res.Indicators, nil
}

// newAPIServer fakes the NewAPI dashboard endpoints used by the balance
// templates. It reports the Authorization header it saw so tests can assert
// the token was normalized before being sent.
func newAPIServer(t *testing.T, userSelfBody string, wantAuth string) (*httptest.Server, *string) {
	t.Helper()
	var seenAuth string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/user/self", func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		if seenAuth != wantAuth {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"code":"AUTH_UNAUTHORIZED","message":"Unauthorized, invalid access token","success":false}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, userSelfBody)
	})
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"success":true,"data":{"quota_per_unit":500000,"display_in_currency":true}}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &seenAuth
}

const newAPIUserSelf = `{"success":true,"data":{"id":69,"quota":44637095,"used_quota":230362905}}`

func TestNewAPIAccesstokenTemplate_AccessTokenField(t *testing.T) {
	srv, seenAuth := newAPIServer(t, newAPIUserSelf, "Bearer nap_testtoken")
	def := buildDefinition(t, "newapi-balance-accesstoken", srv.URL, 1)

	indicators, err := runPipeline(t, def, staticResolver{1: {
		"access_token": "nap_testtoken",
		"user_id":      "69",
	}})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := indicators["balance"]; got != 89.27419 {
		t.Fatalf("balance = %v, want 89.27419", got)
	}
	if got := indicators["used"]; got != 460.72581 {
		t.Fatalf("used = %v, want 460.72581", got)
	}
	if *seenAuth != "Bearer nap_testtoken" {
		t.Fatalf("Authorization = %q", *seenAuth)
	}
}

func TestNewAPIAccesstokenTemplate_ManualCredentialUsesAPIKeyFallback(t *testing.T) {
	// A credential created through the generic Credentials page stores the
	// token under api_key; the template must still work.
	srv, _ := newAPIServer(t, newAPIUserSelf, "Bearer nap_fallback")
	def := buildDefinition(t, "newapi-balance-accesstoken", srv.URL, 2)

	indicators, err := runPipeline(t, def, staticResolver{2: {
		"api_key": "  Bearer nap_fallback \n",
		"user_id": "69",
	}})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := indicators["balance"]; got != 89.27419 {
		t.Fatalf("balance = %v, want 89.27419", got)
	}
}

func TestNewAPIAccesstokenTemplate_MissingTokenFailsClearly(t *testing.T) {
	srv, _ := newAPIServer(t, newAPIUserSelf, "Bearer nap_testtoken")
	def := buildDefinition(t, "newapi-balance-accesstoken", srv.URL, 3)

	_, err := runPipeline(t, def, staticResolver{3: {"user_id": "69"}})
	if err == nil {
		t.Fatal("expected error for credential without access token")
	}
	if !strings.Contains(err.Error(), "access_token") {
		t.Fatalf("error should mention access_token, got: %v", err)
	}
}

// Some new-api forks answer a revoked access token with HTTP 200 plus a
// {"success":false} body instead of 401, so fetch.http cannot see the failure.
// The compute step must fail the run rather than persist a 0 balance; a real
// production collector silently recorded five zero balance points this way.
func TestNewAPIAccesstokenTemplate_UnauthorizedWithHTTP200Fails(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/user/self", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// No explicit WriteHeader: this is the 200 that hides the failure.
		fmt.Fprint(w, `{"message":"Unauthorized, invalid access token","success":false}`)
	})
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"success":true,"data":{"quota_per_unit":500000}}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	def := buildDefinition(t, "newapi-balance-accesstoken", srv.URL, 5)

	indicators, err := runPipeline(t, def, staticResolver{5: {"access_token": "nap_revoked"}})
	if err == nil {
		t.Fatalf("expected error, got balance=%v; a dead token must not be recorded as zero", indicators["balance"])
	}
	if !strings.Contains(err.Error(), "quota") {
		t.Fatalf("error should point at the missing quota field, got: %v", err)
	}
}

// The guard must not mistake an account that really is empty for a failed call.
func TestNewAPIAccesstokenTemplate_ZeroQuotaStillRecorded(t *testing.T) {
	srv, _ := newAPIServer(t, `{"success":true,"data":{"id":69,"quota":0,"used_quota":1000}}`, "Bearer nap_zero")
	def := buildDefinition(t, "newapi-balance-accesstoken", srv.URL, 6)

	indicators, err := runPipeline(t, def, staticResolver{6: {"access_token": "nap_zero"}})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	got, ok := indicators["balance"]
	if !ok {
		t.Fatal("balance indicator missing; an empty account must still report 0")
	}
	// goja exports integral numbers as int64 and fractions as float64.
	var balance float64
	switch x := got.(type) {
	case float64:
		balance = x
	case int64:
		balance = float64(x)
	default:
		t.Fatalf("balance type = %T, want a number", got)
	}
	if balance != 0 {
		t.Fatalf("balance = %v, want 0", balance)
	}
}

func TestRixAPIAccesstokenTemplate_Balance(t *testing.T) {
	srv, _ := newAPIServer(t, `{"success":true,"data":{"balance":12.5}}`, "Bearer nap_rix")
	def := buildDefinition(t, "rixapi-balance-accesstoken", srv.URL, 4)

	indicators, err := runPipeline(t, def, staticResolver{4: {"access_token": "nap_rix"}})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := indicators["balance"]; got != 12.5 {
		t.Fatalf("balance = %v, want 12.5", got)
	}
}

// Guard the template JSON shape stays serializable and the new normalization
// step is present in both new-api token templates.
// newUDealOpenBalanceServer fakes the login-free open balance API. It checks
// the query credentials the way the real endpoint does: numeric userId plus the
// hex md5 of the account password.
func newUDealOpenBalanceServer(t *testing.T, body string) (*httptest.Server, *int) {
	t.Helper()
	hits := 0
	wantHash := fmt.Sprintf("%x", md5.Sum([]byte("s3cret")))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if got := r.URL.Path; got != "/udeal-service-customer/customer_wallet/get_open_balance" {
			t.Errorf("path = %q, want /udeal-service-customer/customer_wallet/get_open_balance", got)
		}
		q := r.URL.Query()
		if got := q.Get("userId"); got != "42" {
			t.Errorf("userId = %q, want 42", got)
		}
		if got := q.Get("password"); got != wantHash {
			t.Errorf("password = %q, want md5(s3cret)=%q", got, wantHash)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestUDealProxyTemplate_OpenBalanceQuery(t *testing.T) {
	srv, hits := newUDealOpenBalanceServer(t, `{"code":0,"msg":"","data":{"netflowBalance":1500000000,"ipBalance":2,"walletBalance":3.5,"walletRecharge":10,"walletPay":6.5}}`)
	def := buildDefinition(t, "udealproxy-balance", srv.URL, 9)

	indicators, err := runPipeline(t, def, staticResolver{9: {"userId": "42", "password": "s3cret"}})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := indicators["balance_gb"]; got != 1.5 {
		t.Fatalf("balance_gb = %v (%T), want 1.5", got, got)
	}
	if got := indicators["wallet"]; got != 3.5 {
		t.Fatalf("wallet = %v, want 3.5", got)
	}
	if got := indicators["ip_balance"]; got != 2.0 {
		t.Fatalf("ip_balance = %v, want 2", got)
	}
	if *hits != 1 {
		t.Fatalf("open balance API called %d times, want 1", *hits)
	}
}

func TestUDealProxyTemplate_RejectsNonZeroCode(t *testing.T) {
	srv, _ := newUDealOpenBalanceServer(t, `{"code":1001,"msg":"password error","data":null}`)
	def := buildDefinition(t, "udealproxy-balance", srv.URL, 10)

	_, err := runPipeline(t, def, staticResolver{10: {"userId": "42", "password": "s3cret"}})
	if err == nil {
		t.Fatal("expected error for non-zero API code")
	}
	if !strings.Contains(err.Error(), "code=1001") {
		t.Fatalf("error should mention the API code, got: %v", err)
	}
}

func TestUDealProxyTemplate_MissingUserIdFailsClearly(t *testing.T) {
	def := buildDefinition(t, "udealproxy-balance", "https://www.udealproxy.com", 11)

	_, err := runPipeline(t, def, staticResolver{11: {"password": "s3cret"}})
	if err == nil {
		t.Fatal("expected error for credential without userId")
	}
	if !strings.Contains(err.Error(), "userId") {
		t.Fatalf("error should mention userId, got: %v", err)
	}
}

func TestNewAPITemplates_HaveTokenNormalization(t *testing.T) {
	for _, name := range []string{"newapi-balance-accesstoken", "rixapi-balance-accesstoken"} {
		tpl, ok := templates.Get(name)
		if !ok {
			t.Fatalf("template %q missing", name)
		}
		if _, err := json.Marshal(tpl); err != nil {
			t.Fatalf("%s: not serializable: %v", name, err)
		}
		var found bool
		for _, step := range tpl.Pipeline.Steps {
			if step.Kind == "script.js.extract" && step.Name == "normalize access token" {
				found = true
				if src, _ := step.Config["source"].(string); !strings.Contains(src, "access_token") {
					t.Fatalf("%s: normalization script must read access_token", name)
				}
			}
		}
		if !found {
			t.Fatalf("%s: missing token normalization step", name)
		}
	}
}
