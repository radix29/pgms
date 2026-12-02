package tui

import (
	"fmt"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/controls"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/theme"
)

// layoutFields positions every control for the current pane mode, here
// rather than in Draw so the mouse code reads the geometry that was painted.
func (d *ConnectDialog) layoutFields() {
	if want := d.Rect().W >= connectTwoPaneWidth; want != d.twoPane {
		d.twoPane = want
		d.rebuildFocusable()
	}
	inner := d.InnerRect()
	// The last row content may use: the separator sits one above the button
	// row.
	bottom := d.ButtonRowY() - 2

	rx := inner.X + 1
	d.paneRuleX = -1
	if d.twoPane {
		d.paneRuleX = inner.X + connectHistoryPane
		rx = d.paneRuleX + 2
		d.historyHeaderY = inner.Y
		listY := inner.Y + 2
		d.history.SetBounds(inner.X, listY, connectHistoryPane, max(0, bottom-listY+1))
	}
	d.rightX = rx
	d.tabRect = core.Rect{X: rx, Y: inner.Y, W: max(0, inner.Right()-rx), H: 1}

	row := inner.Y + 2
	for _, f := range []interface{ SetBounds(x, y int) }{
		d.fHost, d.fPort, d.fDatabase, d.fUser, d.fPassword, d.cbRemember,
		d.ddSSLMode, d.fRootCert, d.ddService,
	} {
		f.SetBounds(rx, row)
		row++
	}
	d.hintY = row

	w := d.rightWidth()
	// Custom Properties is anchored to the bottom of the pane, so it stays put
	// as the tab above it changes.
	d.extraPropsLabelY = bottom - 3
	d.fExtraProps.SetBounds(rx, d.extraPropsLabelY+1, w, 3)

	// The Connection String editor fills what the shared section leaves,
	// under its label, with a row kept for a parse error.
	d.connStrLabelY = inner.Y + 2
	d.fConnStr.SetBounds(rx, d.connStrLabelY+1, w, max(1, d.extraPropsLabelY-2-(d.connStrLabelY+1)))
}

// rightWidth is the tabbed pane's content width, from real widget geometry.
func (d *ConnectDialog) rightWidth() int {
	return d.fPassword.InputX() + d.fPassword.Width() + 2 - d.rightX
}

// tabBar returns the right pane's tab bar, built fresh each call; drawing
// and hit-testing share it so clicks land where they look.
func (d *ConnectDialog) tabBar() *controls.TabBar {
	b := &controls.TabBar{
		Labels:   connectTabLabels[:],
		Active:   int(d.tab),
		BarStyle: theme.StyleDialog(),
		OnSelect: func(i int) { d.setTab(connectTab(i)) },
	}
	b.SetBounds(d.tabRect.X, d.tabRect.Y, d.tabRect.W)
	return b
}

// Draw renders the dialog.
func (d *ConnectDialog) Draw(s tcell.Screen) {
	if !d.Visible() {
		return
	}
	d.DrawBase(s)
	d.layoutFields()

	labelStyle := theme.StyleDialog()
	if d.twoPane {
		d.drawHistoryPane(s, labelStyle)
	}
	d.tabBar().Draw(s)
	core.DrawHLine(s, d.rightX, d.tabRect.Y+1, d.rightWidth(), theme.StyleDialogLine())

	w := d.rightWidth()
	switch d.tab {
	case connectTabString:
		core.DrawText(s, d.rightX, d.connStrLabelY, labelStyle, "Connection String (keyword/value or URI):")
		d.fConnStr.Draw(s)
		if d.connStrErr != "" {
			core.DrawTextClipped(s, d.rightX, d.extraPropsLabelY-1, w, theme.StyleDialogError(), d.connStrErr)
		}
	default:
		for _, f := range d.inputFields() {
			f.Draw(s)
		}
		d.cbRemember.Draw(s)
		d.ddSSLMode.Draw(s)
		d.ddService.Draw(s)
		if d.passwordHint != "" {
			core.DrawTextClipped(s, d.rightX, d.hintY, w, theme.StyleDialogDim(), d.passwordHint)
		}
	}

	d.drawSection(s, "Custom Properties", d.extraPropsLabelY)
	d.fExtraProps.Draw(s)

	d.DrawSeparator(s)
	d.DrawSplitButtons(s, connectLeftButtons, connectRightButtons, d.btnFocus, d.buttonsDisabled())
	// After the buttons: a clamped rect's button-row clear would wipe it.
	d.drawConnecting(s, labelStyle)

	// Last, so an open list is not painted over by what lies below it.
	if d.tab == connectTabProperties {
		d.ddSSLMode.DrawOverlay(s)
		d.ddService.DrawOverlay(s)
	}
}

// drawHistoryPane renders the saved-connection list, its count header and
// the vertical rule dividing it from the tabbed pane.
func (d *ConnectDialog) drawHistoryPane(s tcell.Screen, labelStyle tcell.Style) {
	core.DrawTextClipped(s, d.InnerRect().X, d.historyHeaderY, connectHistoryPane,
		labelStyle.Bold(true), fmt.Sprintf("Recent Connections (%d)", len(d.historyConns)))
	ruleStyle := theme.StyleDialogLine()
	for y := d.InnerRect().Y; y <= d.ButtonRowY()-2; y++ {
		core.DrawText(s, d.paneRuleX, y, ruleStyle, "│")
	}
	d.history.Draw(s)
}

// drawSection draws a titled horizontal rule across the tabbed pane.
func (d *ConnectDialog) drawSection(s tcell.Screen, title string, y int) {
	core.DrawHLine(s, d.rightX, y, d.rightWidth(), theme.StyleDialogLine())
	core.DrawText(s, d.rightX+1, y, theme.StyleDialogHighlight(), " "+title+" ")
}

// drawConnecting paints the spinner and "Connecting..." in the gap between
// Profile... and the right-hand button group, clipped to the gap.
func (d *ConnectDialog) drawConnecting(s tcell.Screen, style tcell.Style) {
	if !d.connecting {
		return
	}
	l := d.SplitButtonLayout(connectLeftButtons, connectRightButtons)
	if l.GapW <= 0 {
		return
	}
	x, y := l.GapX, l.RightY
	connectSpinner.DrawSince(s, x, y, style, d.connectStarted)
	lx := x + connectSpinner.Width() + 1
	core.DrawText(s, lx, y, style, core.Truncate("Connecting...", max(0, l.GapX+l.GapW-lx)))
}
