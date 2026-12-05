package tui

import (
	"github.com/radix29/pgms/internal/tui/gate"
	"github.com/radix29/tuikit/controls"
)

// explorer_new_menu.go is the New <object>... item a folder offers (P8.7b,
// gossms ffa8e8b6afc7's per-folder menus): which folder opens which New
// dialog, and the gate on it. The item opens the menu, above the Filter pair
// and Refresh, as gossms's folderMenu has it (New Query, P9, will lead).

// newObjectEntry is one folder type's New item: its label, the dialog it
// opens, and the rights the gate asks (none: offered, the dialog refusing
// what it alone can tell).
type newObjectEntry struct {
	label  string
	show   func(a *App, node *explorerNode)
	rights []gate.Right
}

// newObjectEntries are the folders with a New item. A schema group of
// Sequences offers New Sequence too, starting at its schema
// (newObjectEntryFor).
var newObjectEntries = map[NodeType]newObjectEntry{
	NodeServer:      {"New Database...", (*App).showNewDatabaseDialog, gate.DatabaseCreateRights()},
	NodeDatabases:   {"New Database...", (*App).showNewDatabaseDialog, gate.DatabaseCreateRights()},
	NodeSchemas:     {"New Schema...", (*App).showNewSchemaDialog, gate.SchemaCreateRights()},
	NodeExtensions:  {"New Extension...", (*App).showNewExtensionDialog, gate.SchemaCreateRights()},
	NodeRoles:       {"New Role...", (*App).showNewRoleDialog, gate.RoleCreateRights()},
	NodeLoginRoles:  {"New Role...", (*App).showNewRoleDialog, gate.RoleCreateRights()},
	NodeGroupRoles:  {"New Role...", (*App).showNewRoleDialog, gate.RoleCreateRights()},
	NodeTablespaces: {"New Tablespace...", (*App).showNewTablespaceDialog, gate.TablespaceCreateRights()},
	// CREATE on the schema picked: no schema's ACL is at hand here, so the
	// dialog refuses one the role may not create in.
	NodeSequences: {"New Sequence...", (*App).showNewSequenceDialog, nil},
}

// newObjectEntryFor is d's New entry, if it has one.
func newObjectEntryFor(d nodeData) (newObjectEntry, bool) {
	t := d.Type
	if t == NodeSchemaGroup {
		// Its folder's entry; a group's GroupOf is always a grouped folder
		// (zero, NodeServer, never is).
		if !groupedFolderTypes[d.GroupOf] {
			return newObjectEntry{}, false
		}
		t = d.GroupOf
	}
	e, ok := newObjectEntries[t]
	return e, ok
}

// newObjectMenuItems is node's New item, gated, or nil.
func (a *App) newObjectMenuItems(node *explorerNode) []controls.MenuItem {
	e, ok := newObjectEntryFor(node.data)
	if !ok {
		return nil
	}
	sc := resolveConn(node)
	item := controls.MenuItem{Label: e.label, Action: func() { a.showNewObject(node) }}
	return []controls.MenuItem{gate.Item(item, sc, gate.Target{Database: node.data.DBName}, e.rights...)}
}

// showNewObject opens node's New dialog, the gate asked again: a menu item is
// the first of two guards.
func (a *App) showNewObject(node *explorerNode) {
	e, ok := newObjectEntryFor(node.data)
	if !ok {
		return
	}
	sc := resolveConn(node)
	t := gate.Target{Database: node.data.DBName}
	if !gate.Allows(sc, t, e.rights...) {
		a.setStatus(e.label[:len(e.label)-3] + ": " + gate.RequiresText(gate.FactsOf(sc), t, e.rights...))
		return
	}
	e.show(a, node)
}
