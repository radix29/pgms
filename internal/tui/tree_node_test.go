package tui

import (
	"testing"

	"github.com/radix29/pgms/internal/config"
)

// Every NodeType has a row in nodeKinds: a class and a name. A new type left
// out reads as the zero row — no class, no name, never expandable — which no
// compiler catches.
func TestEveryNodeTypeHasAKind(t *testing.T) {
	for nt := range nodeTypeCount {
		k := kindOf(nt)
		if k.class == 0 || k.name == "" {
			t.Errorf("NodeType %d has no nodeKinds row (class %d, name %q)", nt, k.class, k.name)
		}
		if k.class == kindLeaf || k.class == kindExpandable {
			if k.emoji == 0 || k.symbol == 0 {
				t.Errorf("%s: an object type needs both glyphs, has emoji %q symbol %q", k.name, k.emoji, k.symbol)
			}
		}
	}
}

// An expandable type with no loader shows "Loading..." and then nothing,
// forever; a loader on a leaf is never called. Both directions are checked so
// a new folder and its loader land together.
func TestEveryExpandableTypeHasALoader(t *testing.T) {
	for nt := range nodeTypeCount {
		_, ok := childLoaders[nt]
		if nt == NodeSchemaGroup {
			continue // children from regrouping its folder's (TestSchemaGroupNode)
		}
		if hasChildren(nt) && !ok {
			t.Errorf("%s can have children but has no childLoaders entry", nodeTypeName(nt))
		}
		if !hasChildren(nt) && ok {
			t.Errorf("%s has a loader but hasChildren is false: its expander is never drawn", nodeTypeName(nt))
		}
	}
}

// Every folder a loader builds is a folder type (the folder glyph, an
// expander), and the database's list holds each family once.
func TestDatabaseFoldersAreFolders(t *testing.T) {
	seen := map[NodeType]bool{}
	for _, f := range databaseFolders {
		if !isContainerNode(f) {
			t.Errorf("%s is in databaseFolders but is not a folder", nodeTypeName(f))
		}
		if seen[f] {
			t.Errorf("%s is in databaseFolders twice", nodeTypeName(f))
		}
		seen[f] = true
	}
}

// Text-default pictographs get the emoji variation selector in the Emoji
// style only; a symbol such as the table's ▤ must keep its one-column
// presentation, and no other style asks for emoji.
func TestExplorerEmojiIconPresentation(t *testing.T) {
	if got := nodeIconText('🖥', config.IconStyleEmoji); got != string([]rune{'🖥', 0xFE0F}) {
		t.Errorf("server icon text = %q, want it with VS16", got)
	}
	if got := nodeIconText('▤', config.IconStyleEmoji); got != "" {
		t.Errorf("table icon text = %q, want none", got)
	}
	if got := nodeIconText('🖥', config.IconStyleSymbols); got != "" {
		t.Errorf("Symbols style icon text = %q, want none", got)
	}
}

// A folder draws the folder glyph, open or closed, in every style but None,
// which draws nothing at all.
func TestNodeIconStyles(t *testing.T) {
	folder := nodeData{Type: NodeTables}
	if nodeIcon(folder, config.IconStyleEmoji, false) != '📁' || nodeIcon(folder, config.IconStyleEmoji, true) != '📂' {
		t.Error("Emoji folder glyphs wrong")
	}
	if nodeIcon(folder, config.IconStyleSymbols, true) != '▾' {
		t.Error("Symbols expanded folder glyph wrong")
	}
	if got := nodeIcon(nodeData{Type: NodeTable}, config.IconStyleNone, false); got != 0 {
		t.Errorf("None style icon = %q, want 0", got)
	}
	if got := nodeIcon(nodeData{Type: NodeSetting}, config.IconStylePortable, false); got != '=' {
		t.Errorf("Portable setting icon = %q, want '='", got)
	}
}
