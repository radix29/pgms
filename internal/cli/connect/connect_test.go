package connect

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgmo"

	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/cli/spec"
	"github.com/radix29/pgms/internal/config"
)

// inv is an invocation with the connection options' defaults and given
// laid over them.
func inv(given map[string]any, stdin string) *spec.Invocation {
	i := &spec.Invocation{Values: map[string]any{OptTimeout: DefaultConnectTimeout, OptPasswordStdin: false}, Given: map[string]bool{},
		Getenv: func(k string) string {
			if k == "PW" {
				return "from-env"
			}
			return ""
		}}
	for k, v := range given {
		i.Values[k], i.Given[k] = v, true
	}
	if stdin != "" {
		i.Stdin = strings.NewReader(stdin)
	}
	return i
}

func testConfig() *config.Config {
	return &config.Config{Connections: []config.Connection{
		{Name: "a", Host: "db1", Port: 5433, Database: "app", User: "alice", Password: "saved", Profile: "dev",
			SSLMode: pgmo.SSLModeVerifyFull, MaxAllow: config.AllowWrite},
	}}
}

func TestResolveProfileAndOverrides(t *testing.T) {
	tg, err := Resolve(inv(map[string]any{OptDatabase: "other"}, ""), testConfig(), "DEV")
	if err != nil {
		t.Fatal(err)
	}
	c := tg.Conn
	if c.Host != "db1" || c.Port != 5433 || c.Database != "other" || c.Password != "saved" || tg.Password != "profile" ||
		tg.Profile != "dev" || tg.Ceiling != config.AllowWrite || tg.Timeout != 15*time.Second || c.AuthMethod != config.AuthPassword {
		t.Errorf("target %+v", tg)
	}
	if got := Address(c); got != "db1:5433" {
		t.Errorf("Address %q", got)
	}
}

func TestResolveDropsTheSavedPasswordWhenRedirected(t *testing.T) {
	for _, given := range []map[string]any{
		{OptServer: "elsewhere"}, {OptPort: 5432}, {OptUser: "bob"}, {OptService: "x"},
		{OptSSLMode: "require"}, {OptSSLRootCert: "/tmp/other.pem"},
	} {
		tg, err := Resolve(inv(given, ""), testConfig(), "dev")
		if err != nil {
			t.Fatal(err)
		}
		if tg.Conn.Password != "" || !tg.SavedPasswordDropped {
			t.Errorf("%v: password %q, dropped %v", given, tg.Conn.Password, tg.SavedPasswordDropped)
		}
	}
	// The host compares ignoring case, as DNS does.
	if tg, _ := Resolve(inv(map[string]any{OptServer: "DB1"}, ""), testConfig(), "dev"); tg.Conn.Password != "saved" {
		t.Error("the host's case redirected")
	}
}

func TestResolvePasswordSources(t *testing.T) {
	tg, err := Resolve(inv(map[string]any{OptPasswordEnv: "PW"}, ""), testConfig(), "dev")
	if err != nil || tg.Conn.Password != "from-env" || tg.Password != "env:PW" {
		t.Errorf("env: %+v %v", tg, err)
	}
	tg, err = Resolve(inv(map[string]any{OptPasswordStdin: true}, "piped\r\nnext\n"), testConfig(), "dev")
	if err != nil || tg.Conn.Password != "piped" || tg.Password != "stdin" {
		t.Errorf("stdin: %+v %v", tg, err)
	}
	for _, tc := range []struct {
		given map[string]any
		stdin string
		code  output.Code
	}{
		{map[string]any{OptPasswordEnv: "UNSET"}, "", output.CodeAuthFailed},
		{map[string]any{OptPasswordStdin: true}, "\n", output.CodeAuthFailed},
		{map[string]any{OptPasswordEnv: "PW", OptPasswordStdin: true}, "x", output.CodeUsageError},
	} {
		_, err := Resolve(inv(tc.given, tc.stdin), testConfig(), "dev")
		if e, ok := errors.AsType[*output.Error](err); !ok || e.Code != tc.code {
			t.Errorf("%v: %v, want %s", tc.given, err, tc.code)
		}
	}
}

func TestResolveRefusals(t *testing.T) {
	for _, tc := range []struct {
		given   map[string]any
		profile string
		code    output.Code
		msg     string
	}{
		{nil, "", output.CodeUsageError, "no server"},
		{map[string]any{OptServer: "  "}, "", output.CodeUsageError, "--server is empty"},
		{map[string]any{OptServer: "h", OptPort: 70000}, "", output.CodeUsageError, "a port is 1 to 65535"},
		{map[string]any{OptServer: "h", OptTimeout: 31}, "", output.CodeUsageError, "--connect-timeout 31"},
		{nil, "dve", output.CodeNotFound, `no profile or saved connection named "dve"`},
	} {
		_, err := Resolve(inv(tc.given, ""), testConfig(), tc.profile)
		e, ok := errors.AsType[*output.Error](err)
		if !ok || e.Code != tc.code || !strings.Contains(e.Message, tc.msg) {
			t.Errorf("%v %q: %v", tc.given, tc.profile, err)
		}
	}
	// A service alone names the server ad hoc.
	if tg, err := Resolve(inv(map[string]any{OptService: "pg18"}, ""), testConfig(), ""); err != nil || Address(tg.Conn) != "service pg18" {
		t.Errorf("service: %v %v", tg, err)
	}
}

func TestClassify(t *testing.T) {
	tg := &Target{Timeout: 5 * time.Second, Password: "profile"}
	for _, tc := range []struct {
		err      error
		timedOut bool
		code     output.Code
	}{
		{&pgconn.PgError{Code: "28P01"}, false, output.CodeAuthFailed},
		{&pgconn.PgError{Code: "28000"}, false, output.CodeAuthFailed},
		{&pgconn.PgError{Code: "3D000"}, false, output.CodeNotFound},
		{&pgconn.PgError{Code: "53300"}, false, output.CodeConnectionFailed},
		{context.DeadlineExceeded, false, output.CodeTimeout},
		{errors.New("dial tcp: refused"), true, output.CodeTimeout},
		{errors.New("dial tcp: refused"), false, output.CodeConnectionFailed},
	} {
		if e := Classify(tc.err, tc.timedOut, tg); e.Code != tc.code {
			t.Errorf("%v: %s, want %s", tc.err, e.Code, tc.code)
		}
	}
	if e := Classify(&pgconn.PgError{Code: "28P01"}, false, tg); !strings.Contains(e.Hint, "saved password was sent") {
		t.Errorf("hint %q", e.Hint)
	}
}

// An IAM profile connects with a token made for its server and role, so neither
// may be overridden, nor a password given; an Entra one asks a person.
func TestResolveCloudSignIns(t *testing.T) {
	cfg := &config.Config{Connections: []config.Connection{
		{Host: "db1", User: "alice", Profile: "aws", AuthMethod: config.AuthAWSIAM},
		{Host: "db1", User: "alice", Profile: "entra", AuthMethod: config.AuthEntraMFA},
	}}
	tg, err := Resolve(inv(map[string]any{OptDatabase: "other", OptSSLMode: "verify-full"}, ""), cfg, "aws")
	if err != nil || tg.Password != "aws-iam" || tg.Conn.AuthMethod != config.AuthAWSIAM || tg.Conn.Database != "other" {
		t.Fatalf("aws: %+v, %v", tg, err)
	}
	for _, given := range []map[string]any{
		{OptServer: "elsewhere"}, {OptUser: "bob"}, {OptSSLMode: "disable"}, {OptPasswordEnv: "PW"}, {OptPasswordStdin: true},
	} {
		if _, err := Resolve(inv(given, "pw"), cfg, "aws"); err == nil {
			t.Errorf("%v: accepted over an IAM profile", given)
		}
	}
	_, err = Resolve(inv(nil, ""), cfg, "entra")
	if oe, ok := errors.AsType[*output.Error](err); !ok || oe.Code != output.CodeUnsupported {
		t.Errorf("entra: %v, want %s", err, output.CodeUnsupported)
	}
}
