package tui

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/controls/editor"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/dialogs"
	"github.com/radix29/tuikit/widgets"
)

// The Connect dialog is gossms's connect_dialog*.go at 765e0891e2a3 adapted to
// libpq's fields: Host, Port, Database, User, Password, SSL Mode, Root
// Certificate and Service in place of the server address, the auth-method
// table and the encryption settings. Its Connection String tab is editable:
// text typed there is parsed back into the fields (pgmo.ParseConnectionString)
// when it is left, where gossms's is a read-only preview.

// Dialog geometry. Every label is padded to connectLabelWidth at construction
// (InputField and DropDown fix their label at New time); the widest, "Root
// Certificate", fits with a column to spare.
//
// connectTwoPaneWidth is also the threshold: a terminal at least that wide
// gets the History pane, a narrower one the right pane alone at
// connectOnePaneWidth (it drops the pane, it does not clip).
const (
	connectLabelWidth = 18
	connectValueWidth = 35
	// A field row is label + gap + "[" + value + "]".
	connectRightWidth  = connectLabelWidth + 1 + connectValueWidth + 2
	connectHistoryPane = 30
	// +2 for the dialog border, +1 for the left margin, +1 for the right.
	connectOnePaneWidth = connectRightWidth + 4
	// border + history pane + rule + gap + right pane + border.
	connectTwoPaneWidth = connectHistoryPane + connectRightWidth + 5
	connectDialogHeight = 24
	connectDialogTitle  = "Connect to Server"
)

// connectTab is which of the right pane's two tabs is showing.
type connectTab int

const (
	connectTabProperties connectTab = iota
	connectTabString
)

var connectTabLabels = [...]string{"Connection Properties", "Connection String"}

// Button row, left to right as drawn; btnFocus holds an index. Delete and
// Profile... act on the History row selected, so they sit at the left end,
// away from Connect: Delete destroys a saved connection and its password.
const (
	connectBtnDelete = iota
	connectBtnProfile
	connectBtnNew
	connectBtnConnect
	connectBtnCancel
	connectButtonCount
)

var (
	connectLeftButtons  = []string{"Delete", "Profile..."}
	connectRightButtons = []string{"New", "Connect", "Cancel"}
)

// sslModeDefaultLabel is SSL Mode's first row: no sslmode, so libpq's chain
// (the service, PGSSLMODE, then prefer) decides.
const sslModeDefaultLabel = "(default)"

// serviceNoneLabel is Service's first row: no service.
const serviceNoneLabel = "(none)"

// ConnectDialog is the "Connect to Server" modal dialog: a History list on
// the left, and on the right a tabbed pane (the fields, or the connection
// string) over a Custom Properties section both tabs share.
type ConnectDialog struct {
	dialogs.ModalDialog
	app *App

	fHost      *widgets.InputField
	fPort      *widgets.InputField
	fDatabase  *widgets.InputField
	fUser      *widgets.InputField
	fPassword  *widgets.InputField
	cbRemember *widgets.CheckBox
	ddSSLMode  *widgets.DropDown
	fRootCert  *widgets.InputField
	ddService  *widgets.DropDown

	// sslModes and services are the values behind ddSSLMode's and
	// ddService's rows ("" for the first, the default / none), plus a saved
	// value the dialog does not offer as a last row (setChoice): an sslmode
	// from a hand-edited config.json, a service the service file no longer
	// has. Shown as it is rather than as the default, so Connect dials what
	// was saved and the dial names the problem.
	sslModes []string
	services []string

	// fExtraProps is Custom Properties: runtime parameters as key=value
	// entries (db.ParseExtraProperties).
	fExtraProps *editor.Editor

	// fConnStr is the Connection String tab: the fields as one keyword/value
	// string (db.BuildConnectionString, password masked), editable. connStrBuilt
	// is the text the fields last built; text that differs was typed, and is
	// parsed back into the fields when the editor is left (applyConnStr).
	// connStrErr is why the last parse failed, shown under the editor until
	// the text parses or is rebuilt.
	fConnStr     *editor.Editor
	connStrBuilt string
	connStrErr   string

	// passwordHint says where a connection without a typed password gets
	// one (db.PasswordSource), under the fields; refreshed with the string.
	passwordHint string

	// history is the saved-connection picker; historyConns the connections
	// behind its rows, most recent first (config.Config.MatchByHost("")).
	history      *controls.ListBox
	historyConns []config.Connection

	// Layout, computed by layoutFields and read back by Draw. paneRuleX is
	// the vertical rule's column, or -1 in one-pane mode.
	twoPane          bool
	rightX           int
	paneRuleX        int
	historyHeaderY   int
	tabRect          core.Rect
	hintY            int
	extraPropsLabelY int
	connStrLabelY    int

	tab connectTab
	// focusIdx == len(focusable) is the button row (dialogs.RingStep).
	focusIdx  int
	focusable []focusable
	btnFocus  int

	// connecting is set from Connect until the attempt resolves: every
	// control but Cancel is inert and a spinner runs. Closing connectAttempt
	// stops the spinner's clock and marks the attempt abandoned (a callback
	// whose channel is no longer d.connectAttempt is stale); connectCancel
	// aborts the dial.
	connecting     bool
	connectStarted time.Time
	connectAttempt chan struct{}
	connectCancel  context.CancelFunc

	// target is the query window this showing connects (ShowForQueryPanel,
	// cleared by Hide): Connect dials that window's own connection instead
	// of adding a server; targetThen runs once it is up.
	target     *QueryPanel
	targetThen func()

	// drag is the text-selection gesture a field click starts.
	drag dialogs.FieldGesture
}

// NewConnectDialog creates the connection dialog.
func NewConnectDialog(app *App) *ConnectDialog {
	d := &ConnectDialog{app: app}
	d.InitModal(connectDialogTitle, connectOnePaneWidth, connectDialogHeight)

	label := func(s string) string { return core.PadRight(s, connectLabelWidth) }
	d.fHost = widgets.NewInputField(label("Host"), connectValueWidth, false)
	d.fPort = widgets.NewInputField(label("Port"), connectValueWidth, false)
	d.fDatabase = widgets.NewInputField(label("Database"), connectValueWidth, false)
	d.fUser = widgets.NewInputField(label("User Name"), connectValueWidth, false)
	d.fPassword = widgets.NewInputField(label("Password"), connectValueWidth, true)
	d.cbRemember = widgets.NewCheckBox("Remember Password")
	d.ddSSLMode = widgets.NewDropDown(label("SSL Mode"), nil, connectValueWidth)
	d.setSSLMode("")
	d.fRootCert = widgets.NewInputField(label("Root Certificate"), connectValueWidth, false)
	d.ddService = widgets.NewDropDown(label("Service"), nil, connectValueWidth)
	d.setService("")

	d.fExtraProps = editor.NewEditor(nil)
	d.fExtraProps.SetGutterVisible(false)
	d.fExtraProps.SetWrapMode(true)

	d.fConnStr = editor.NewEditor(nil)
	d.fConnStr.SetGutterVisible(false)
	d.fConnStr.SetWrapMode(true)
	d.fConnStr.OnRightClick = d.showConnStrMenu

	d.history = controls.NewListBox()
	d.history.OnSelect = func(i int) { d.applyHistory(i) }
	d.history.OnActivate = func(i int) {
		d.applyHistory(i)
		d.btnFocus = connectBtnConnect
		d.doButton()
	}

	d.applySize()
	d.rebuildFocusable()
	return d
}

// applySize picks two-pane or one-pane width from the terminal size and
// recentres. Called from the constructor, Show and Relayout, so a resize
// across an open dialog switches modes.
func (d *ConnectDialog) applySize() {
	w := connectOnePaneWidth
	if d.app != nil && d.app.screen != nil {
		if sw, _ := d.app.screen.Size(); sw >= connectTwoPaneWidth {
			w = connectTwoPaneWidth
		}
	}
	d.SetSize(w, connectDialogHeight)
}

// Relayout re-fits the dialog to a resized terminal, re-deciding the pane
// mode first: ModalDialog.Relayout only recentres at the size last asked.
func (d *ConnectDialog) Relayout() { d.applySize() }

// rebuildFocusable rebuilds the focus ring for the pane mode and tab; a
// hidden tab's controls must not be reachable by Tab (Custom Properties is
// in both rings). Focus stays on the same widget if it survives, else the
// first entry, and on the button row if it was there.
func (d *ConnectDialog) rebuildFocusable() {
	onButtons := d.focusable != nil && d.onButtons()
	prev := d.focusedWidget()
	var list []focusable
	if d.twoPane {
		list = append(list, d.history)
	}
	if d.tab == connectTabString {
		list = append(list, d.fConnStr, d.fExtraProps)
	} else {
		list = append(list,
			d.fHost, d.fPort, d.fDatabase, d.fUser, d.fPassword, d.cbRemember,
			d.ddSSLMode, d.fRootCert, d.ddService, d.fExtraProps)
	}
	d.focusable = list
	if onButtons {
		d.setFocus(len(list))
		return
	}
	d.setFocus(max(dialogs.IndexOfFocusable(list, prev), 0))
}

// onButtons reports whether the button row has focus.
func (d *ConnectDialog) onButtons() bool { return d.focusIdx == len(d.focusable) }

// focusedWidget is the ring entry that has focus, or nil on the button row
// and before the first rebuild.
func (d *ConnectDialog) focusedWidget() focusable {
	if d.focusIdx < 0 || d.focusIdx >= len(d.focusable) {
		return nil
	}
	return d.focusable[d.focusIdx]
}

// setTab switches the right pane and rebuilds the focus ring for it. Leaving
// the Connection String tab applies text typed there; a string that does not
// parse keeps the tab, with the reason under it.
func (d *ConnectDialog) setTab(t connectTab) {
	if d.tab == t {
		return
	}
	if d.tab == connectTabString && !d.applyConnStr() {
		return
	}
	d.tab = t
	d.refreshConnStr()
	d.rebuildFocusable()
}

// moveFocus steps the ring by dir, past any disabled entry. Leaving the
// button row resets it to Connect, the button Enter presses from a field.
func (d *ConnectDialog) moveFocus(dir int) {
	d.setFocus(dialogs.RingStep(d.focusable, d.focusIdx, dir))
	if !d.onButtons() {
		d.btnFocus = connectBtnConnect
	}
}

// setFocus focuses focusable[i], or the button row at len(focusable). The
// string is refreshed on every focus change — once a field is left, not per
// keystroke — and leaving the Connection String editor first applies what
// was typed there.
func (d *ConnectDialog) setFocus(i int) {
	leaving := d.focusedWidget() == focusable(d.fConnStr)
	d.focusIdx = dialogs.SetFocusIn(d.focusable, i, i)
	if leaving && d.focusedWidget() != focusable(d.fConnStr) {
		d.applyConnStr()
	}
	d.refreshConnStr()
}

// setChoice selects v in dd, whose row values are values: "" is row 0, a
// value values lacks is appended as a last row (shown as it is) and
// selected. It returns the values behind dd's rows.
func setChoice(dd *widgets.DropDown, first string, values []string, v string) []string {
	rows := append([]string{""}, values...)
	i := slices.Index(rows, v)
	if i < 0 {
		i = len(rows)
		rows = append(rows, v)
	}
	items := make([]string, len(rows))
	items[0] = first
	copy(items[1:], rows[1:])
	dd.SetItems(items)
	dd.SetSelected(i)
	return rows
}

// setSSLMode selects mode in SSL Mode ("" is the default row).
func (d *ConnectDialog) setSSLMode(mode pgmo.SSLMode) {
	modes := []string{
		string(pgmo.SSLModeDisable), string(pgmo.SSLModeAllow), string(pgmo.SSLModePrefer),
		string(pgmo.SSLModeRequire), string(pgmo.SSLModeVerifyCA), string(pgmo.SSLModeVerifyFull),
	}
	d.sslModes = setChoice(d.ddSSLMode, sslModeDefaultLabel, modes, string(mode))
}

// setService selects name in Service ("" is none), listing the service
// file's entries (config.ServiceNames, read on each call so an edit to the
// file shows at the next Show). A file that cannot be read lists nothing
// and says so on the status bar.
func (d *ConnectDialog) setService(name string) {
	names, err := config.ServiceNames()
	if err != nil && d.app != nil {
		d.app.setStatus(fmt.Sprintf("Service file %s: %v", config.ServiceFile(), err))
	}
	d.services = setChoice(d.ddService, serviceNoneLabel, names, name)
}

// sslMode and service are the selected rows' values.
func (d *ConnectDialog) sslMode() pgmo.SSLMode {
	return pgmo.SSLMode(d.sslModes[d.ddSSLMode.Selected()])
}
func (d *ConnectDialog) service() string { return d.services[d.ddService.Selected()] }

// PreFill fills the form from a saved connection (the History pane's path).
// Remember Password is ticked for an entry carrying a password (or an
// unreadable one), so it stays remembered until deliberately unticked.
func (d *ConnectDialog) PreFill(c *config.Connection) {
	d.fHost.SetValue(c.Host)
	d.fPort.SetValue("")
	if c.Port != 0 {
		d.fPort.SetValue(strconv.Itoa(c.Port))
	}
	d.fDatabase.SetValue(c.Database)
	d.fUser.SetValue(c.User)
	d.fPassword.SetValue(c.Password)
	d.cbRemember.SetChecked(c.RememberPassword || c.Password != "" || c.PasswordUnreadable())
	d.setSSLMode(c.SSLMode)
	d.fRootCert.SetValue(c.SSLRootCert)
	d.setService(c.Service)
	d.fExtraProps.SetText(c.ExtraProperties)
	// Picked, not typed: the head of a long value is what identifies it, and
	// SetValue alone leaves the view on the tail.
	for _, f := range d.inputFields() {
		f.ShowFromStart()
	}
	// The pick replaces whatever was typed into the string too.
	d.connStrErr = ""
	d.connStrBuilt = d.fConnStr.Text()
	d.refreshConnStr()
}

// inputFields is the properties tab's text fields, in drawing order.
func (d *ConnectDialog) inputFields() []*widgets.InputField {
	return []*widgets.InputField{d.fHost, d.fPort, d.fDatabase, d.fUser, d.fPassword, d.fRootCert}
}

// buttonsDisabled is the gating the button row paints and doButton
// enforces. Cancel is never gated — it is the only way out of an attempt.
// Connect needs no field: libpq's defaults (the local socket, the
// operating-system user) are a connection, as a bare psql is.
func (d *ConnectDialog) buttonsDisabled() []bool {
	gated := make([]bool, connectButtonCount)
	gated[connectBtnDelete] = d.connecting || d.history.Selected() < 0
	gated[connectBtnProfile] = gated[connectBtnDelete]
	gated[connectBtnNew] = d.connecting
	gated[connectBtnConnect] = d.connecting
	return gated
}

// resetForm clears the right pane to its built state. History is left
// alone.
func (d *ConnectDialog) resetForm() {
	for _, f := range d.inputFields() {
		f.SetValue("")
	}
	d.fExtraProps.SetText("")
	d.cbRemember.SetChecked(false)
	d.setSSLMode("")
	d.setService("")
	d.connStrErr = ""
	d.fConnStr.SetText("")
	d.connStrBuilt = "" // not typed: refreshConnStr rebuilds it
	d.tab = connectTabProperties
	d.rebuildFocusable()
	d.btnFocus = connectBtnConnect
	if i := dialogs.IndexOfFocusable(d.focusable, d.fHost); i >= 0 {
		d.setFocus(i)
	}
	d.refreshConnStr()
}

// formEmpty reports whether nothing identifying a server is filled in: Show
// pre-fills the latest connection only into such a form, so half-typed
// fields survive a Hide.
func (d *ConnectDialog) formEmpty() bool {
	return strings.TrimSpace(d.fHost.Value()) == "" && d.service() == "" &&
		strings.TrimSpace(d.fDatabase.Value()) == "" && strings.TrimSpace(d.fUser.Value()) == ""
}

// Show opens the dialog: re-decides the pane mode, refills History (a
// connection made since is a new row) and the service list.
func (d *ConnectDialog) Show() {
	d.applySize()
	d.ModalDialog.Show()
	d.drag.Clear()
	d.btnFocus = connectBtnConnect
	d.twoPane = d.Rect().W >= connectTwoPaneWidth
	d.setService(d.service())
	d.reloadHistory()
	// Open on the most recent connection (as SSMS does), but only into an
	// empty form.
	if len(d.historyConns) > 0 && d.formEmpty() {
		d.history.SetSelected(0)
		d.applyHistory(0)
	} else {
		d.syncHistorySelection()
	}
	d.rebuildFocusable()
	// On History when it has a row to pick; an empty one would only swallow
	// the Enter meant for Connect.
	if len(d.historyConns) > 0 {
		d.setFocus(0)
	} else {
		d.setFocus(dialogs.IndexOfFocusable(d.focusable, d.fHost))
	}
}

// ShowForQueryPanel opens the dialog to connect qp (an Execute in a window
// with no connection), then runs then (nil for nothing) on success. A window
// that had a connection pre-fills it, in its database.
func (d *ConnectDialog) ShowForQueryPanel(qp *QueryPanel, then func()) {
	if qp.conn != nil {
		opts := qp.conn.Opts
		if qp.database != "" {
			opts.Database = qp.database
		}
		d.PreFill(&opts)
	}
	d.Show()
	// Onto the form, not History: Enter there re-fills from the highlighted
	// row, which carries no database.
	if qp.conn != nil {
		d.setFocus(dialogs.IndexOfFocusable(d.focusable, d.fHost))
	}
	d.target, d.targetThen = qp, then
}

// refreshConnStr rebuilds the Connection String tab from the fields — the
// real password never written (db.BuildConnectionString masks it) — and
// the password hint. A setting Connect would refuse shows as that error.
// Text typed into the editor and not yet applied is left alone, as is
// unchanged text: SetText resets the cursor and selection, which would wipe
// a mouse selection on every click.
func (d *ConnectDialog) refreshConnStr() {
	opts, portErr := d.currentOptions()
	d.passwordHint = ""
	if src := db.PasswordSource(opts); src != "" && portErr == nil {
		d.passwordHint = "No password typed: " + src + " supplies one"
	}
	if d.connStrEdited() {
		return
	}
	s, err := db.BuildConnectionString(opts)
	switch {
	case portErr != nil:
		s = "Cannot build a connection string: " + portErr.Error()
	case err != nil:
		s = "Cannot build a connection string: " + err.Error()
	}
	d.connStrBuilt = s
	if d.fConnStr.Text() != s {
		d.fConnStr.SetText(s)
	}
}

// connStrEdited reports whether the Connection String editor holds text the
// fields did not build: typed, and not yet applied.
func (d *ConnectDialog) connStrEdited() bool {
	return d.fConnStr.Text() != d.connStrBuilt
}

// applyConnStr parses text typed into the Connection String tab into the
// fields (applyConnString), reporting whether the editor may be left: true
// for text that parsed, or that was not edited. A failure keeps the text
// and shows why under it.
func (d *ConnectDialog) applyConnStr() bool {
	if !d.connStrEdited() {
		return true
	}
	if err := d.applyConnString(d.fConnStr.Text()); err != nil {
		d.connStrErr = err.Error()
		return false
	}
	d.connStrErr = ""
	// Applied: no longer typed text, so refreshConnStr rewrites it in the
	// fields' own form.
	d.connStrBuilt = d.fConnStr.Text()
	d.refreshConnStr()
	return true
}

// applyConnString fills the form from a libpq connection string,
// keyword/value or URI. A parameter the string leaves out clears its field,
// since the string is the whole connection; the password as
// pgmo.MaskedPassword keeps the password the form holds. Runtime parameters
// replace Custom Properties. A parameter the dialog has no field for
// (application_name, which pgMS sets, sslcert, target_session_attrs, …) is
// refused rather than dropped, so the form never dials something other than
// the text says.
func (d *ConnectDialog) applyConnString(s string) error {
	o, err := pgmo.ParseConnectionString(strings.TrimSpace(s))
	if err != nil {
		return err
	}
	var unsupported []string
	if o.ApplicationName != "" {
		unsupported = append(unsupported, "application_name")
	}
	if o.ConnectTimeout != 0 {
		unsupported = append(unsupported, "connect_timeout")
	}
	if o.TargetSessionAttrs != "" {
		unsupported = append(unsupported, "target_session_attrs")
	}
	if o.SSLCert != "" {
		unsupported = append(unsupported, "sslcert", "sslkey")
	}
	// What no field holds stays in ConnString as keyword/value text; hosts on
	// different ports leave host and port both there.
	for kw := range strings.FieldsSeq(o.ConnString) {
		switch k, _, _ := strings.Cut(kw, "="); k {
		case "host":
		case "port":
			unsupported = append(unsupported, "a different port per host")
		default:
			unsupported = append(unsupported, k)
		}
	}
	if len(unsupported) > 0 {
		return fmt.Errorf("the dialog has no field for %s", strings.Join(unsupported, ", "))
	}
	d.fHost.SetValue(o.Host)
	d.fPort.SetValue("")
	if o.Port != 0 {
		d.fPort.SetValue(strconv.Itoa(o.Port))
	}
	d.fDatabase.SetValue(o.Database)
	d.fUser.SetValue(o.User)
	if o.Password != pgmo.MaskedPassword {
		d.fPassword.SetValue(o.Password)
	}
	d.setSSLMode(o.SSLMode)
	d.fRootCert.SetValue(o.SSLRootCert)
	d.setService(o.Service)
	var props []string
	for _, k := range slices.Sorted(maps.Keys(o.Params)) {
		props = append(props, k+"="+o.Params[k])
	}
	d.fExtraProps.SetText(strings.Join(props, "\n"))
	for _, f := range d.inputFields() {
		f.ShowFromStart()
	}
	return nil
}

// showConnStrMenu is the Connection String editor's right-click menu: the
// text-field items plus Copy Connection String (the masked text).
func (d *ConnectDialog) showConnStrMenu(x, y int) {
	a := d.app
	ed := d.fConnStr
	a.contextMenu.Show(x, y, []controls.MenuItem{
		{Label: "Cut", Shortcut: "Ctrl+X", Action: a.cutSelection, Enabled: ed.HasSelection},
		{Label: "Copy", Shortcut: "Ctrl+C", Action: a.copySelection, Enabled: ed.HasSelection},
		{Label: "Paste", Shortcut: "Ctrl+V", Action: a.pasteFromClipboard},
		{Label: "Copy Connection String", Action: func() { a.copyWithStatus(ed.Text()) },
			Enabled: func() bool { return ed.Text() != "" }},
		{Divider: true},
		{Label: "Select All", Shortcut: "Ctrl+A", Action: a.selectAllInTarget,
			Enabled: func() bool { return ed.Text() != "" }},
	})
}

// port reads the Port field: 0 when empty (the service, PGPORT or 5432
// decide), an error for anything but a number from 1 to 65535 — not a
// silent 5432, which would look like the typo worked.
func (d *ConnectDialog) port() (int, error) {
	s := strings.TrimSpace(d.fPort.Value())
	if s == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("the port %q must be a number from 1 to 65535", s)
	}
	return n, nil
}

// currentOptions assembles a config.Connection from the fields, and the
// Port field's error if it holds no port (the connection then has none).
// Name is left zero; config.Config.AddOrUpdate fills it once a connection
// succeeds.
func (d *ConnectDialog) currentOptions() (config.Connection, error) {
	port, err := d.port()
	return config.Connection{
		Host:             strings.TrimSpace(d.fHost.Value()),
		Port:             port,
		Database:         d.fDatabase.Value(),
		User:             d.fUser.Value(),
		Password:         d.fPassword.Value(),
		RememberPassword: d.cbRemember.Checked(),
		Service:          d.service(),
		SSLMode:          d.sslMode(),
		SSLRootCert:      strings.TrimSpace(d.fRootCert.Value()),
		ExtraProperties:  strings.TrimSpace(d.fExtraProps.Text()),
	}, err
}

// connectSpinner is the busy indicator (Braille: one cell wide, so the label
// after it never moves).
var connectSpinner = widgets.SpinnerBraille

// startConnect enters the connecting state and dials. The dialog closes on
// success; on failure it returns to normal with the fields as typed.
func (d *ConnectDialog) startConnect(opts config.Connection) {
	d.stopConnecting()
	attempt := make(chan struct{})
	// Background: this dial makes the first ServerConn, so there is no
	// connection context to derive from. Cancel aborts through cancel.
	ctx, cancel := context.WithCancel(context.Background())
	d.connecting = true
	d.connectStarted = time.Now()
	d.connectAttempt = attempt
	d.connectCancel = cancel
	// Cancel is the only live control from here.
	d.btnFocus = connectBtnCancel

	d.app.animateUntil("animating the connect dialog spinner", connectSpinner.Period, attempt)

	done := func(err error) bool {
		if d.connectAttempt != attempt {
			// Cancelled or superseded: this attempt no longer owns the dialog.
			return false
		}
		d.stopConnecting()
		if err == nil {
			d.Hide()
			return true
		}
		// Back onto Connect, so the Enter dismissing the error alert does not
		// press Cancel.
		d.btnFocus = connectBtnConnect
		return true
	}
	if qp := d.target; qp != nil {
		then := d.targetThen
		d.app.dialQueryPanel(ctx, qp, opts, d.app.profileOf(opts), done, func() {
			d.app.rememberConnection(opts)
			if then != nil {
				then()
			}
		})
		return
	}
	d.app.connectServer(ctx, opts, done)
}

// stopConnecting leaves the connecting state, stopping the spinner and
// aborting any attempt in flight. Idempotent.
func (d *ConnectDialog) stopConnecting() {
	if d.connectAttempt != nil {
		close(d.connectAttempt)
		d.connectAttempt = nil
	}
	if d.connectCancel != nil {
		d.connectCancel()
		d.connectCancel = nil
	}
	d.connecting = false
}

// Hide leaves the connecting state so a dismissed dialog does not reopen
// with a spinner running.
func (d *ConnectDialog) Hide() {
	d.stopConnecting()
	d.target, d.targetThen = nil, nil
	d.ModalDialog.Hide()
}

// FocusClipboardTargetAt implements core.ClipboardFocuser: a right-click on
// a field of the tab showing focuses it for the app's Cut/Copy/Paste menu.
// The Connection String editor has its own menu (showConnStrMenu); nothing
// is taken mid-connect.
func (d *ConnectDialog) FocusClipboardTargetAt(x, y int) bool {
	if d.connecting {
		return false
	}
	i := dialogs.ClipboardFieldAt(d.focusable, x, y)
	if i < 0 || d.focusable[i] == focusable(d.fConnStr) {
		return false
	}
	d.setFocus(i)
	return true
}

// FocusedClipboardTarget implements core.ClipboardHost: whichever text field
// or editor has focus.
func (d *ConnectDialog) FocusedClipboardTarget() core.ClipboardTarget {
	return dialogs.FocusedClipboardTarget(d.focusable, d.focusIdx)
}
