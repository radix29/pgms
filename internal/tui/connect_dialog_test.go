package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/dialogs"
	"github.com/radix29/tuikit/propsheet"
	"github.com/radix29/tuikit/tuikittest"
)

func entraConnectDialog(t *testing.T) (*App, *ConnectDialog) {
	t.Helper()
	a, d := newConnectApp(t)
	t.Setenv("PGSERVICEFILE", "")
	t.Setenv("PGPASSFILE", "")
	t.Setenv("SSL_CERT_FILE", "")
	t.Setenv("SSL_CERT_DIR", "")
	d.Show()
	d.fHost.SetValue("fixture.postgres.database.azure.com")
	d.fDatabase.SetValue("postgres")
	d.fUser.SetValue("fixture-user")
	d.fTenant.SetValue("11111111-1111-4111-8111-111111111111")
	d.fClient.SetValue("22222222-2222-4222-8222-222222222222")
	d.setAuthentication(config.AuthEntraMFA)
	t.Cleanup(d.Hide)
	return a, d
}

func TestEntraFormPreservesSavedProfileAndHidesOrdinaryControls(t *testing.T) {
	saved := config.Connection{
		Host: "fixture.postgres.database.azure.com", User: "fixture-user",
		Password: "nonfunctional-password-fixture", RememberPassword: true,
	}
	a, d := newConnectApp(t, saved)
	d.Show()
	d.setAuthentication(config.AuthEntraMFA)
	d.layoutFields()
	opts, err := d.currentOptions()
	if err != nil || opts.Password != "" || opts.RememberPassword || opts.Service != "" || opts.ExtraProperties != "" {
		t.Fatal("Entra form retained ordinary credentials or resolution inputs")
	}
	for _, field := range []focusable{d.fPassword, d.cbRemember, d.ddSSLMode, d.ddService, d.fExtraProps, d.fConnStr} {
		if connectReachable(d, field) {
			t.Fatalf("ordinary control %T remains reachable", field)
		}
	}
	d.setTab(connectTabString)
	if d.tab() != connectTabProperties || d.fConnStr.Text() != "" || d.applyConnString("host=other") == nil {
		t.Fatal("Entra connection-string path was available")
	}
	if len(a.cfg.Connections) != 1 || a.cfg.Connections[0].Password != saved.Password {
		t.Fatal("Entra selection mutated the saved password")
	}
	d.setAuthentication(config.AuthPassword)
	if d.fPassword.Value() != "" || d.cbRemember.Checked() {
		t.Fatal("switching back restored a saved password into the draft")
	}
}

// An Entra connection is saved with its settings beside a password entry for the
// same server, and comes back into the form; no password is saved with it.
func TestEntraSettingsAreSavedWithoutSecrets(t *testing.T) {
	saved := config.Connection{
		Host: "fixture.region.daily.horizondb.fabric.microsoft.com", Database: "postgres", User: "fixture-user",
		Password: "ordinary-nonfunctional-fixture", RememberPassword: true, Profile: "ordinary fixture",
	}
	a, d := newConnectApp(t, saved)
	d.Show()
	d.setAuthentication(config.AuthEntraMFA)
	d.fTenant.SetValue("tenant-fixture")
	d.fClient.SetValue("client-fixture")
	d.fScope.SetValue("https://scope.fixture.invalid/.default")
	opts, err := d.currentOptions()
	if err != nil {
		t.Fatal(err)
	}
	opts.Password, opts.RememberPassword = "must-not-be-saved", true
	a.rememberConnection(opts)
	waitForSaves(t, a)
	disk := config.Load()
	if len(disk.Connections) != 2 {
		t.Fatalf("%d saved connections, want the password one and the Entra one", len(disk.Connections))
	}
	if got := disk.Connections[0]; got.Password != saved.Password || got.Profile != saved.Profile || got.AuthMethod != config.AuthPassword {
		t.Errorf("the password entry changed: %+v", got)
	}
	got := disk.Connections[1]
	if got.AuthMethod != config.AuthEntraMFA || got.TenantID != "tenant-fixture" || got.ClientID != "client-fixture" ||
		got.TokenScope != "https://scope.fixture.invalid/.default" || got.Password != "" || got.RememberPassword {
		t.Errorf("saved Entra entry = %+v", got)
	}
	d.setAuthentication(config.AuthPassword)
	d.reloadHistory()
	d.applyHistory(0) // the most recent
	if d.auth != config.AuthEntraMFA || d.fTenant.Value() != "tenant-fixture" || d.fClient.Value() != "client-fixture" ||
		d.fScope.Value() != "https://scope.fixture.invalid/.default" || !connectReachable(d, d.fScope) {
		t.Error("History did not bring the Entra settings back")
	}
	d.applyHistory(1)
	if d.auth != config.AuthPassword || d.fPassword.Value() != saved.Password || d.fTenant.Value() != "" {
		t.Error("the password row kept Entra settings")
	}
	d.Hide()
}

// An IAM method takes no password, keeps the pages and Custom Properties, and
// only AWS has a profile and region. The settings are saved and come back.
func TestIAMForm(t *testing.T) {
	a, d := newConnectApp(t)
	d.Show()
	defer d.Hide()
	d.fPassword.SetValue("typed")
	d.setAuthentication(config.AuthAWSIAM)
	d.fHost.SetValue("db.abc.eu-west-1.rds.amazonaws.com")
	d.fUser.SetValue("app")
	d.fAWSProfile.SetValue(" prod ")
	d.fAWSRegion.SetValue("eu-west-1")
	d.layoutFields()
	for _, f := range []focusable{d.fPassword, d.cbRemember, d.fTenant} {
		if connectReachable(d, f) {
			t.Errorf("%T is reachable for AWS IAM", f)
		}
	}
	for _, f := range []focusable{d.fAWSProfile, d.fAWSRegion, d.ddSSLMode, d.ddService, d.fExtraProps} {
		if !connectReachable(d, f) {
			t.Errorf("%T is not reachable for AWS IAM", f)
		}
	}
	d.refreshConnStr()
	if s := d.fConnStr.Text(); strings.Contains(s, "password") || !strings.Contains(s, "sslmode=require") {
		t.Errorf("connection string %q: want TLS and no password", s)
	}
	if err := d.applyConnString("host=h password=p"); err == nil {
		t.Error("a password in the string was dropped silently")
	}
	opts, err := d.currentOptions()
	if err != nil || opts.Password != "" || opts.AWSProfile != "prod" || opts.AWSRegion != "eu-west-1" {
		t.Fatalf("options = %+v, %v", opts, err)
	}
	a.rememberConnection(opts)
	d.setAuthentication(config.AuthGoogleIAM)
	if connectReachable(d, d.fAWSProfile) {
		t.Error("Google IAM shows the AWS profile")
	}
	if opts, _ := d.currentOptions(); opts.AWSProfile != "" {
		t.Error("a hidden AWS profile was kept")
	}
	d.reloadHistory()
	d.applyHistory(0)
	if d.auth != config.AuthAWSIAM || d.fAWSProfile.Value() != "prod" {
		t.Error("History did not bring the IAM settings back")
	}
	waitForSaves(t, a)
}

func TestEntraFabricScopeLayoutAndQueryOnlyRestriction(t *testing.T) {
	a, d := entraConnectDialog(t)
	d.fHost.SetValue("item--x.2.daily.horizondb.fabric.microsoft.com")
	d.layoutFields()
	if !connectReachable(d, d.fScope) || d.fScope.Bounds().Y >= d.ButtonRowY()-1 {
		t.Fatal("Fabric scope is not a reachable field above the buttons")
	}
	d.fHost.SetValue("fixture.postgres.database.azure.com")
	d.layoutFields()
	if connectReachable(d, d.fScope) {
		t.Fatal("Azure retained the Fabric-only scope field")
	}
	d.Hide()
	qp := a.openQueryWithText(nil, "", "")
	d.ShowForQueryPanel(qp, nil)
	d.setAuthentication(config.AuthEntraMFA)
	if d.usingEntra() || !connectReachable(d, d.ddAuth) {
		t.Fatal("standalone query window took Entra, or lost Authentication")
	}
	// Its list has the other methods, each laying the form out.
	for _, m := range config.AllAuthMethods() {
		if got := d.authChoice.Select(m); got != m.Ordinary() {
			t.Errorf("query window offers %s: %v", m.Label(), got)
		}
	}
	d.authChoice.Select(config.AuthAWSIAM)
	d.syncAuthentication()
	if d.auth != config.AuthAWSIAM || !connectReachable(d, d.fAWSProfile) {
		t.Error("picking AWS IAM did not lay its form out")
	}
	d.Hide()
	if m, _ := d.authChoice.Selected(); m != config.AuthAWSIAM || !d.authChoice.Select(config.AuthEntraMFA) {
		t.Errorf("after the query window: %s selected, or Entra not offered to a server connection", m.Label())
	}
}

func TestConnectTestingMarkersAndEntraWarning(t *testing.T) {
	const warning = "* these fields require proper testing"
	for _, method := range []config.AuthMethod{config.AuthPassword, config.AuthEntraMFA, config.AuthEntraDeviceCode} {
		for _, fabric := range []bool{false, true} {
			for _, width := range []int{connectOnePaneWidth, connectTwoPaneWidth} {
				t.Run(fmt.Sprintf("auth=%d/fabric=%t/width=%d", method, fabric, width), func(t *testing.T) {
					_, d := newConnectApp(t)
					d.Show()
					defer d.Hide()
					d.setAuthentication(method)
					if fabric {
						d.fHost.SetValue("fixture.region.daily.horizondb.fabric.microsoft.com")
					} else {
						d.fHost.SetValue("fixture.postgres.database.azure.com")
					}
					d.SetSize(width, connectDialogHeight)
					screen := core.NewBuffer(140, 40)
					d.Draw(screen)
					rows := screen.Rows()
					text := strings.Join(rows, "\n")
					if !strings.Contains(text, "* Root Certificate") {
						t.Error("Root Certificate is missing its testing marker")
					}
					if method == config.AuthPassword {
						if strings.Contains(text, warning) || strings.Contains(text, "* Tenant ID") {
							t.Error("ordinary authentication shows Entra testing guidance")
						}
						return
					}
					for _, label := range []string{"* Tenant ID (opt.)", "* Client ID (opt.)"} {
						if !strings.Contains(text, label) {
							t.Errorf("missing complete testing-marked label %q", label)
						}
					}
					if strings.Contains(text, "* Token Scope (opt.)") != fabric {
						t.Error("Fabric scope testing marker is missing or shown for Azure")
					}
					if d.fTenant.InputX() != d.fHost.InputX() ||
						d.fClient.InputX() != d.fHost.InputX() ||
						d.fRootCert.InputX() != d.fHost.InputX() ||
						fabric && d.fScope.InputX() != d.fHost.InputX() {
						t.Error("testing markers misaligned the input fields")
					}
					tlsRow := -1
					for y, row := range rows {
						if strings.Contains(row, "TLS: verify-full") {
							tlsRow = y
							break
						}
					}
					if tlsRow < 1 || !strings.Contains(rows[tlsRow-1], warning) {
						t.Error("complete testing warning is not immediately above TLS")
					}
				})
			}
		}
	}
}

func TestEntraAzureIgnoresHiddenFabricScope(t *testing.T) {
	a, d := entraConnectDialog(t)
	d.fScope.SetValue("https://scope.fixture.invalid/.default")
	var calls atomic.Int32
	a.entraDial = func(context.Context, *db.EntraConfig, func(db.DeviceCodePrompt), func(string)) (*db.ServerConn, error) {
		calls.Add(1)
		return nil, errors.New("fixture acquisition reached")
	}
	opts, _ := d.currentOptions()
	d.startConnect(opts)
	drainUntil(t, a, func() bool { return calls.Load() == 1 }, "Azure acquisition without the hidden Fabric scope")
	d.Hide()
}

func TestEntraWithoutRegistrationReachesSignIn(t *testing.T) {
	for _, method := range []config.AuthMethod{config.AuthEntraMFA, config.AuthEntraDeviceCode} {
		t.Run(fmt.Sprint(method), func(t *testing.T) {
			a, d := entraConnectDialog(t)
			d.setAuthentication(method)
			d.fTenant.SetValue("")
			d.fClient.SetValue("")
			var calls atomic.Int32
			a.entraDial = func(context.Context, *db.EntraConfig, func(db.DeviceCodePrompt), func(string)) (*db.ServerConn, error) {
				calls.Add(1)
				return nil, errors.New("fixture default SDK sign-in reached")
			}
			d.ButtonGroup().Run(connectBtnConnect)
			drainUntil(t, a, func() bool { return calls.Load() == 1 && !d.connecting }, "SDK sign-in without registration fields")
		})
	}
}

func TestEntraFabricWithoutScopeReachesSignIn(t *testing.T) {
	for _, method := range []config.AuthMethod{config.AuthEntraMFA, config.AuthEntraDeviceCode} {
		t.Run(fmt.Sprint(method), func(t *testing.T) {
			a, d := entraConnectDialog(t)
			d.setAuthentication(method)
			d.fHost.SetValue("fixture.region.daily.horizondb.fabric.microsoft.com")
			d.fTenant.SetValue("")
			d.fClient.SetValue("")
			d.fScope.SetValue("")
			var calls atomic.Int32
			a.entraDial = func(context.Context, *db.EntraConfig, func(db.DeviceCodePrompt), func(string)) (*db.ServerConn, error) {
				calls.Add(1)
				return nil, errors.New("fixture default HorizonDB sign-in reached")
			}
			d.ButtonGroup().Run(connectBtnConnect)
			drainUntil(t, a, func() bool { return calls.Load() == 1 && !d.connecting }, "HorizonDB sign-in without scope override")
		})
	}
}

// Authentication sits on the properties page (the string tab is ordinary
// authentication only): focusing it from the string tab switches pages, and
// its open list is drawn over the fields below it.
func TestAuthenticationListDrawsOverTheFields(t *testing.T) {
	_, d := newConnectApp(t)
	d.Show()
	d.setTab(connectTabString)
	d.focusWidget(d.ddAuth)
	if d.tab() != connectTabProperties || d.focusedWidget() != focusable(d.ddAuth) {
		t.Fatalf("focusing Authentication left tab %d, focus %T", d.tab(), d.focusedWidget())
	}
	d.HandleKey(key(tcell.KeyEnter))
	if !d.ddAuth.OverlayActive() {
		t.Fatal("authentication dropdown did not open")
	}
	screen := core.NewBuffer(140, 40)
	d.Draw(screen)
	rows := strings.Join(screen.Rows(), "\n")
	if !strings.Contains(rows, "Microsoft Entra MFA") || !strings.Contains(rows, "Microsoft Entra Device Code") {
		t.Fatal("authentication options were not drawn over the fields")
	}
	d.Hide()
}

func TestEntraInvalidInputNeverStartsAcquisition(t *testing.T) {
	for _, name := range []string{"host", "tenant", "environment", "certificate", "port"} {
		t.Run(name, func(t *testing.T) {
			a, d := entraConnectDialog(t)
			var calls atomic.Int32
			a.entraDial = func(context.Context, *db.EntraConfig, func(db.DeviceCodePrompt), func(string)) (*db.ServerConn, error) {
				calls.Add(1)
				return nil, errors.New("acquisition must not run")
			}
			switch name {
			case "host":
				d.fHost.SetValue("fixture.postgres.database.azure.com.evil.invalid")
			case "tenant":
				d.fTenant.SetValue("invalid tenant")
			case "environment":
				t.Setenv("PGHOST", "conflict.invalid")
			case "certificate":
				d.fRootCert.SetValue(filepath.Join(t.TempDir(), "missing.pem"))
			case "port":
				d.fPort.SetValue("0")
			}
			d.ButtonGroup().Run(connectBtnConnect)
			if calls.Load() != 0 || a.entraAttempt != nil || d.connecting {
				t.Fatal("invalid configuration reached acquisition or reserved the slot")
			}
		})
	}
}

func TestEntraStandaloneQueryAndBypassedStringPathsStayBlocked(t *testing.T) {
	for _, method := range []config.AuthMethod{config.AuthEntraMFA, config.AuthEntraDeviceCode} {
		a, d := entraConnectDialog(t)
		d.setAuthentication(method)
		var calls atomic.Int32
		a.entraDial = func(context.Context, *db.EntraConfig, func(db.DeviceCodePrompt), func(string)) (*db.ServerConn, error) {
			calls.Add(1)
			return nil, errors.New("must not acquire")
		}
		d.Hide()
		qp := a.openQueryWithText(nil, "", "")
		qp.connectSource = &db.ServerConn{Opts: config.Connection{AuthMethod: method}}
		d.ShowForQueryPanel(qp, nil)
		if d.Visible() || a.statusText != entraUnsupportedMessage {
			t.Fatal("pending Entra tab opened standalone Connect")
		}
		qp.conn, qp.connectSource = qp.connectSource, nil
		d.ShowForQueryPanel(qp, nil)
		if d.Visible() {
			t.Fatal("Entra tab opened standalone Connect")
		}
		d.target = qp
		d.startConnect(config.Connection{AuthMethod: method})
		if calls.Load() != 0 || a.entraAttempt != nil || d.connecting {
			t.Fatal("direct query Connect bypassed the root-only acquisition guard")
		}
		if err := d.applyConnString("host=ordinary"); err == nil || err.Error() != entraUnsupportedMessage {
			t.Fatal("direct string application bypassed the Entra guard")
		}
	}
}

func TestEntraCancelReleasesSlotBeforeProviderReturns(t *testing.T) {
	for _, connecting := range []bool{false, true} {
		t.Run(map[bool]string{false: "signing-in", true: "connecting"}[connecting], func(t *testing.T) {
			a, d := entraConnectDialog(t)
			unblock := make(chan struct{})
			defer close(unblock)
			var calls atomic.Int32
			a.entraDial = func(ctx context.Context, _ *db.EntraConfig, _ func(db.DeviceCodePrompt), phase func(string)) (*db.ServerConn, error) {
				calls.Add(1)
				if connecting {
					phase("Connecting...")
				}
				<-unblock
				return nil, ctx.Err()
			}
			opts, _ := d.currentOptions()
			d.startConnect(opts)
			drainUntil(t, a, func() bool {
				return calls.Load() == 1 && (!connecting || d.connectLabel == "Connecting...")
			}, "the selected initial phase")
			d.startConnect(opts)
			if calls.Load() != 1 {
				t.Fatal("repeated Connect started another acquisition")
			}
			oldRelease := d.connectRelease
			d.HandleKey(key(tcell.KeyEscape))
			if d.connecting || a.entraAttempt != nil {
				t.Fatal("Cancel waited for the external provider")
			}
			d.Show()
			d.startConnect(opts)
			second := a.entraAttempt
			if second == nil {
				t.Fatal("immediate retry did not reserve a fresh slot")
			}
			oldRelease()
			if a.entraAttempt != second || !d.connecting {
				t.Fatal("old cancellation released a newer attempt")
			}
			d.Hide()
		})
	}
}

func TestEntraLateCompletionSchedulesCannotAffectRetry(t *testing.T) {
	orders := []string{"pfr", "prf", "fpr", "frp", "rpf", "rfp"}
	for _, method := range []config.AuthMethod{config.AuthEntraMFA, config.AuthEntraDeviceCode} {
		for i, order := range orders {
			for _, success := range []bool{false, true} {
				t.Run(fmt.Sprintf("method=%d/order=%s/success=%t", method, order, success), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						a, d := entraConnectDialog(t)
						defer d.Hide()
						d.setAuthentication(method)
						type completion struct {
							sc  *db.ServerConn
							err error
						}
						type hooks struct {
							prompt func(db.DeviceCodePrompt)
							phase  func(string)
							result chan completion
						}
						started := make(chan hooks, 2)
						shutdown := make(chan struct{})
						defer close(shutdown)
						a.entraDial = func(_ context.Context, _ *db.EntraConfig, prompt func(db.DeviceCodePrompt), phase func(string)) (*db.ServerConn, error) {
							h := hooks{prompt, phase, make(chan completion, 1)}
							started <- h
							select {
							case result := <-h.result:
								return result.sc, result.err
							case <-shutdown:
								return nil, context.Canceled
							}
						}
						opts, _ := d.currentOptions()
						d.startConnect(opts)
						synctest.Wait()
						first := <-started
						oldRelease := d.connectRelease
						d.Hide()
						d.Show()
						d.startConnect(opts)
						synctest.Wait()
						second := <-started
						current := a.entraAttempt
						second.prompt(db.DeviceCodePrompt{URL: testDeviceCode.URL, Code: "CURRENT-FIXTURE"})
						a.drainPending()
						status, label := a.statusText, d.connectLabel
						var late *db.ServerConn
						if success {
							late = &db.ServerConn{Opts: opts}
						}
						for _, event := range order {
							switch event {
							case 'p':
								first.prompt(db.DeviceCodePrompt{URL: testDeviceCode.URL, Code: "STALE-FIXTURE"})
							case 'f':
								first.phase("Connecting...")
							case 'r':
								result := completion{sc: late}
								if !success {
									result.err = errors.New("stale provider rejection")
								}
								first.result <- result
							}
							synctest.Wait()
							if i%2 == 0 {
								a.drainPending()
							}
						}
						a.drainPending()
						synctest.Wait()
						oldRelease()
						if current == nil || a.entraAttempt != current || !d.connecting ||
							a.statusText != status || d.connectLabel != label ||
							a.entraWorkspace != nil || len(a.connections) != 0 {
							t.Fatal("late callbacks released, repainted or attached to the retry")
						}
						if late != nil && late.IsOpen() {
							t.Fatal("abandoned successful result was not closed")
						}
						if prompt, ok := builtDialog[*DeviceCodeDialog](a); method == config.AuthEntraDeviceCode {
							if !ok || !prompt.Visible() || prompt.prompt.Code != "CURRENT-FIXTURE" {
								t.Fatal("stale callback changed the current Device Code prompt")
							}
						} else if ok && prompt.Visible() {
							t.Fatal("Browser attempt displayed a Device Code prompt")
						}
						second.result <- completion{err: errors.New("current provider rejection")}
						synctest.Wait()
						a.drainPending()
						synctest.Wait()
						if a.entraAttempt != nil || d.connecting || !strings.Contains(a.statusText, "current provider rejection") {
							t.Fatal("current provider completion failed to release its own attempt")
						}
						if prompt, ok := builtDialog[*DeviceCodeDialog](a); ok && (prompt.Visible() || prompt.prompt.Code != "") {
							t.Fatal("finished attempt retained its Device Code prompt")
						}
						d.Hide()
					})
				})
			}
		}
	}
}

func TestEntraParentDeadlineReleasesUnresponsiveAttempt(t *testing.T) {
	a, d := entraConnectDialog(t)
	opts, _ := d.currentOptions()
	cfg, err := db.ValidateEntra(db.EntraDraft{
		Connection: opts, TenantID: d.fTenant.Value(), ClientID: d.fClient.Value(),
	})
	if err != nil {
		t.Fatal(err)
	}
	unblock := make(chan struct{})
	defer close(unblock)
	a.entraDial = func(context.Context, *db.EntraConfig, func(db.DeviceCodePrompt), func(string)) (*db.ServerConn, error) {
		<-unblock
		return nil, errors.New("late provider result")
	}
	ctx, cancel := context.WithCancel(context.Background())
	var received error
	release := a.connectEntra(ctx, opts, cfg, func(err error) bool { received = err; return true }, nil)
	defer release()
	cancel()
	drainUntil(t, a, func() bool { return a.entraAttempt == nil }, "local attempt cancellation")
	if !errors.Is(received, context.Canceled) {
		t.Fatal("external completion was required to release the attempt")
	}
}

func TestEntraLocalPhaseDeadlinesAndInitialFailureAllowRetry(t *testing.T) {
	for _, fabric := range []bool{false, true} {
		for _, connecting := range []bool{false, true} {
			t.Run(fmt.Sprintf("fabric=%t/connecting=%t", fabric, connecting), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					a, d := entraConnectDialog(t)
					if fabric {
						d.fHost.SetValue("fixture.daily.horizondb.fabric.microsoft.com")
					}
					a.entraDial = func(ctx context.Context, _ *db.EntraConfig, _ func(db.DeviceCodePrompt), phase func(string)) (*db.ServerConn, error) {
						if connecting {
							phase("Connecting...")
						}
						<-ctx.Done()
						return nil, ctx.Err()
					}
					opts, _ := d.currentOptions()
					d.startConnect(opts)
					synctest.Wait()
					a.drainPending()
					bound := 5 * time.Minute
					if connecting {
						bound = 30 * time.Second
						if fabric {
							bound = 2 * time.Minute
						}
					}
					time.Sleep(bound - time.Nanosecond)
					a.drainPending()
					if a.entraAttempt == nil {
						t.Fatal("attempt ended before its phase deadline")
					}
					time.Sleep(time.Nanosecond)
					synctest.Wait()
					a.drainPending()
					if a.entraAttempt != nil || d.connecting || !d.Visible() {
						t.Fatal("phase deadline did not return to a usable Connect form")
					}
					a.entraDial = func(context.Context, *db.EntraConfig, func(db.DeviceCodePrompt), func(string)) (*db.ServerConn, error) {
						return nil, errors.New("fixture connection refused")
					}
					d.startConnect(opts)
					synctest.Wait()
					a.drainPending()
					if a.entraAttempt != nil || d.connecting || !strings.Contains(a.statusText, "fixture connection refused") {
						t.Fatal("initial dial failure did not release a retryable attempt")
					}
					d.Hide()
					synctest.Wait()
					a.drainPending()
				})
			})
		}
	}
}

// isolateLibpq points the service and password files at a temp service file
// with two entries and an empty password file, and clears the PG* variables
// that would otherwise decide what a dialog shows.
func isolateLibpq(t *testing.T) {
	t.Helper()
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "PG") {
			t.Setenv(name, "")
			os.Unsetenv(name)
		}
	}
	dir := t.TempDir()
	svc := filepath.Join(dir, "svc.conf")
	if err := os.WriteFile(svc, []byte("[pg18]\nhost=h18\nport=5418\n[pg15]\nhost=h15\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pass := filepath.Join(dir, "pgpass")
	if err := os.WriteFile(pass, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PGSERVICEFILE", svc)
	t.Setenv("PGPASSFILE", pass)
}

// newConnectApp is a frame App wide enough for the two-pane dialog, with
// the libpq files isolated and the config's saves sandboxed.
func newConnectApp(t *testing.T, saved ...config.Connection) (*App, *ConnectDialog) {
	t.Helper()
	isolateLibpq(t)
	scratchConfigHome(t)
	a := newFrameApp(140, 40)
	for _, c := range saved {
		a.cfg.AddOrUpdate(c)
	}
	d := a.connectDialog()
	return a, d
}

// connectReachable reports whether w is a stop of the outer ring or a row of
// the properties page.
func connectReachable(d *ConnectDialog, w focusable) bool {
	if dialogs.IndexOfFocusable(d.focusable, w) >= 0 {
		return true
	}
	field, ok := w.(propsheet.Field)
	if !ok {
		return false
	}
	for _, row := range d.properties.Rows() {
		if fr, ok := row.(*propsheet.FieldRow); ok && fr.Field == field {
			return true
		}
	}
	return false
}

// History rows fit the pane, and the port and user — what tells two entries
// for one host apart — are never cut, a profile prefix included.
func TestMatchLabelKeepsPortAndUser(t *testing.T) {
	long := strings.Repeat("h", 40)
	for _, c := range []config.Connection{
		{Host: "db1", Database: "app", User: "alice"},
		{Host: long, Port: 5433, Database: strings.Repeat("d", 40), User: "alice"},
		{Host: "ubusql2", Port: 5415, Database: "radu", User: "radu", Profile: "lab15"},
		{Host: long, Port: 5415, Database: long, User: "radu", Profile: "a-long-profile-name"},
		{Service: "pg18"},
	} {
		got := matchLabel(c)
		if w := core.DisplayWidth(got); w > historyLabelWidth {
			t.Errorf("%+v: %q is %d columns, budget %d", c, got, w, historyLabelWidth)
		}
		if c.User != "" && !strings.HasSuffix(got, " "+c.User) {
			t.Errorf("%+v: %q cut the user", c, got)
		}
		if c.Port != 0 && !strings.Contains(got, ":5415") && !strings.Contains(got, ":5433") {
			t.Errorf("%+v: %q cut the port", c, got)
		}
	}
	if got := matchLabel(config.Connection{Service: "pg18"}); got != "service pg18" {
		t.Errorf("service-only label %q", got)
	}
	if got := matchLabel(config.Connection{Host: "db1", Port: 5432, Database: "app", User: "u"}); got != "db1/app u" {
		t.Errorf("default port shown: %q", got)
	}
}

// A connection string, URI or keyword/value, fills the fields; Custom
// Properties takes its runtime parameters; the masked password keeps the one
// typed.
func TestConnectionStringFillsTheFields(t *testing.T) {
	_, d := newConnectApp(t)
	d.fPassword.SetValue("typed")
	if err := d.applyConnString("postgres://alice:" + pgmo.MaskedPassword + "@db1:5433/app?sslmode=verify-full&sslrootcert=/ca.pem&search_path=app&service=pg18"); err != nil {
		t.Fatal(err)
	}
	opts, err := d.currentOptions()
	if err != nil {
		t.Fatal(err)
	}
	want := config.Connection{
		Host: "db1", Port: 5433, Database: "app", User: "alice", Password: "typed",
		Service: "pg18", SSLMode: pgmo.SSLModeVerifyFull, SSLRootCert: "/ca.pem",
		ExtraProperties: "search_path=app",
	}
	if opts != want {
		t.Errorf("got  %+v\nwant %+v", opts, want)
	}

	// A real password replaces it; a string without one clears it.
	if err := d.applyConnString("host=db2 password=new"); err != nil {
		t.Fatal(err)
	}
	if d.fPassword.Value() != "new" || d.fDatabase.Value() != "" || d.service() != "" {
		t.Errorf("after host=db2: password %q, database %q, service %q", d.fPassword.Value(), d.fDatabase.Value(), d.service())
	}
	if err := d.applyConnString("host=db2"); err != nil || d.fPassword.Value() != "" {
		t.Errorf("no password in the string: %q, %v", d.fPassword.Value(), err)
	}
}

// What the dialog has no field for is refused, not dropped, and the form is
// left as it was.
func TestConnectionStringRefusesWhatNoFieldHolds(t *testing.T) {
	_, d := newConnectApp(t)
	d.fHost.SetValue("keep")
	for in, want := range map[string]string{
		"host=db1 application_name=x":           "application_name",
		"host=db1 target_session_attrs=any":     "target_session_attrs",
		"host=db1 channel_binding=require":      "channel_binding",
		"postgres://db1:5432,db2:5433/app":      "a different port per host",
		"host=db1 sslcert=/c.crt sslkey=/c.key": "sslcert",
		"host=db1 port=99999":                   "port",
	} {
		err := d.applyConnString(in)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want it to name %q", in, err, want)
		}
		if d.fHost.Value() != "keep" {
			t.Fatalf("%q changed Host to %q", in, d.fHost.Value())
		}
	}
}

// Text typed on the Connection String tab is applied when the tab is left;
// text that does not parse keeps the tab, with the reason shown.
func TestLeavingTheStringTabAppliesIt(t *testing.T) {
	_, d := newConnectApp(t)
	d.Show()
	d.setTab(connectTabString)
	d.fConnStr.SetText("host=db9 dbname=x")
	d.setTab(connectTabProperties)
	if d.tab() != connectTabProperties || d.fHost.Value() != "db9" || d.fDatabase.Value() != "x" {
		t.Fatalf("tab %v, host %q, database %q", d.tab(), d.fHost.Value(), d.fDatabase.Value())
	}
	d.setTab(connectTabString)
	if got := d.fConnStr.Text(); got != "host=db9 dbname=x" {
		t.Errorf("rebuilt string %q", got)
	}
	d.fConnStr.SetText("host='unterminated")
	d.setTab(connectTabProperties)
	if d.tab() != connectTabString || d.connStrErr == "" {
		t.Errorf("a bad string left the tab (%v) or showed no error (%q)", d.tab(), d.connStrErr)
	}
	if d.fHost.Value() != "db9" {
		t.Errorf("a bad string changed Host to %q", d.fHost.Value())
	}
}

// What the dialog has no field for is refused by keyword, never by a piece of
// a secret: not a word of a quoted value, nor an unknown keyword, which may be
// the rest of an unquoted password.
func TestConnectionStringRefusalShowsNoSecret(t *testing.T) {
	_, d := newConnectApp(t)
	d.Show()
	for in, want := range map[string]string{
		"host=h sslpassword='s3cretA s3cretB s3cretC=1'": "no field for sslpassword",
		"host=h password=s3cretA s3cretB!=s3cretC":       "an unknown keyword",
		"postgres://h/db?password=s3cretA&s3cretB!=x":    "an unknown keyword",
		"host=h passfile='/a s3cretB' password=s3cretA":  "no field for passfile",
		"host=a,b port=1,2 password='s3cretA s3cretB'":   "a different port per host",
	} {
		err := d.applyConnString(in)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", in, err, want)
		} else if strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%q: the refusal shows a piece of the secret: %v", in, err)
		}
	}
}

// The string is rebuilt from the fields when one is left, password masked.
func TestConnectionStringFollowsTheFields(t *testing.T) {
	_, d := newConnectApp(t)
	d.Show()
	d.fHost.SetValue("db1")
	d.fPassword.SetValue("s3cret")
	d.fPort.SetValue("5433")
	d.moveFocus(+1)
	want := "host=db1 port=5433 password=" + pgmo.MaskedPassword
	if got := d.fConnStr.Text(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	d.fPort.SetValue("abc")
	d.moveFocus(+1)
	if got := d.fConnStr.Text(); !strings.Contains(got, `the port "abc"`) {
		t.Errorf("a bad port previewed as %q", got)
	}
}

// Show pre-fills the most recent saved connection into an empty form only,
// with History focused; an empty History leaves focus on Host, where Enter
// connects.
func TestShowPrefillsOnlyAnEmptyForm(t *testing.T) {
	_, d := newConnectApp(t)
	d.Show()
	if d.focusedWidget() != focusable(d.fHost) {
		t.Errorf("empty History: focus on %T, want Host", d.focusedWidget())
	}
	d.Hide()

	_, d = newConnectApp(t,
		config.Connection{Host: "old", User: "u"},
		config.Connection{Service: "pg18", SSLMode: "sometimes"})
	d.Show()
	if d.service() != "pg18" || d.focusedWidget() != focusable(d.history) {
		t.Errorf("service %q, focus %T", d.service(), d.focusedWidget())
	}
	// A saved sslmode the dialog does not offer is shown as it is, selected.
	if d.sslMode() != "sometimes" || d.ddSSLMode.Value() != "sometimes" {
		t.Errorf("unknown sslmode shown as %q (%q)", d.ddSSLMode.Value(), d.sslMode())
	}
	d.Hide()
	d.resetForm()
	d.fHost.SetValue("typing")
	d.Show()
	if d.fHost.Value() != "typing" {
		t.Errorf("Show replaced a half-typed host with %q", d.fHost.Value())
	}
}

// Delete asks first, then removes the entry and moves the form onto the row
// that took its place.
func TestDeleteRemovesTheHighlightedEntry(t *testing.T) {
	a, d := newConnectApp(t,
		config.Connection{Host: "first", User: "u"},
		config.Connection{Host: "second", User: "u"})
	d.Show()
	if d.fHost.Value() != "second" {
		t.Fatalf("prefilled %q", d.fHost.Value())
	}
	d.ButtonGroup().Run(connectBtnDelete)
	a.modals.Sync()
	if len(a.cfg.Connections) != 2 {
		t.Fatal("deleted before the confirmation")
	}
	a.handleKey(key(tcell.KeyLeft)) // No to Yes
	a.handleKey(key(tcell.KeyEnter))
	waitForSaves(t, a)
	if len(a.cfg.Connections) != 1 || a.cfg.Connections[0].Host != "first" {
		t.Errorf("saved connections %+v", a.cfg.Connections)
	}
	if d.fHost.Value() != "first" || d.history.Selected() != 0 {
		t.Errorf("form on %q, highlight %d", d.fHost.Value(), d.history.Selected())
	}
}

// While an attempt runs only Cancel answers; Cancel aborts the dial and the
// dialog closes with nothing added.
func TestCancelAbortsTheAttempt(t *testing.T) {
	a, d := newConnectApp(t)
	d.Show()
	a.modals.Sync()
	// A dial that waits for its context: a non-routable address with no
	// timeout of its own before the attempt's.
	d.fHost.SetValue("10.255.255.1")
	d.ButtonGroup().Run(connectBtnConnect)
	if !d.connecting {
		t.Fatal("Connect did not start an attempt")
	}
	if g := d.ButtonGroup(); g.Enabled(connectBtnConnect) || g.Enabled(connectBtnNew) || !g.Enabled(connectBtnCancel) {
		t.Errorf("gating while connecting: Connect %v, New %v, Cancel %v",
			g.Enabled(connectBtnConnect), g.Enabled(connectBtnNew), g.Enabled(connectBtnCancel))
	}
	d.fHost.SetValue("x")
	d.HandleKey(tuikittest.Rune('y'))
	if d.fHost.Value() != "x" {
		t.Error("a key reached a field mid-attempt")
	}
	d.HandleKey(key(tcell.KeyEscape))
	if d.connecting || d.Visible() {
		t.Errorf("after Escape: connecting %v, visible %v", d.connecting, d.Visible())
	}
	drainUntil(t, a, func() bool { return strings.HasPrefix(a.statusText, "Cancelled connecting") }, "the cancel to be reported")
	if len(a.connections) != 0 || len(a.cfg.Connections) != 0 {
		t.Errorf("a cancelled attempt left %d connections, %d saved", len(a.connections), len(a.cfg.Connections))
	}
}

// A query window's Connect pre-fills its live connection, whose password and
// SSH secret were in memory only unless asked for: Remember stays as it was,
// or the reconnect would save them (gossms 3afd2cfd).
func TestConnectForQueryPanelKeepsRememberAsTheConnectionHadIt(t *testing.T) {
	for _, remember := range []bool{false, true} {
		a, d := newConnectApp(t)
		qp := a.openQueryWithText(nil, "", "")
		qp.conn = &db.ServerConn{Opts: config.Connection{Host: "live.example", User: "u",
			Password: "pw", RememberPassword: remember,
			SSH: config.SSHTunnel{Host: "bastion", User: "s", Auth: config.SSHAuthPassword, Secret: "sp", RememberSecret: remember}}}
		d.ShowForQueryPanel(qp, nil)
		opts, _ := d.connectOptions()
		if d.cbRemember.Checked() != remember || opts.RememberPassword != remember || opts.SSH.RememberSecret != remember {
			t.Errorf("remembered %v: Remember Password %v, saved %v, SSH %v", remember,
				d.cbRemember.Checked(), opts.RememberPassword, opts.SSH.RememberSecret)
		}
		d.Hide()
	}
}

// A query window's own connection keeps the IAM sign-in the form was left with,
// and is not offered the Entra connections, which it cannot make.
func TestConnectForQueryPanelWithCloudConnections(t *testing.T) {
	password := config.Connection{Host: "plain", User: "u"}
	aws := config.Connection{Host: "db.abc.eu-west-1.rds.amazonaws.com", User: "app", AuthMethod: config.AuthAWSIAM, AWSProfile: "prod"}
	entra := config.Connection{Host: "fixture.postgres.database.azure.com", Database: "postgres", User: "u", AuthMethod: config.AuthEntraMFA}
	a, d := newConnectApp(t, password, aws, entra)
	qp := a.openQueryWithText(nil, "", "")
	d.ShowForQueryPanel(qp, nil)
	if opts, _ := d.currentOptions(); d.savedCount() != 2 || opts.Host != aws.Host || opts.AuthMethod != config.AuthAWSIAM {
		t.Errorf("first showing: %d rows, form %+v; want the newest that is not Entra", d.savedCount(), opts)
	}
	d.Hide()
	d.ShowForQueryPanel(qp, nil)
	if opts, _ := d.currentOptions(); opts.AuthMethod != config.AuthAWSIAM || opts.AWSProfile != "prod" {
		t.Errorf("shown again, the IAM form became %+v", opts)
	}
	d.Hide()
	d.Show()
	if d.savedCount() != 3 {
		t.Errorf("a server connection lists %d saved, want 3", d.savedCount())
	}
	d.Hide()
}

// Entries for one server and role that differ in the sign-in read apart, in
// History and in the message that deletes one.
func TestConnectionLabelsNameTheSignIn(t *testing.T) {
	for _, width := range []int{0, historyLabelWidth} {
		seen := map[string]bool{}
		for _, m := range config.AllAuthMethods() {
			l := connectionLabel(config.Connection{Host: "fixture.postgres.database.azure.com", Database: "postgres", User: "app", AuthMethod: m}, width)
			if seen[l] || width > 0 && core.DisplayWidth(l) > width {
				t.Errorf("width %d, %s: label %q repeats or does not fit", width, m.Label(), l)
			}
			seen[l] = true
		}
	}
}

// An Entra host typed in another case is the saved connection: New must not
// rename its profile.
func TestEntraHostCaseIsOneConnection(t *testing.T) {
	saved := config.Connection{Host: "fixture.postgres.database.azure.com", Database: "postgres", User: "u",
		AuthMethod: config.AuthEntraMFA, Profile: "kept"}
	_, d := newConnectApp(t, saved)
	d.Show()
	defer d.Hide()
	d.startNew()
	d.setAuthentication(config.AuthEntraMFA)
	d.fHost.SetValue("Fixture.Postgres.Database.Azure.com")
	d.fDatabase.SetValue("postgres")
	d.fUser.SetValue("u")
	d.newProfile = "other"
	opts, err := d.connectOptions()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.checkNewProfile(opts); err == nil {
		t.Error("a New for a saved connection would rename its profile")
	}
}

// A saved method this build does not know is dialled as nothing else: the list
// shows it, so the next key does not turn the form into PostgreSQL's.
func TestConnectUnknownAuthMethod(t *testing.T) {
	_, d := newConnectApp(t)
	d.Show()
	defer d.Hide()
	unknown := config.AuthMethod(99)
	d.PreFill(&config.Connection{Host: "db", User: "u", Database: "d", AuthMethod: unknown})
	d.syncAuthentication()
	if m, ok := d.authChoice.Selected(); !ok || m != unknown || d.auth != unknown {
		t.Fatalf("the form became %s (listed %s)", d.auth.Label(), m.Label())
	}
	d.PreFill(&config.Connection{Host: "db"})
	if d.authChoice.Select(unknown) {
		t.Error("the unknown method is still offered")
	}
}
