package tui

import (
	"fmt"
	"strings"

	dbconn "github.com/radix29/pgms/internal/db"
	"github.com/radix29/tuikit/controls"
)

// detail_browser_ops.go is the Object Explorer Details pane's write path
// (gossms ffa8e8b6afc7, detail_browser_ops.go): the Delete its grid's context
// menu offers over whatever rows the selection covers. It lives here because
// the tree has a single selection, so SSMS's multi-object Delete can come
// only from the pane. Rename and Move to Schema stay the tree's: neither means
// anything applied to a set.

// selectedRowObjects is the object each selected row describes, in row order,
// or nil when this view's rows are not objects, the selection runs past them,
// or the objects were installed for another node than the current one
// (detailMenuItems pairs them with currentNode's connection).
//
// DataGrid.SelectedRows, never a rectangle: Ctrl+click builds a selection no
// rectangle describes.
func (db *DetailBrowser) selectedRowObjects() []nodeData {
	if len(db.rowObjs) == 0 || db.rowObjsNode != db.currentNode {
		return nil
	}
	rows := db.grid.SelectedRows()
	objs := make([]nodeData, 0, len(rows))
	for _, r := range rows {
		if r < 0 || r >= len(db.rowObjs) {
			return nil
		}
		objs = append(objs, db.rowObjs[r])
	}
	if len(objs) == 0 {
		return nil
	}
	return objs
}

// detailMenuItems is the pane's contribution to the grid's context menu,
// rebuilt each time the menu opens so it describes the selection in force.
func (a *App) detailMenuItems(db *DetailBrowser) []controls.MenuItem {
	objs := db.selectedRowObjects()
	if len(objs) == 0 || db.currentNode == nil {
		return nil
	}
	sc := resolveConn(db.currentNode)
	if sc == nil {
		return nil
	}
	// Every selected object has to be deletable, not just the first: a batch
	// that dropped what it could and skipped the rest would be a partial
	// delete nobody asked for.
	for _, n := range objs {
		if op := objectOpFor(n); op == nil || op.drop == nil {
			return nil
		}
	}
	// A type deleted on its own (a database, a role) is offered as a withheld
	// item naming the row to keep, not left out: a Delete that vanishes when a
	// second row is selected reads as the pane having none.
	if len(objs) > 1 {
		for _, n := range objs {
			if op := objectOpFor(n); deletedAlone(op) {
				return []controls.MenuItem{{
					Label:   deleteItemLabel(objs),
					Enabled: func() bool { return false },
					Note:    soloDeleteReason(op, n),
				}}
			}
		}
	}
	// The folder, not the rows: the objects are gone, and it is the folder's
	// listing that has to be read again. A schema group's is its folder's.
	node := db.currentNode
	if node.data.Type == NodeSchemaGroup && node.Parent != nil {
		node = node.Parent
	}
	item := controls.MenuItem{
		Label: deleteItemLabel(objs),
		Action: func() {
			a.confirmDeleteObjects(sc, objs, func() { a.explorer.ReloadFolders(sc, sameFolderAs(node)) })
		},
	}
	return []controls.MenuItem{gateDeleteSelection(item, sc, objs)}
}

// deleteItemLabel names what the item deletes: the plain verb for one object,
// the count and the shared noun for a selection of one kind, a bare count for
// a mixed one.
func deleteItemLabel(objs []nodeData) string {
	if len(objs) == 1 {
		return "Delete..."
	}
	noun := objectOpFor(objs[0]).noun
	for _, n := range objs[1:] {
		if objectOpFor(n).noun != noun {
			return fmt.Sprintf("Delete %d Objects...", len(objs))
		}
	}
	return fmt.Sprintf("Delete %d %s...", len(objs), pluralNoun(noun))
}

// pluralNoun pluralises an objectOp noun: "Index" and "Statistics Object"
// aside, the table's nouns take -s ("Policy" -ies).
// TestEveryObjectOpNounPluralises keeps that true as the table grows.
func pluralNoun(noun string) string {
	switch {
	case strings.HasSuffix(noun, "x") || strings.HasSuffix(noun, "s"):
		return noun + "es"
	case strings.HasSuffix(noun, "y") && !strings.ContainsAny(noun[len(noun)-2:len(noun)-1], "aeiou"):
		return noun[:len(noun)-1] + "ies"
	}
	return noun + "s"
}

// gateDeleteSelection withholds Delete unless every selected object may be
// deleted — asked per object, as the tree's item asks for one (owners differ
// row by row) — with a note naming the first that may not: "needs ownership"
// on a forty-row selection does not say which row to deselect.
func gateDeleteSelection(item controls.MenuItem, sc *dbconn.ServerConn, objs []nodeData) controls.MenuItem {
	for _, n := range objs {
		if objectAllowed(sc, n, actionDelete) {
			continue
		}
		why := objectWithheld(sc, n, actionDelete)
		if why == "" {
			probe := gatedObjectItem(controls.MenuItem{}, sc, n, actionDelete)
			why = probe.Note
		}
		item.Enabled = func() bool { return false }
		item.Note = objectDataName(n) + ": " + why
		return item
	}
	return item
}
