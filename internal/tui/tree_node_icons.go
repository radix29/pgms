package tui

import "github.com/radix29/pgms/internal/config"

// tree_node_icons.go is the Object Explorer's glyphs: nodeIcon, which picks
// one for a node from its type in a style (Emoji, Symbols, Portable, None).
// Each type's own glyphs, and whether it is a folder, are nodeKinds' columns
// (tree_node_kinds.go). gossms's tree_node_icons.go, less its SQL Server
// substitutions.

// variationSelector16 asks for an emoji's colour presentation.
const variationSelector16 = rune(0xFE0F)

// nodeIcon returns the icon glyph for a node, in the given icon style.
// expanded only affects container ("folder") node types, which show a
// different glyph open vs. closed. style == config.IconStyleNone always
// returns 0 (no icon), which TreeView's Draw treats as "don't draw one". A
// NodeSchemaGroup, a folder, is drawn with the schema glyph.
func nodeIcon(d nodeData, style config.IconStyle, expanded bool) rune {
	if style == config.IconStyleNone {
		return 0
	}
	if d.Type == NodeSchemaGroup {
		return objectIcon(NodeSchema, style)
	}
	if isContainerNode(d.Type) {
		return folderIcon(style, expanded)
	}
	return objectIcon(d.Type, style)
}

// nodeIconText requests emoji presentation for text-default pictographs.
// Only standardized emoji variations belong here: symbols such as the table's
// ▤ must keep their single-column presentation even in Emoji mode.
func nodeIconText(icon rune, style config.IconStyle) string {
	if style == config.IconStyleEmoji {
		switch icon {
		case '🖥', '🛢', '⚙', '🗄', '🎚', '🏷', '🗝', '🛡', '⚠':
			return string([]rune{icon, variationSelector16})
		}
	}
	return ""
}

// folderIcon returns the container glyph for a style, open vs. closed.
func folderIcon(style config.IconStyle, expanded bool) rune {
	if style == config.IconStyleEmoji {
		if expanded {
			return '📂'
		}
		return '📁'
	}
	// Symbols and Portable share the same geometric folder glyphs.
	if expanded {
		return '▾'
	}
	return '▸'
}

// objectIcon returns the glyph for a concrete (non-container) node type.
func objectIcon(t NodeType, style config.IconStyle) rune {
	switch style {
	case config.IconStyleEmoji:
		return objectIconEmoji(t)
	case config.IconStylePortable:
		return objectIconPortable(t)
	default: // Symbols
		return objectIconSymbols(t)
	}
}

// objectIconEmoji and objectIconSymbols read nodeKinds' glyphs; '•' is the
// shared fallback for a type with none.
func objectIconEmoji(t NodeType) rune {
	if r := kindOf(t).emoji; r != 0 {
		return r
	}
	return '•'
}

func objectIconSymbols(t NodeType) rune {
	if r := kindOf(t).symbol; r != 0 {
		return r
	}
	return '•'
}

// objectIconPortable is the Symbols set with the glyphs many terminal fonts
// lack replaced: a setting's '≔' by '=', a column's '⁞' by '•' (gossms's).
func objectIconPortable(t NodeType) rune {
	switch t {
	case NodeSetting:
		return '='
	case NodeColumn:
		return '•'
	}
	return objectIconSymbols(t)
}

// dimmed reports whether the node is an object that is currently off, which
// the tree draws in the muted foreground (TreeNode.Dim): a database nobody
// may connect to, a disabled event trigger.
func (d nodeData) dimmed() bool { return d.Disabled }
