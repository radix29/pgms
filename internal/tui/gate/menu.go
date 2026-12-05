package gate

import (
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/controls"
)

// menu.go wraps a menu item in the rule: its Enabled predicate ANDed with the
// gate's answer, and a Note saying what is missing while withheld.

// Item returns item with its Enabled predicate extended to ask the gate,
// ANDed with any it had: either reason withholds. The note names what is
// missing and shows only when the rights are why the item is grey.
func Item(item controls.MenuItem, sc *db.ServerConn, t Target, rights ...Right) controls.MenuItem {
	if len(rights) == 0 {
		return item
	}
	prev := item.Enabled
	// Read once: the menu is rebuilt on each open and Note is a string.
	item.Note = FactsOf(sc).note(t, rights...)
	// prev alone decides: NoteWhen is consulted only while disabled, and with
	// prev passing that means the gate said no.
	item.NoteWhen = func() bool { return prev == nil || prev() }
	item.Enabled = func() bool {
		if prev != nil && !prev() {
			return false
		}
		return Allows(sc, t, rights...)
	}
	return item
}
