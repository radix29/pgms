package tui

import (
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/query"
	"github.com/radix29/pgms/internal/tui/sqledit"
	"github.com/radix29/tuikit/controls/editor"
	"github.com/radix29/tuikit/propsheet"
	"github.com/radix29/tuikit/theme"
	"github.com/radix29/tuikit/widgets"
)

// What-If Index dialog geometry: it fits an 80x24 terminal.
const (
	whatIfDialogW     = 76
	whatIfDialogH     = 22
	whatIfEditorRows  = 8 // the label's line included
	whatIfHideLabel   = "Hide Indexes"
	whatIfHideWidth   = 57
	whatIfDialogLimit = "Estimated plans only: nothing runs and no index is built. HypoPG takes " +
		"B-tree, hash, BRIN and bloom indexes."
)

// whatIfDraft is what the dialog holds as typed.
type whatIfDraft struct {
	create string // CREATE INDEX statements
	hide   string // index names, separated by commas
}

// parse reads the draft, or says what is wrong with it.
func (w whatIfDraft) parse() (out query.WhatIf, err error) {
	if out.Create, err = query.IndexDefinitions(w.create); err != nil {
		return out, err
	}
	out.Hide, err = query.IndexNames(w.hide)
	return out, err
}

// WhatIfDialog is What-If Index: the indexes to plan a query window's script
// with, as if they existed, and the existing ones to plan it without
// (query.Session.ExplainWhatIf). pgMS's own: gossms has none.
type WhatIfDialog struct {
	*propsheet.FormDialog
	app *App

	// target is the window whose session plans; it also names what the
	// editor completes.
	target *QueryPanel
	accept func(whatIfDraft, query.WhatIf)

	planned *propsheet.NoteRow // what will be planned
	create  *editor.Editor
	hide    *widgets.InputField
	hint    *propsheet.HintRow
}

// NewWhatIfDialog creates the dialog.
func NewWhatIfDialog(app *App) *WhatIfDialog {
	d := &WhatIfDialog{app: app}
	d.planned = propsheet.DynamicNote("")
	d.hint = propsheet.Hint()
	d.create = editor.NewEditor(sqledit.Highlighter(theme.Active()))
	d.create.SetIndentRule(sqledit.IndentRule(d.create))
	sqledit.Configure(d.create)
	d.create.SetPairFinder(sqledit.PairAt)
	d.create.SetGutterVisible(false)
	d.create.OnRightClick = func(x, y int) { d.showEditorMenu(x, y) }
	completion := app.installCompletion(d.create, func() (*db.ServerConn, string) {
		if d.target == nil {
			return nil, ""
		}
		return d.target.conn, d.target.database
	})
	completion.path = func() []string {
		if d.target == nil {
			return nil
		}
		return d.target.sessionPath()
	}
	d.hide = widgets.NewInputField(whatIfHideLabel, whatIfHideWidth, false)
	d.hide.OnChange = func(string) { d.hint.Clear() }
	d.FormDialog = propsheet.NewFormDialog("What-If Index", whatIfDialogW, whatIfDialogH, propsheet.NewForm(
		d.planned,
		propsheet.NewEditorRow("Plan as if these existed (CREATE INDEX statements, ';' between):", d.create, whatIfEditorRows),
		propsheet.NewFieldRow(d.hide),
		propsheet.Note("Existing indexes to plan without, separated by commas."),
		propsheet.Note(whatIfDialogLimit),
		d.hint,
	), []string{"Compare Plans", "Cancel"})
	d.OnButton = d.pressButton
	return d
}

// ShowWhatIf opens the dialog for p with draft filled in; planned says what
// accept, given the draft once it reads, will plan.
func (d *WhatIfDialog) ShowWhatIf(p *QueryPanel, planned string, draft whatIfDraft, accept func(whatIfDraft, query.WhatIf)) {
	d.target, d.accept = p, accept
	d.planned.SetText(planned)
	d.create.SetText(draft.create)
	d.hide.SetValue(draft.hide)
	d.hint.Clear()
	d.Form.Reset()
	d.Show()
}

func (d *WhatIfDialog) draft() whatIfDraft {
	return whatIfDraft{create: d.create.Text(), hide: d.hide.Value()}
}

func (d *WhatIfDialog) showEditorMenu(x, y int) {
	d.app.showClipboardMenu(d.create, x, y)
	d.app.contextMenu.MarkContext()
}

func (d *WhatIfDialog) pressButton(i int) {
	if i != 0 {
		d.Hide()
		return
	}
	draft := d.draft()
	w, err := draft.parse()
	switch {
	case err != nil:
		d.hint.SetError(err.Error())
		return
	case w.Empty():
		d.hint.SetError("Give an index to try, or an existing one to hide.")
		return
	}
	d.Hide()
	d.accept(draft, w)
}
