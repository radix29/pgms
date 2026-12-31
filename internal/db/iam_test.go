package db

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/config"
)

func TestRDSRegion(t *testing.T) {
	for host, want := range map[string]string{
		"db.abc123.eu-west-1.rds.amazonaws.com":         "eu-west-1",
		"c.cluster-ro-abc.us-east-2.RDS.amazonaws.com.": "us-east-2",
		"p.proxy-abc.ap-south-1.rds.amazonaws.com":      "ap-south-1",
		"db.abc123.rds.cn-north-1.amazonaws.com.cn":     "cn-north-1",
		"db.example.com":    "",
		"rds.amazonaws.com": "",
		"db.eu-west-1.rds.amazonaws-lookalike.example.com": "",
	} {
		if got := rdsRegion(host); got != want {
			t.Errorf("rdsRegion(%q) = %q, want %q", host, got, want)
		}
	}
}

// The token is a request presigned for the endpoint, port, role and region,
// from the SDK's own credential chain.
func TestAWSToken(t *testing.T) {
	clearLibpqEnv(t)
	none := filepath.Join(t.TempDir(), "none")
	for k, v := range map[string]string{
		"AWS_ACCESS_KEY_ID": "AKIDEXAMPLE", "AWS_SECRET_ACCESS_KEY": "nonfunctional", "AWS_SESSION_TOKEN": "",
		"AWS_PROFILE": "", "AWS_REGION": "", "AWS_DEFAULT_REGION": "", "AWS_EC2_METADATA_DISABLED": "true",
		"AWS_CONFIG_FILE": none, "AWS_SHARED_CREDENTIALS_FILE": none,
	} {
		t.Setenv(k, v)
	}
	target := iamTarget{host: "db.abc.eu-west-1.rds.amazonaws.com", port: 5433, user: "app user"}
	token, err := awsTokens("", "")(t.Context(), target)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse("https://" + token)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if u.Host != "db.abc.eu-west-1.rds.amazonaws.com:5433" || q.Get("DBUser") != "app user" || q.Get("Action") != "connect" ||
		q.Get("X-Amz-Expires") != "900" || !strings.Contains(q.Get("X-Amz-Credential"), "/eu-west-1/rds-db/") {
		t.Errorf("token %q", token)
	}
	token, err = awsTokens("", "us-west-2")(t.Context(), target)
	if err != nil || !strings.Contains(token, "us-west-2%2Frds-db") {
		t.Errorf("an explicit region was not used: %v", err)
	}
	target.host = "DB.abc.eu-west-1.RDS.amazonaws.com."
	if token, err = awsTokens("", "")(t.Context(), target); err != nil || !strings.HasPrefix(token, "db.abc.eu-west-1.rds.amazonaws.com:5433") {
		t.Errorf("the host was not signed as the server names itself: %q, %v", token, err)
	}
	target.host = "db.example.com"
	if _, err = awsTokens("", "")(t.Context(), target); err == nil || !strings.Contains(err.Error(), "region") {
		t.Errorf("no region: %v", err)
	}
	if _, err = awsTokens("absent", "")(t.Context(), target); err == nil {
		t.Error("a profile that does not exist was accepted")
	}
}

// A person's Google token is asked for with the login scope alone, and a wider
// one is not used: it would open the account to the database server.
func TestGoogleUserTokenIsLimited(t *testing.T) {
	scope, calls := googleLoginScope, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.FormValue("scope") != googleLoginScope || r.FormValue("refresh_token") != "refresh" || r.FormValue("grant_type") != "refresh_token" {
			t.Errorf("token request %v", r.Form)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"synthetic","expires_in":3600,"scope":"` + scope + `"}`))
	}))
	defer srv.Close()
	old := googleTokenURL
	googleTokenURL = srv.URL
	defer func() { googleTokenURL = old }()
	file := filepath.Join(t.TempDir(), "adc.json")
	write := func(kind string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(`{"type":"`+kind+`","client_id":"c","client_secret":"s","refresh_token":"refresh"}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", file)
	write("authorized_user")
	tokens := googleTokens()
	for range 2 {
		if got, err := tokens(t.Context(), iamTarget{}); err != nil || got != "synthetic" {
			t.Fatalf("token %q, %v", got, err)
		}
	}
	if calls != 1 {
		t.Errorf("%d token requests for two connections, want 1", calls)
	}
	scope += " https://www.googleapis.com/auth/cloud-platform"
	if got, err := googleTokens()(t.Context(), iamTarget{}); err == nil || got != "" {
		t.Error("a token with a wider scope was used")
	}
	write("external_account_authorized_user")
	if _, err := googleTokens()(t.Context(), iamTarget{}); err == nil {
		t.Error("a credential that cannot be limited was used")
	}
}

func TestIAMOptionsNeedTLSAndOneHost(t *testing.T) {
	clearLibpqEnv(t)
	base := config.Connection{AuthMethod: config.AuthAWSIAM, Host: "db", User: "u", Password: "ignored"}
	co, err := ToOptions(base, RoleExplorer)
	if err != nil || co.SSLMode != pgmo.SSLModeRequire || co.Password != "" {
		t.Fatalf("defaults: sslmode %q, password %q, %v", co.SSLMode, co.Password, err)
	}
	for _, mode := range []pgmo.SSLMode{pgmo.SSLModeDisable, pgmo.SSLModeAllow, pgmo.SSLModePrefer} {
		c := base
		c.SSLMode = mode
		if _, err := ToOptions(c, RoleExplorer); err == nil {
			t.Errorf("sslmode=%s would send the token in clear text", mode)
		}
	}
	for _, host := range []string{"a,b", "/var/run/postgresql"} {
		c := base
		c.Host = host
		if _, err := ToOptions(c, RoleExplorer); err == nil {
			t.Errorf("host %s accepted", host)
		}
	}
	// Stronger TLS from libpq's chain is not lowered.
	t.Setenv("PGSSLMODE", "verify-full")
	if co, err := ToOptions(base, RoleExplorer); err != nil || co.SSLMode != "" {
		t.Errorf("PGSSLMODE=verify-full became %q, %v", co.SSLMode, err)
	}
	t.Setenv("PGSSLMODE", "disable")
	if co, err := ToOptions(base, RoleExplorer); err != nil || co.SSLMode != pgmo.SSLModeRequire {
		t.Errorf("PGSSLMODE=disable left %q, %v", co.SSLMode, err)
	}
}

// Every physical connection asks for a token and signs in with it, a session's
// and another database's included; a refused token request dials nothing.
func TestIAMSignsInEachConnection(t *testing.T) {
	cfg, err := ValidateEntra(entraTestDraft(t)) // the peer's target and TLS, no more
	if err != nil {
		t.Fatal(err)
	}
	peer := newEntraTestPeer(t, cfg, true)
	asked := 0
	var fail error
	tokens := iamTokens(func(_ context.Context, got iamTarget) (string, error) {
		asked++
		if got.host != cfg.connection.Host || got.port != 5432 || got.user != cfg.connection.User {
			t.Errorf("token asked for %+v", got)
		}
		return "nonfunctional-synthetic-credential", fail
	})
	tokens.configure(cfg.pool)
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg.pool)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := pgmo.NewServer(t.Context(), pool)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	conn, err := srv.OpenSession(t.Context(), "other", pgmo.SessionHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close(t.Context())
	if asked != 2 || peer.authenticated.Load() != 2 {
		t.Errorf("%d tokens, %d sign-ins; want 2 of each", asked, peer.authenticated.Load())
	}
	fail = errors.New("no credentials")
	dials := peer.dials.Load()
	if _, err := srv.OpenSession(t.Context(), "", pgmo.SessionHandlers{}); !errors.Is(err, fail) || peer.dials.Load() != dials {
		t.Errorf("without a token: %v, %d dials more", err, peer.dials.Load()-dials)
	}
}

// A client tool's options hold a token; what the dialogs show does not.
func TestToolOptionsHoldAToken(t *testing.T) {
	clearLibpqEnv(t)
	sc := &ServerConn{Opts: config.Connection{AuthMethod: config.AuthGoogleIAM, Host: "db", User: "u"}}
	sc.iam = func(context.Context, iamTarget) (string, error) { return "token", nil }
	if co, err := sc.Options(RoleExplorer); err != nil || co.Password != "" {
		t.Errorf("Options: password %q, %v", co.Password, err)
	}
	if co, err := sc.ToolOptions(t.Context(), RoleExplorer); err != nil || co.Password != "token" || co.SSLMode != pgmo.SSLModeRequire {
		t.Errorf("ToolOptions: password %q, sslmode %q, %v", co.Password, co.SSLMode, err)
	}
}
