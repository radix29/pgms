package tui

import (
	"context"

	"github.com/radix29/tuikit/controls/editor"
	"github.com/radix29/tuikit/propsheet"
)

// prop_comment.go is the Comment page every object's Properties shows:
// PostgreSQL's COMMENT ON, the counterpart of gossms's Extended Properties page
// (one text per object, not a list of named properties). Clearing the text
// removes the comment (COMMENT ON … IS NULL).

// commentEditorHeight is the Comment page's editor height in screen lines, the
// label's included.
const commentEditorHeight = 12

// commentForm builds the Comment page over text, the comment as read, and an
// apply that writes the edited text through set (the object's SetComment,
// "" removing it). set reaches the object through a handle, never a read: under
// Script Changes nothing is read back.
func commentForm(text string, set func(ctx context.Context, text string) error) (*propsheet.Form, propApply) {
	ed := editor.NewEditor(nil)
	ed.SetWrapMode(true)
	ed.SetGutterVisible(false)
	row := propsheet.NewEditorRow("Comment", ed, commentEditorHeight)
	row.SetValue(text)
	f := propsheet.NewForm(
		row,
		propsheet.Note("Clearing the text removes the comment."),
	)
	apply := func(ctx context.Context) error {
		if !row.Dirty() {
			return nil
		}
		return set(ctx, row.Value())
	}
	return f, apply
}
