package tui

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v3"
	"github.com/radix29/tuikit/core"
	"github.com/radix29/tuikit/dialogs"
	"github.com/radix29/tuikit/theme"
	"github.com/radix29/tuikit/widgets"
)

// layoutFields positions every control for the current pane mode, here
// rather than in Draw alone so the mouse code reads the geometry that was
// painted. A host typed into or out of Fabric's suffix adds or drops the
// Token Scope row.
func (d *ConnectDialog) layoutFields() {
	if d.Rect() != d.layoutRect {
		d.cancelInput()
		d.layoutRect = d.Rect()
	}
	if shown := d.usingEntra() && d.fabricDraft(); shown != d.scopeShown {
		d.syncRows()
	}
	wasHistoryStop := d.historyStop()
	d.twoPane = d.Rect().W >= connectTwoPaneWidth
	inner := d.InnerRect()
	// The last row content may use: the separator sits one above the button
	// row, and nothing a dialog draws belongs at or below it.
	bottom := d.ButtonRowY() - 2

	rx := inner.X + 1
	d.paneRuleX = -1
	if d.twoPane {
		d.paneRuleX = inner.X + connectHistoryPane
		rx = d.paneRuleX + 2
		d.historyHeaderY = inner.Y
		listY := inner.Y + 2
		d.history.SetBounds(inner.X, listY, connectHistoryPane, max(0, bottom-listY+1))
	} else {
		d.history.SetBounds(0, 0, 0, 0)
	}
	d.rightX = rx
	w := max(0, min(connectRightWidth, inner.Right()-rx))

	// The Custom Properties and Appearance sections are anchored to the bottom
	// of the pane, so they stay put as the tab above them changes height. On a
	// short terminal Custom Properties gives up editor rows, then the blank
	// rows above the sections, to keep connectMinFieldRows in the tab; past
	// that the tab shrinks (to one scrolling field row at 80x12). One editor
	// row and the Theme row always stay, so both keep their focus stop and
	// click.
	rows := max(0, bottom-inner.Y+1)
	spare := rows - connectTabChromeRows - connectMinFieldRows - 3 // -3: two rules, Theme
	editorRows := min(connectExtraPropsRows, max(1, spare-2))
	gaps := max(0, spare-editorRows)
	gap, themeGap := min(1, gaps), min(1, max(0, gaps-1))
	d.themeLabelY = max(inner.Y, bottom-1)
	d.ddTheme.SetBounds(rx, d.themeLabelY+1)
	propsBottom := d.themeLabelY - 1 - themeGap
	d.extraPropsLabelY = max(inner.Y, propsBottom-editorRows)
	d.fExtraProps.SetBounds(rx, d.extraPropsLabelY+1, w, max(0, propsBottom-d.extraPropsLabelY))
	d.tabs.SetBounds(rx, inner.Y, w, max(0, d.extraPropsLabelY-gap-inner.Y))
	if d.focusable == nil || wasHistoryStop != d.historyStop() {
		d.rebuildFocusable()
	}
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
	d.tabs.BarStyle = labelStyle
	d.tabs.CaptionStyle = labelStyle
	d.tabs.SeparatorStyle = theme.StyleDialogLine()
	d.tabs.DrawContent(s)

	w := d.fExtraProps.Bounds().W
	if d.usingEntra() {
		dialogs.DrawSectionRule(s, d.rightX, d.extraPropsLabelY, w, "Microsoft Entra")
		first, second := "Tenant/Client ID blank: Microsoft SDK defaults.", "Development sign-in; production: registered app."
		if strings.TrimSpace(d.fClient.Value()) != "" {
			first = "Registered app; tenant required for single-tenant."
			second = "Settings are saved on success; tokens never."
		}
		for i, line := range []string{first, second} {
			if i < d.fExtraProps.Bounds().H { // a short terminal's section has one row
				core.DrawTextClipped(s, d.rightX, d.extraPropsLabelY+1+i, w, theme.StyleDialogDim(), line)
			}
		}
	} else {
		dialogs.DrawSectionRule(s, d.rightX, d.extraPropsLabelY, w, "Custom Properties")
		d.fExtraProps.Draw(s)
	}
	dialogs.DrawSectionRule(s, d.rightX, d.themeLabelY, w, "Appearance")
	d.ddTheme.Draw(s)

	d.DrawSeparator(s)
	d.DrawButtonGroup(s)
	// After the buttons, never before: on a clamped rect DrawButtonGroup
	// clears the whole button row, which would wipe the spinner.
	d.drawConnecting(s)

	// Drawn last, so an open list is not painted over by the fields and
	// buttons below it.
	d.tabs.DrawOverlay(s)
	d.ddTheme.DrawOverlay(s)
}

// drawHistoryPane renders the saved-connection list, its count header and
// the vertical rule dividing it from the tabbed pane.
func (d *ConnectDialog) drawHistoryPane(s tcell.Screen, labelStyle tcell.Style) {
	core.DrawTextClipped(s, d.InnerRect().X, d.historyHeaderY, connectHistoryPane,
		theme.StyleTitleWeight(labelStyle), fmt.Sprintf("Recent Connections (%d)", d.savedCount()))
	ruleStyle := theme.StyleDialogLine()
	core.DrawVLine(s, d.paneRuleX, d.InnerRect().Y, max(0, d.ButtonRowY()-1-d.InnerRect().Y), ruleStyle)
	d.history.Draw(s)
}

// drawConnecting paints the spinner and its label in the free gap the
// button group leaves between Profile... and New.
func (d *ConnectDialog) drawConnecting(s tcell.Screen) {
	if !d.connecting {
		return
	}
	l := d.ButtonGroup().Layout()
	region := widgets.StateRegion{
		Rect: core.Rect{X: l.GapX, Y: l.RightY, W: l.GapW, H: 1},
		StateOptions: widgets.StateOptions{
			Frame: func() widgets.StateFrame {
				return widgets.StateFrame{Text: d.connectLabel, BusySince: d.connectStarted, Animate: true}
			},
			Spinner: connectSpinner,
		},
	}
	region.Draw(s)
}
