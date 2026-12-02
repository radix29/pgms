package tui

import (
	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/controls/editor"
	"github.com/radix29/tuikit/dialogs"
	"github.com/radix29/tuikit/widgets"
)

// HandleKey routes keyboard events.
func (d *ConnectDialog) HandleKey(ev *tcell.EventKey) bool {
	if !d.Visible() {
		return false
	}

	// While an attempt is in flight every control but Cancel is inert;
	// Escape and Enter both reach Cancel, and everything else is swallowed.
	if d.connecting {
		switch ev.Key() {
		case tcell.KeyEscape, tcell.KeyEnter:
			d.btnFocus = connectBtnCancel
			d.doButton()
		}
		return true
	}

	// The tabs answer the keys the query panel's result tabs do.
	switch {
	case ev.Key() == tcell.KeyPgUp && ev.Modifiers()&tcell.ModCtrl != 0:
		d.setTab(connectTabProperties)
		return true
	case ev.Key() == tcell.KeyPgDn && ev.Modifiers()&tcell.ModCtrl != 0:
		d.setTab(connectTabString)
		return true
	}

	if d.onButtons() {
		return dialogs.ButtonRowKey(ev, &d.btnFocus, connectButtonCount, d.buttonsDisabled(), d.doButton, d.Hide, d.moveFocus)
	}

	focused := d.focusedWidget()
	// Tab and Backtab never reach an editor, which would indent with them:
	// they are the only way out of it.
	if _, ok := focused.(*editor.Editor); ok {
		switch ev.Key() {
		case tcell.KeyTab:
			d.moveFocus(+1)
			return true
		case tcell.KeyBacktab:
			d.moveFocus(-1)
			return true
		}
	}
	// The focused widget gets the key first (dialogs.FieldRingKey); what it
	// declines is the ring's, and Enter left over presses Connect.
	dialogs.FieldRingKey(ev, focused, d.doButton, d.Hide, d.moveFocus)
	// A dropdown or checkbox changes a setting without a blur.
	switch focused {
	case d.ddSSLMode, d.ddService, d.cbRemember:
		d.refreshConnStr()
	}
	return true
}

// doButton runs the focused button. A gated button does nothing.
func (d *ConnectDialog) doButton() {
	if gated := d.buttonsDisabled(); d.btnFocus >= 0 && d.btnFocus < len(gated) && gated[d.btnFocus] {
		return
	}
	switch d.btnFocus {
	case connectBtnConnect:
		// Text typed into the Connection String tab is what to connect to.
		if !d.applyConnStr() {
			d.app.alertDialog().ShowAlert("Connect", "The connection string does not parse: "+d.connStrErr)
			return
		}
		opts, err := d.currentOptions()
		if err != nil {
			d.app.alertDialog().ShowAlert("Connect", "Cannot connect: "+err.Error())
			return
		}
		d.startConnect(opts)
	case connectBtnNew:
		d.resetForm()
	case connectBtnDelete:
		d.deleteSelectedHistory()
	case connectBtnProfile:
		d.profileSelectedHistory()
	case connectBtnCancel:
		d.Hide()
	}
}

// buttonClicked is SplitButtonClicked over both groups, an index into the
// whole row.
func (d *ConnectDialog) buttonClicked(ev *tcell.EventMouse) int {
	return d.SplitButtonClicked(ev, connectLeftButtons, connectRightButtons)
}

// HandleMouse routes mouse events; ConsumeOutsideClick blocks clicks
// outside the dialog.
func (d *ConnectDialog) HandleMouse(ev *tcell.EventMouse) bool {
	if !d.Visible() {
		return false
	}
	// A release reaches every latched widget wherever it lands, or its next
	// press is swallowed as a continuation of the stale drag.
	if ev.Buttons() == tcell.ButtonNone {
		d.cbRemember.HandleMouse(ev)
		d.ddSSLMode.HandleMouse(ev)
		d.ddService.HandleMouse(ev)
		d.history.HandleMouse(ev)
		d.drag.Release(ev)
	}
	// A gesture the history list latched keeps its events past the edge.
	if mx, my := ev.Position(); d.twoPane && !d.Rect().Contains(mx, my) {
		d.TrackPress(ev)
		if d.history.HandleMouse(ev) {
			return true
		}
	}
	if d.ConsumeOutsideClick(ev) {
		return true
	}
	if dialogs.ForwardReleaseToFocusedField(ev, d.focusedWidget()) {
		return true
	}

	// The wheel scrolls whatever it is over, without moving focus.
	if ev.Buttons() == tcell.WheelUp || ev.Buttons() == tcell.WheelDown {
		if d.twoPane && d.history.HandleMouse(ev) {
			return true
		}
		for _, ed := range d.visibleEditors() {
			if ed.HandleMouse(ev) {
				return true
			}
		}
		return true
	}

	// A right-click in the connection string focuses it and opens its menu.
	if ev.Buttons() == tcell.Button2 {
		if !d.connecting && d.tab == connectTabString && d.fConnStr.HandleMouse(ev) {
			d.setFocus(dialogs.IndexOfFocusable(d.focusable, d.fConnStr))
		}
		return true
	}

	if ev.Buttons() != tcell.Button1 {
		return false
	}

	// While connecting only Cancel answers a click.
	if d.connecting {
		if i := d.buttonClicked(ev); i == connectBtnCancel {
			d.btnFocus = connectBtnCancel
			d.doButton()
		}
		return true
	}

	if d.drag.Replay(ev) {
		return true
	}

	// An open dropdown list is an overlay: first refusal of every click, the
	// open one first (its list may cover the other's row).
	if d.tab == connectTabProperties {
		dropdowns := []*widgets.DropDown{d.ddSSLMode, d.ddService}
		if d.ddService.OverlayActive() {
			dropdowns = []*widgets.DropDown{d.ddService, d.ddSSLMode}
		}
		for _, dd := range dropdowns {
			if dd.HandleMouse(ev) {
				d.setFocus(dialogs.IndexOfFocusable(d.focusable, dd))
				d.refreshConnStr()
				return true
			}
		}
	}

	if i := d.buttonClicked(ev); i >= 0 {
		d.btnFocus = i
		d.doButton()
		return true
	}

	if d.tabBar().HandleMouse(ev) {
		return true
	}

	mx, my := ev.Position()
	if d.twoPane && d.history.HandleMouse(ev) {
		d.setFocus(dialogs.IndexOfFocusable(d.focusable, d.history))
		return true
	}

	if d.tab == connectTabProperties && d.cbRemember.HandleMouse(ev) {
		d.setFocus(dialogs.IndexOfFocusable(d.focusable, d.cbRemember))
		return true
	}

	for _, ed := range d.visibleEditors() {
		if ed.HandleMouse(ev) {
			d.setFocus(dialogs.IndexOfFocusable(d.focusable, ed))
			return true
		}
	}

	if d.tab == connectTabProperties {
		for _, f := range d.inputFields() {
			if f.HitTest(mx, my) {
				d.setFocus(dialogs.IndexOfFocusable(d.focusable, f))
				d.drag.Claim(f, ev)
				return true
			}
		}
	}
	return true
}

// visibleEditors is the editors the active tab shows, in focus order.
func (d *ConnectDialog) visibleEditors() []*editor.Editor {
	if d.tab == connectTabString {
		return []*editor.Editor{d.fConnStr, d.fExtraProps}
	}
	return []*editor.Editor{d.fExtraProps}
}
