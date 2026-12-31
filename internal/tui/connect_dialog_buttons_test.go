package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/dialogs"
	"github.com/radix29/tuikit/tuikittest"
	"github.com/radix29/tuikit/widgets"
)

// Ported from gossms's connect_dialog_buttons_test.go at ebedb8c, over
// libpq's fields.

// drawnFieldText reads back the text a field actually painted into its box —
// what the user sees, as opposed to what Value() reports.
func drawnFieldText(f *widgets.InputField) string {
	s := tuikittest.NewScreen(200, 50)
	f.Draw(s)
	var b strings.Builder
	for x := f.InputX() + 1; x < f.InputX()+1+f.Width(); x++ {
		if r := s.RuneAt(x, f.Bounds().Y); r != 0 {
			b.WriteRune(r)
		}
	}
	return strings.TrimRight(b.String(), " ")
}

// twoPaneConnectDialog opens the dialog on a terminal wide enough for the
// History pane, with saved connections for it to list, drawn once.
func twoPaneConnectDialog(t *testing.T, saved ...config.Connection) *ConnectDialog {
	t.Helper()
	a, d := newConnectApp(t, saved...)
	d.Show()
	d.Draw(a.screen)
	if !d.twoPane {
		t.Fatal("a 140-column terminal did not get the History pane")
	}
	t.Cleanup(d.Hide)
	return d
}

// New clears the right pane back to the dialog's opening defaults, and
// leaves History alone: the saved connections are not what it clears.
func TestConnectNewClearsTheFormAndKeepsHistory(t *testing.T) {
	d := twoPaneConnectDialog(t,
		config.Connection{Host: "srv", Port: 5433, Database: "app", User: "u", Password: "p",
			RememberPassword: true, SSLRootCert: "/ca.pem"},
	)
	d.fExtraProps.SetText("search_path=app")
	d.setSSLMode(pgmo.SSLModeRequire)
	d.setService("pg18")

	d.ButtonGroup().Run(connectBtnNew)

	for name, got := range map[string]string{
		"Host":              d.fHost.Value(),
		"Port":              d.fPort.Value(),
		"Database":          d.fDatabase.Value(),
		"User Name":         d.fUser.Value(),
		"Password":          d.fPassword.Value(),
		"Root Certificate":  d.fRootCert.Value(),
		"Custom Properties": d.fExtraProps.Text(),
		"Service":           d.service(),
		"SSL Mode":          string(d.sslMode()),
	} {
		if got != "" {
			t.Errorf("%s = %q after New, want empty", name, got)
		}
	}
	if d.cbRemember.Checked() {
		t.Error("Remember Password stayed ticked after New")
	}
	if d.usingEntra() {
		t.Error("Authentication left on Entra after New")
	}
	if d.focusedWidget() != focusable(d.fHost) {
		t.Errorf("New focused %T, want Host", d.focusedWidget())
	}
	if !d.newRow(0) || d.savedCount() != 1 || d.history.Selected() != 0 || d.historyItems[0] != "[NEW]" {
		t.Errorf("after New: row 0 %q (new %v), %d saved, selected %d; want [NEW] selected over the 1 saved",
			d.historyItems[0], d.newRow(0), d.savedCount(), d.history.Selected())
	}
	if d.ButtonGroup().Enabled(connectBtnProfile) {
		t.Error("Profile... is enabled on an empty [NEW] form")
	}
	d.fHost.SetValue("typed")
	d.fUser.SetValue("u")
	if !d.ButtonGroup().Enabled(connectBtnProfile) {
		t.Error("Profile... stayed disabled once [NEW] had a host")
	}
	if d.historyItems[0] != "[NEW]" {
		t.Errorf("[NEW] row reads %q while typing, want it unchanged until a Connect", d.historyItems[0])
	}
	opts, _ := d.connectOptions()
	d.newAttemptFailed(opts) // what a failed Connect reports
	if d.historyItems[0] != "[NEW] typed u" {
		t.Errorf("[NEW] row reads %q after a failed Connect", d.historyItems[0])
	}
	d.fHost.SetValue("")
	d.fUser.SetValue("")
	// A second New reuses the one [NEW] row, back to a clean slate.
	d.newProfile = "half"
	d.ButtonGroup().Run(connectBtnNew)
	if !d.newRow(0) || d.savedCount() != 1 || len(d.historyConns) != 2 || d.historyItems[0] != "[NEW]" {
		t.Errorf("second New: rows %q, %d saved", d.historyItems, d.savedCount())
	}
	if d.ButtonGroup().Enabled(connectBtnDelete) {
		t.Error("Delete is enabled on the [NEW] row")
	}
	// An emptied form is what Show reads to pre-fill, so a reset dialog
	// reopens on the most recent connection rather than staying blank.
	d.Hide()
	d.Show()
	if d.fHost.Value() != "srv" || d.isNew || d.savedCount() != len(d.historyConns) {
		t.Errorf("reopening after New: Host %q, isNew %v; want the most recent connection and no [NEW] row",
			d.fHost.Value(), d.isNew)
	}
}

// In New, choosing a saved row must not move the rows under it: dropping the
// [NEW] row from OnSelect put the next connection under a double-click's
// second press (which then only selected it), and made Down from [NEW] read
// as unused, sending focus out of History.
func TestConnectLeavingNewKeepsTheRowsInPlace(t *testing.T) {
	d := twoPaneConnectDialog(t,
		config.Connection{Host: "first", User: "u"},
		config.Connection{Host: "second", User: "u"},
	)
	d.ButtonGroup().Run(connectBtnNew)
	want := d.historyConns[1].Host
	activated := ""
	d.history.OnActivate = func(i int) { activated = d.historyConns[i].Host }
	r := d.history.Bounds()
	for range 2 {
		d.HandleMouse(tcell.NewEventMouse(r.X+2, r.Y+1, tcell.Button1, 0))
		d.HandleMouse(tcell.NewEventMouse(r.X+2, r.Y+1, tcell.ButtonNone, 0))
	}
	if activated != want || d.fHost.Value() != want || d.isNew {
		t.Errorf("double-click on %s in New activated %q, form %q, isNew %v", want, activated, d.fHost.Value(), d.isNew)
	}
	if !d.newRow(0) || d.historyItems[0] != "[NEW]" || d.history.Selected() != 1 {
		t.Errorf("after leaving New: rows %q, selected %d; want [NEW] kept and the chosen row highlighted",
			d.historyItems, d.history.Selected())
	}

	d.ButtonGroup().Run(connectBtnNew)
	d.setFocus(0)
	d.HandleKey(tcell.NewEventKey(tcell.KeyDown, "", tcell.ModNone))
	if d.focusedWidget() != focusable(d.history) || d.fHost.Value() != want || d.history.Selected() != 1 {
		t.Errorf("Down from [NEW]: focus %T, form %q, selected %d", d.focusedWidget(), d.fHost.Value(), d.history.Selected())
	}
	// Back up onto [NEW] is New again: an empty form, History keeping focus.
	d.HandleKey(tcell.NewEventKey(tcell.KeyUp, "", tcell.ModNone))
	if !d.isNew || d.fHost.Value() != "" || d.focusedWidget() != focusable(d.history) {
		t.Errorf("Up onto [NEW]: isNew %v, form %q, focus %T", d.isNew, d.fHost.Value(), d.focusedWidget())
	}
}

// A New connection typed to match a saved profile's host, port, database
// and user is that profile's key: connecting it under another Profile... name
// would rename the saved profile, so Connect refuses it and dials nothing.
func TestConnectNewNamedLikeASavedConnectionIsRefused(t *testing.T) {
	d := twoPaneConnectDialog(t, config.Connection{Host: "srv", User: "u", Profile: "Saved"})
	d.ButtonGroup().Run(connectBtnNew)
	d.fHost.SetValue("srv")
	d.fUser.SetValue("u")
	d.newProfile = "Other"
	d.connectFromForm()
	if d.connecting || !d.app.alertDialog().Visible() {
		t.Fatalf("connecting %v, alert shown %v; want refused with an alert", d.connecting, d.app.alertDialog().Visible())
	}
	if p := d.app.cfg.Connections[0].Profile; p != "Saved" {
		t.Errorf("saved profile renamed to %q", p)
	}
	// Another database on the same server is another connection: allowed.
	d.app.alertDialog().Hide()
	d.fDatabase.SetValue("other")
	opts, _ := d.connectOptions()
	if err := d.newProfileClash("Other", opts.GeneratedName()); err != nil {
		t.Errorf("a new profile for another database was refused: %v", err)
	}
	// Another sign-in to the same server is another connection too.
	d.fDatabase.SetValue("")
	for _, m := range []config.AuthMethod{config.AuthEntraMFA, config.AuthAWSIAM} {
		d.setAuthentication(m)
		opts, _ := d.connectOptions()
		if opts.Profile != "Other" {
			t.Errorf("%s: a New carries the profile %q, want Other", m.Label(), opts.Profile)
		}
		if _, err := d.checkNewProfile(opts); err != nil {
			t.Errorf("%s: %v", m.Label(), err)
		}
	}
}

// A New left for a saved row leaves no orphan: reopening drops the [NEW] row,
// and the highlight stays on the row the form came from even once edited, not
// the next one up the shortened list.
func TestConnectLeavingNewLeavesNoOrphan(t *testing.T) {
	d := twoPaneConnectDialog(t,
		config.Connection{Host: "first", User: "u"},
		config.Connection{Host: "second", User: "u"},
	)
	saved := len(d.app.cfg.Connections)
	d.ButtonGroup().Run(connectBtnNew)
	d.fHost.SetValue("half-typed")
	d.history.SetSelected(1)
	d.applyHistory(1)
	want := d.historyConns[1].Host
	d.fDatabase.SetValue("edited")
	d.Hide()
	d.Show()
	if d.newRowShown || len(d.historyConns) != saved {
		t.Fatalf("reopened: [NEW] shown %v, %d rows; want the %d saved alone", d.newRowShown, len(d.historyConns), saved)
	}
	if got := d.historyConns[d.history.Selected()].Host; got != want || d.fHost.Value() != want {
		t.Errorf("reopened on %q highlighted, form %q; want %q", got, d.fHost.Value(), want)
	}
}

// Enter or a double-click on an empty [NEW] row connects nothing: pgms's
// Connect is never gated, and an empty form is libpq's defaults, which would
// be saved under the name Profile... gave the row for another connection.
func TestConnectActivatingAnEmptyNewRowDialsNothing(t *testing.T) {
	d := twoPaneConnectDialog(t, config.Connection{Host: "srv", User: "u"})
	d.ButtonGroup().Run(connectBtnNew)
	d.newProfile, d.newAllow = "Named", config.AllowRead
	d.history.OnActivate(0)
	if d.connecting || d.focusedWidget() != focusable(d.fHost) {
		t.Errorf("activating an empty [NEW]: connecting %v, focus %T; want nothing dialled, Host focused",
			d.connecting, d.focusedWidget())
	}
	// The Connect button on that form is libpq's defaults, as a bare psql:
	// allowed, but never under the name the row was given.
	if opts, _ := d.connectOptions(); opts.Profile != "" || opts.MaxAllow != "" {
		t.Errorf("an empty [NEW] form connects as profile %q (%q)", opts.Profile, opts.MaxAllow)
	}
}

// A profiled entry saved without a Name (legacy or hand-edited) is no key a
// new connection's name can clash with before the form has one.
func TestConnectNewProfileIgnoresUnnamedEntries(t *testing.T) {
	d := twoPaneConnectDialog(t)
	d.app.cfg.Connections = append(d.app.cfg.Connections, config.Connection{Host: "x", Profile: "Prod"})
	if err := d.newProfileClash("MyProfile", ""); err != nil {
		t.Errorf("naming a new connection beside an unnamed profiled entry: %v", err)
	}
	if err := d.newProfileClash("prod", ""); err == nil {
		t.Error("the name the unnamed entry has was taken")
	}
}

// Delete asks before removing, and No leaves the saved connections alone.
func TestConnectDeleteAsksFirst(t *testing.T) {
	d := twoPaneConnectDialog(t,
		config.Connection{Host: "keep", User: "u"},
		config.Connection{Host: "drop", User: "u"},
	)
	d.ButtonGroup().Run(connectBtnDelete)
	if !d.app.confirmDialog().Visible() {
		t.Fatal("Delete removed the connection without asking")
	}
	// Enter on the opening focus answers No, and so does Escape.
	answerConfirm(t, d.app, false)
	if len(d.app.cfg.Connections) != 2 {
		t.Fatalf("Enter on the opening question deleted: %d connections left, want 2", len(d.app.cfg.Connections))
	}
	d.ButtonGroup().Run(connectBtnDelete)
	d.app.confirmDialog().HandleKey(tcell.NewEventKey(tcell.KeyEscape, "", tcell.ModNone))
	if len(d.app.cfg.Connections) != 2 {
		t.Fatalf("answering No deleted anyway: %d connections left, want 2", len(d.app.cfg.Connections))
	}

	d.ButtonGroup().Run(connectBtnDelete)
	answerDelete(t, d.app, false)

	if len(d.app.cfg.Connections) != 1 || d.app.cfg.Connections[0].Host != "keep" {
		t.Fatalf("after Yes the saved connections are %+v, want only \"keep\"", d.app.cfg.Connections)
	}
	// The pane and the form both follow: the deleted row was the selected one.
	if len(d.historyConns) != 1 || d.historyConns[0].Host != "keep" {
		t.Errorf("History still lists %+v", d.historyConns)
	}
	if d.fHost.Value() != "keep" {
		t.Errorf("right pane shows %q after the delete, want the row that took its place", d.fHost.Value())
	}
	waitForSaves(t, d.app)
}

// Deleting the last saved connection empties the form rather than leaving it
// showing a connection that no longer exists.
func TestConnectDeleteOfTheLastRowClearsTheForm(t *testing.T) {
	d := twoPaneConnectDialog(t, config.Connection{Host: "only", User: "u"})
	d.ButtonGroup().Run(connectBtnDelete)
	answerDelete(t, d.app, false)

	if len(d.historyConns) != 0 {
		t.Fatalf("History still holds %d rows", len(d.historyConns))
	}
	if d.fHost.Value() != "" {
		t.Errorf("Host = %q after deleting the last connection, want empty", d.fHost.Value())
	}
	if d.history.Selected() >= 0 {
		t.Errorf("History selection = %d on an empty list, want -1", d.history.Selected())
	}
	if d.ButtonGroup().Enabled(connectBtnDelete) || d.ButtonGroup().Enabled(connectBtnProfile) {
		t.Error("Delete or Profile... is still live with nothing left to act on")
	}
	waitForSaves(t, d.app)
}

// A gated button refuses to act — otherwise a greyed button quietly works
// anyway, which is worse than a dead one. Connect is never gated on the
// fields: libpq's defaults are a connection.
func TestConnectGatedButtonsDoNothing(t *testing.T) {
	d := twoPaneConnectDialog(t)
	if !d.ButtonGroup().Enabled(connectBtnConnect) {
		t.Fatal("Connect is gated on an empty form")
	}
	d.ButtonGroup().Run(connectBtnDelete)
	if d.app.confirmDialog().Visible() {
		t.Error("Delete asked about a connection that isn't there")
	}
	d.ButtonGroup().Run(connectBtnProfile)
	if d.app.profileDialog().Visible() {
		t.Error("Profile... opened with no History row")
	}
}

// The button row is the Tab stop past either end of the ring, crossed with
// Left/Right.
func TestConnectTabReachesTheButtonRow(t *testing.T) {
	d := twoPaneConnectDialog(t, config.Connection{Host: "srv1", User: "u"})
	key := func(k tcell.Key) { d.HandleKey(tcell.NewEventKey(k, "", tcell.ModNone)) }

	// Backtab from History, the ring's first stop.
	if d.focusedWidget() != focusable(d.history) {
		t.Fatal("setup: the dialog did not open on History")
	}
	key(tcell.KeyBacktab)
	if !d.onButtons() || d.ButtonGroup().FocusedID() != connectBtnConnect {
		t.Fatalf("Backtab from History: onButtons=%v button=%s, want the row on Connect", d.onButtons(), d.ButtonGroup().FocusedID())
	}
	if d.FocusedClipboardTarget() != nil {
		t.Error("a field still answers Copy/Paste while the buttons have focus")
	}
	host := d.fHost.Value()
	d.HandleKey(tcell.NewEventKey(tcell.KeyRune, "x", tcell.ModNone))
	if d.fHost.Value() != host {
		t.Error("a letter typed on the button row edited a field")
	}

	seen := map[widgets.ButtonID]bool{d.ButtonGroup().FocusedID(): true}
	for range d.ButtonGroup().Len() {
		key(tcell.KeyLeft)
		seen[d.ButtonGroup().FocusedID()] = true
	}
	if d.ButtonGroup().FocusedID() != connectBtnDelete {
		t.Errorf("Left stopped on button %s, want Delete at the left end", d.ButtonGroup().FocusedID())
	}
	for range d.ButtonGroup().Len() {
		key(tcell.KeyRight)
		seen[d.ButtonGroup().FocusedID()] = true
	}
	if d.ButtonGroup().FocusedID() != connectBtnCancel || len(seen) != d.ButtonGroup().Len() {
		t.Errorf("Right ended on %s having reached %d of %d buttons", d.ButtonGroup().FocusedID(), len(seen), d.ButtonGroup().Len())
	}

	// Tab off the row lands on the ring's first stop, with Connect — what Enter
	// in a field fires — highlighted again.
	key(tcell.KeyTab)
	if d.onButtons() || d.focusedWidget() != focusable(d.history) || d.ButtonGroup().FocusedID() != connectBtnConnect {
		t.Errorf("Tab off the row: onButtons=%v focused=%T button=%s", d.onButtons(), d.focusedWidget(), d.ButtonGroup().FocusedID())
	}

	// F1 does not move the highlight.
	key(tcell.KeyF1)
	if d.ButtonGroup().FocusedID() != connectBtnConnect || d.onButtons() {
		t.Errorf("F1 moved the button focus to %s", d.ButtonGroup().FocusedID())
	}
}

// Moving inside the form puts Enter back on Connect, never on a destructive
// button the row was left on.
func TestConnectInnerFormNavigationRestoresDefaultButton(t *testing.T) {
	d := twoPaneConnectDialog(t, config.Connection{Host: "saved", User: "fixture"})
	d.setFocus(len(d.focusable))
	for range d.ButtonGroup().Len() {
		d.HandleKey(tcell.NewEventKey(tcell.KeyLeft, "", 0))
	}
	if d.ButtonGroup().FocusedID() != connectBtnDelete {
		t.Fatal("fixture did not select Delete on the button row")
	}
	x, y := d.fHost.InputX()+1, d.fHost.Bounds().Y
	d.HandleMouse(tcell.NewEventMouse(x, y, tcell.Button1, 0))
	d.HandleMouse(tcell.NewEventMouse(x, y, tcell.ButtonNone, 0))
	d.HandleKey(tcell.NewEventKey(tcell.KeyTab, "", 0))
	if d.focusedWidget() != focusable(d.fPort) || d.ButtonGroup().FocusedID() != connectBtnConnect {
		t.Fatalf("after Tab from Host: focus %T, button %s", d.focusedWidget(), d.ButtonGroup().FocusedID())
	}
}

// Left/Right step over a gated button, so the highlight never rests on one
// Enter would refuse.
func TestConnectButtonRowSkipsGatedButtons(t *testing.T) {
	d := twoPaneConnectDialog(t) // no history: Delete and Profile... are gated
	if d.ButtonGroup().Enabled(connectBtnDelete) {
		t.Fatal("setup: Delete is live with nothing to delete")
	}
	d.setFocus(0)
	d.moveFocus(-1) // back past the first stop is the row
	if !d.onButtons() {
		t.Fatal("Backtab from the first stop did not reach the button row")
	}
	d.ButtonGroup().SetFocusedID(connectBtnNew)
	d.HandleKey(tcell.NewEventKey(tcell.KeyLeft, "", tcell.ModNone))
	if d.ButtonGroup().FocusedID() != connectBtnNew {
		t.Errorf("Left from New moved to %s, onto a gated button", d.ButtonGroup().FocusedID())
	}
}

// The highlighted History row and the right pane must agree on a reopened
// dialog: the list survives Hide, and a connection made in between renumbers
// every row.
func TestConnectHistoryHighlightFollowsTheForm(t *testing.T) {
	d := twoPaneConnectDialog(t,
		config.Connection{Host: "oldest", User: "u"},
		config.Connection{Host: "middle", User: "u"},
		config.Connection{Host: "newest", User: "u"},
	)
	// Row 2 is "oldest"; pick it, then reopen with the form still on it.
	d.history.SetSelected(2)
	d.applyHistory(2)
	d.Hide()
	d.Show()
	if got := d.history.Selected(); got != 2 {
		t.Errorf("History highlight = row %d, want the row the form shows (2)", got)
	}
	if d.fHost.Value() != "oldest" {
		t.Errorf("right pane = %q, want oldest", d.fHost.Value())
	}
}

// A connection picked from History is identified by the head of its host
// name, so the pre-filled fields read from their first column — SetValue alone
// leaves a value longer than the box showing its tail.
func TestConnectPreFillReadsFromTheStart(t *testing.T) {
	long := "a-very-long-host-name.lab.example.com.internal"
	d := twoPaneConnectDialog(t, config.Connection{Host: long, User: "u", Database: "app"})
	if got := drawnFieldText(d.fHost); got == "" || !strings.HasPrefix(long, got) {
		t.Errorf("Host shows %q, want the start of %q", got, long)
	}
	if d.fHost.Value() != long {
		t.Errorf("Host value = %q, want %q", d.fHost.Value(), long)
	}
}

// Deleting the only saved row while [NEW] is listed is New afresh: Host
// focused, the name a former New gave the row gone, not the row back in New
// with focus left on the now disabled Delete.
func TestConnectDeleteOfTheLastSavedRowBesideNewStartsNew(t *testing.T) {
	d := twoPaneConnectDialog(t, config.Connection{Host: "only", User: "u"})
	d.ButtonGroup().Run(connectBtnNew)
	d.newProfile = "X"
	d.history.SetSelected(1)
	d.applyHistory(1)
	d.ButtonGroup().Run(connectBtnDelete)
	answerDelete(t, d.app, false)
	if d.savedCount() != 0 || !d.isNew || d.newProfile != "" || d.historyItems[0] != "[NEW]" ||
		d.focusedWidget() != focusable(d.fHost) {
		t.Errorf("after deleting the last saved row: %d saved, isNew %v, name %q, rows %q, focus %T",
			d.savedCount(), d.isNew, d.newProfile, d.historyItems, d.focusedWidget())
	}
	waitForSaves(t, d.app)
}

// The name Profile... gave [NEW] belongs to that row: a saved row chosen
// after it connects under its own name, or Connect would rename it (the
// overwrite New is there to prevent).
func TestConnectNewNameStaysOffAChosenSavedRow(t *testing.T) {
	d := twoPaneConnectDialog(t, config.Connection{Host: "srv", User: "u", Profile: "Saved"})
	d.ButtonGroup().Run(connectBtnNew)
	d.newProfile, d.newAllow = "X", config.AllowRead
	d.history.SetSelected(1)
	d.applyHistory(1)
	if opts, _ := d.connectOptions(); opts.Profile != "" || opts.MaxAllow != "" {
		t.Errorf("the chosen saved row connects as %q (%q), want New's name off it", opts.Profile, opts.MaxAllow)
	}
}

// A reopened half-typed New stays on [NEW], even when what was typed is a
// saved connection's key: the highlight on that saved row would make
// Profile... name it.
func TestConnectReopenedNewStaysOnItsRow(t *testing.T) {
	d := twoPaneConnectDialog(t, config.Connection{Host: "srv", User: "u"})
	d.ButtonGroup().Run(connectBtnNew)
	d.fHost.SetValue("srv")
	d.fUser.SetValue("u")
	d.Hide()
	d.Show()
	if !d.isNew || !d.newRow(0) || d.history.Selected() != 0 {
		t.Errorf("reopened New: isNew %v, [NEW] %v, selected %d", d.isNew, d.newRow(0), d.history.Selected())
	}
}

// Without New, a reopen keeps the highlight on the row the form came from
// even once it was edited: only dropping a [NEW] row shifts it.
func TestConnectReopenWithoutNewKeepsTheEditedRow(t *testing.T) {
	d := twoPaneConnectDialog(t,
		config.Connection{Host: "a", User: "u"},
		config.Connection{Host: "b", User: "u"},
		config.Connection{Host: "c", User: "u"},
	)
	d.history.SetSelected(2)
	d.applyHistory(2)
	d.fDatabase.SetValue("edited")
	d.Hide()
	d.Show()
	if d.history.Selected() != 2 {
		t.Errorf("reopened on row %d, want 2", d.history.Selected())
	}
}

// The clash check: a saved connection without a profile is no clash, nor is
// a saved profile's own key under its own name (any case); another's name is.
func TestConnectNewProfileClashCases(t *testing.T) {
	d := twoPaneConnectDialog(t,
		config.Connection{Host: "plain", User: "u"},
		config.Connection{Host: "named", User: "u", Profile: "P"},
	)
	key := func(host string) string { return config.Connection{Host: host, User: "u"}.GeneratedName() }
	if err := d.newProfileClash("X", key("plain")); err != nil {
		t.Errorf("an unprofiled saved key: %v", err)
	}
	if err := d.newProfileClash("p", key("named")); err != nil {
		t.Errorf("a saved profile's own key under its own name: %v", err)
	}
	if d.newProfileClash("p", key("other")) == nil || d.newProfileClash("X", key("named")) == nil {
		t.Error("another's name, or a named key under a new name, was taken")
	}
}

// A service is a server: Profile... names a service-only New, and Connect
// carries the name.
func TestConnectNewServiceOnlyTakesItsName(t *testing.T) {
	d := twoPaneConnectDialog(t, config.Connection{Host: "srv", User: "u"})
	d.ButtonGroup().Run(connectBtnNew)
	d.setService("pg18")
	d.newProfile = "Svc"
	if !d.ButtonGroup().Enabled(connectBtnProfile) {
		t.Error("Profile... disabled on a service-only New")
	}
	if opts, _ := d.connectOptions(); opts.Profile != "Svc" {
		t.Errorf("a service-only New connects as %q, want Svc", opts.Profile)
	}
}

// Enter on a typed [NEW] row connects it, as on a saved row.
func TestConnectActivatingATypedNewRowConnects(t *testing.T) {
	d := twoPaneConnectDialog(t, config.Connection{Host: "srv", User: "u"})
	d.ButtonGroup().Run(connectBtnNew)
	d.fHost.SetValue("pgms-no-such-host.invalid")
	d.history.OnActivate(0)
	if !d.connecting {
		t.Error("Enter on a typed [NEW] row did not connect")
	}
	d.stopConnecting()
}

// Profile... on [NEW] a second time opens on the name and ceiling given the
// first time, so OK does not clear them.
func TestConnectProfileOnNewReopensOnItsName(t *testing.T) {
	d := twoPaneConnectDialog(t, config.Connection{Host: "srv", User: "u"})
	d.ButtonGroup().Run(connectBtnNew)
	d.fHost.SetValue("typed")
	d.ButtonGroup().Run(connectBtnProfile)
	pd := d.app.profileDialog()
	pd.fName.SetValue("X")
	pd.accept()
	d.ButtonGroup().Run(connectBtnProfile)
	if pd.fName.Value() != "X" {
		t.Errorf("Profile... reopened on %q, want X", pd.fName.Value())
	}
	pd.Hide()
}

// A New whose form turns out to be a connection already saved under the
// name New was given keeps that profile's ceiling: New's must not raise it.
func TestConnectNewOntoItsOwnSavedProfileKeepsTheCeiling(t *testing.T) {
	saved := config.Connection{Host: "srv", User: "u"}
	d := twoPaneConnectDialog(t, saved)
	d.ButtonGroup().Run(connectBtnNew)
	d.newProfile, d.newAllow = "prod", config.AllowAdmin
	if err := d.app.cfg.SetProfile(saved.GeneratedName(), "prod", config.AllowRead); err != nil {
		t.Fatal(err)
	}
	d.fHost.SetValue("srv")
	d.fUser.SetValue("u")
	opts, _ := d.connectOptions()
	opts, err := d.checkNewProfile(opts)
	if err != nil || opts.Profile != "" || opts.MaxAllow != "" {
		t.Fatalf("checkNewProfile = %q/%q, %v; want the name left to the saved entry", opts.Profile, opts.MaxAllow, err)
	}
	d.app.cfg.AddOrUpdate(opts)
	if p, _ := d.app.cfg.ProfileByName("prod"); p.MaxAllow != config.AllowRead {
		t.Errorf("prod's ceiling became %q, want read", p.MaxAllow)
	}
}

// Profile... on [NEW] judges the name as Connect will: the form's own saved
// profile name is taken, another's name refused.
func TestConnectProfileOnNewAcceptsTheFormsOwnSavedName(t *testing.T) {
	d := twoPaneConnectDialog(t,
		config.Connection{Host: "srv", User: "u", Profile: "prod", MaxAllow: config.AllowRead},
		config.Connection{Host: "other", User: "u", Profile: "dev", MaxAllow: config.AllowRead},
	)
	d.ButtonGroup().Run(connectBtnNew)
	d.fHost.SetValue("srv")
	d.fUser.SetValue("u")
	d.ButtonGroup().Run(connectBtnProfile)
	pd := d.app.profileDialog()
	pd.fName.SetValue("prod")
	pd.accept()
	if pd.Visible() || d.newProfile != "prod" {
		pd.Hide()
		t.Fatalf("the form's own saved name was refused (name %q)", d.newProfile)
	}
	d.ButtonGroup().Run(connectBtnProfile)
	pd.fName.SetValue("dev")
	pd.accept()
	if !pd.Visible() || d.newProfile != "prod" {
		t.Errorf("another's name was taken: %q", d.newProfile)
	}
	pd.Hide()
}

// The [NEW] row's label after a failed attempt fits where a saved row's
// does: its lead, not the user, gives way.
func TestConnectNewRowLabelFitsLikeASavedRow(t *testing.T) {
	d := twoPaneConnectDialog(t, config.Connection{Host: "srv", User: "u"})
	d.ButtonGroup().Run(connectBtnNew)
	tried := config.Connection{Host: "h", Port: 65535, User: "u12345678901234"}
	if w := core.DisplayWidth(matchLabel(tried)); w > historyLabelWidth {
		t.Fatalf("premise: the saved label is %d columns, past %d", w, historyLabelWidth)
	}
	d.newAttemptFailed(tried)
	if l := d.historyItems[0]; core.DisplayWidth(l) > historyLabelWidth || !strings.HasSuffix(l, "u12345678901234") {
		t.Errorf("[NEW] label %q is %d columns, past %d or the user cut", l, core.DisplayWidth(l), historyLabelWidth)
	}
}

// A clicked button leaves the keyboard in its field: Enter there is Connect
// again, not the button the mouse last pressed.
func TestConnectEnterAfterAButtonClickIsConnect(t *testing.T) {
	d := twoPaneConnectDialog(t, config.Connection{Host: "srv", User: "u"})
	d.history.SetSelected(0)
	d.applyHistory(0)
	d.setFocus(dialogs.IndexOfFocusable(d.focusable, d.fHost))
	clickButtonLabel(t, d, "Profile")
	pd := d.app.profileDialog()
	if !pd.Visible() {
		t.Fatal("the click did not open Profile...")
	}
	pd.Hide()
	d.HandleKey(tcell.NewEventKey(tcell.KeyEnter, "", 0))
	if pd.Visible() || !d.connecting {
		pd.Hide()
		t.Errorf("Enter in Host after clicking Profile...: Profile reopened %v, connecting %v, button %s",
			pd.Visible(), d.connecting, d.ButtonGroup().FocusedID())
	}
	d.stopConnecting()
}

// clickButtonLabel clicks the button whose label holds label, as drawn.
func clickButtonLabel(t *testing.T, d *ConnectDialog, label string) {
	t.Helper()
	d.Draw(d.app.screen)
	r := d.ButtonGroup().Bounds()
	row := screenRow(d.app.screen, r.Y, r.X, r.X+r.W)
	i := strings.Index(row, label)
	if i < 0 {
		t.Fatalf("no %s on the button row %q", label, row)
	}
	x := r.X + core.DisplayWidth(row[:i]) + 1
	d.HandleMouse(tcell.NewEventMouse(x, r.Y, tcell.Button1, 0))
	d.HandleMouse(tcell.NewEventMouse(x, r.Y, tcell.ButtonNone, 0))
}

// A click on Connect from a field leaves Cancel the focused button for the
// attempt, as Enter does.
func TestConnectClickedConnectFocusesCancel(t *testing.T) {
	d := twoPaneConnectDialog(t, config.Connection{Host: "srv", User: "u"})
	d.fHost.SetValue("127.0.0.1")
	d.fPort.SetValue("1")
	d.setFocus(dialogs.IndexOfFocusable(d.focusable, d.fHost))
	clickButtonLabel(t, d, "Connect")
	if !d.connecting || d.ButtonGroup().FocusedID() != connectBtnCancel {
		t.Errorf("after clicking Connect: connecting %v, focused %s; want Cancel", d.connecting, d.ButtonGroup().FocusedID())
	}
	d.stopConnecting()
}

// Profile... on [NEW] names what Connect would dial: a Connection String
// typed and not yet applied, enabling it on its own and judged in place of
// the fields under it; one that does not parse names nothing.
func TestConnectProfileOnNewAppliesTheTypedConnectionString(t *testing.T) {
	d := twoPaneConnectDialog(t, config.Connection{Host: "a", User: "u", Profile: "A", MaxAllow: config.AllowRead})
	d.ButtonGroup().Run(connectBtnNew)
	d.fConnStr.SetText("host=db1 user=u")
	if !d.ButtonGroup().Enabled(connectBtnProfile) {
		t.Fatal("Profile... disabled with the server typed only in the Connection String")
	}
	d.fHost.SetValue("a")
	d.fUser.SetValue("u")
	d.refreshConnStr()
	d.fConnStr.SetText("host=b user=u")
	d.ButtonGroup().Run(connectBtnProfile)
	pd := d.app.profileDialog()
	pd.fName.SetValue("B")
	pd.accept()
	if pd.Visible() || d.newProfile != "B" || d.fHost.Value() != "b" {
		pd.Hide()
		t.Fatalf("Profile... over host=b: name %q, host %q, refused %q", d.newProfile, d.fHost.Value(), pd.status.Text())
	}
	d.fConnStr.SetText("not a = connection = string")
	d.ButtonGroup().Run(connectBtnProfile)
	if pd.Visible() || !d.app.alertDialog().Visible() {
		t.Errorf("an unparsable string: Profile open %v, alert %v; want the alert alone", pd.Visible(), d.app.alertDialog().Visible())
	}
	pd.Hide()
	d.app.alertDialog().Hide()
	// A string naming no server: nothing to name, and Host is where one goes.
	d.fConnStr.SetText("dbname=postgres user=me")
	d.focusWidget(d.fConnStr)
	d.ButtonGroup().Run(connectBtnProfile)
	if pd.Visible() || d.focusedWidget() != focusable(d.fHost) {
		pd.Hide()
		t.Errorf("a string naming no server: Profile open %v, focus %T; want Host focused", pd.Visible(), d.focusedWidget())
	}
}
