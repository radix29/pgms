package tui

import (
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/dialogs"
	"github.com/radix29/tuikit/theme"
)

type DeviceCodeDialog struct {
	dialogs.MessageDialog
	core.CopyOnly
	app     *App
	prompt  db.DeviceCodePrompt
	cancel  func()
	attempt *entraConnectAttempt
}

const (
	deviceCodeDialogMinW = 64
	deviceCodeDialogH    = 13
)

var deviceCodeButtons = []string{"Copy Code", "Cancel Sign-in"}

func NewDeviceCodeDialog(app *App) *DeviceCodeDialog {
	d := &DeviceCodeDialog{app: app}
	d.InitMessage(dialogs.MessageDialogSpec{
		Title: "Microsoft Entra Sign-in", W: deviceCodeDialogMinW, H: deviceCodeDialogH,
		Buttons: deviceCodeButtons, OnButton: d.doButton, OnEscape: d.cancelSignIn,
	})
	return d
}

func (d *DeviceCodeDialog) showCode(prompt db.DeviceCodePrompt, cancel func(), attempt *entraConnectAttempt) {
	d.prompt, d.cancel, d.attempt = prompt, cancel, attempt
	d.SetLines([]dialogs.MessageLine{
		{Text: "To sign in, open this page in a browser on any device:", Indent: 1},
		{Text: prompt.URL, Indent: 3, Style: theme.StyleDialog().Bold(true)},
		{},
		{Text: "and enter the code:", Indent: 1},
		{Text: " " + prompt.Code + " ", Indent: 3, Style: theme.StyleSelected().Bold(true)},
		{},
		{Text: "The connection continues once the sign-in completes.", Indent: 1},
	})
	d.SetButtons(deviceCodeButtons, 0)
	d.SetSize(max(deviceCodeDialogMinW, core.DisplayWidth(prompt.URL)+8), deviceCodeDialogH)
	d.Show()
}

func (d *DeviceCodeDialog) signInEnded(attempt *entraConnectAttempt) {
	if d.attempt == attempt {
		d.close()
	}
}

func (d *DeviceCodeDialog) close() {
	d.Hide()
	d.prompt, d.cancel, d.attempt = db.DeviceCodePrompt{}, nil, nil
	d.SetLines(nil)
}

func (d *DeviceCodeDialog) cancelSignIn() {
	cancel := d.cancel
	d.close()
	if cancel != nil {
		cancel()
	}
}

func (d *DeviceCodeDialog) doButton(i int) {
	switch i {
	case 0:
		if d.prompt.Code != "" {
			d.app.copyWithStatus(d.prompt.Code)
		}
	case 1:
		d.cancelSignIn()
	}
}

// FocusClipboardTargetAt implements core.ClipboardFocuser: a right-click
// anywhere in the dialog's content, above its buttons, offers the code's Copy
// (gossms 59d311f).
func (d *DeviceCodeDialog) FocusClipboardTargetAt(x, y int) bool {
	return d.prompt.Code != "" && d.InnerRect().Contains(x, y) && y < d.ButtonRowY()
}

// FocusedClipboardTarget implements core.ClipboardHost: the code, so Ctrl+C
// copies it wherever the focus is.
func (d *DeviceCodeDialog) FocusedClipboardTarget() core.ClipboardTarget {
	if d.prompt.Code == "" {
		return nil
	}
	return d
}

// The code is the dialog's one piece of text, always selected and never
// editable: core.CopyOnly refuses the rest.

func (d *DeviceCodeDialog) HasSelection() bool   { return d.prompt.Code != "" }
func (d *DeviceCodeDialog) SelectedText() string { return d.prompt.Code }
func (d *DeviceCodeDialog) CanCopy() bool        { return d.HasSelection() }
