package tui

import "github.com/radix29/tuikit/dialogs"

// HelpDialog is the F1 help modal: helpLines (pgMS's keyboard and mouse
// reference) in tuikit's dialogs.TextDialog, which sizes it to the widest
// line or the screen, wraps with a hanging indent that keeps the key/
// description columns, styles the unindented lines as headings and scrolls.
type HelpDialog struct {
	*dialogs.TextDialog
}

// helpMinHeight is the dialog's height floor: below it the help is a sliver
// even when the terminal has room (it is clamped to the screen regardless).
const helpMinHeight = 28

// NewHelpDialog creates the help dialog.
func NewHelpDialog(*App) *HelpDialog {
	return &HelpDialog{dialogs.NewTextDialog(dialogs.TextDialogSpec{
		Title:     "pgMS Help",
		Lines:     helpLines,
		MinHeight: helpMinHeight,
	})}
}

// helpLines is the keyboard reference, and README.md defers to it. It is
// goSSMS's help with every binding whose action pgMS has, worded as there;
// a binding joins it in the change that brings its action, in goSSMS's
// section and order.
var helpLines = []string{
	"pgMS - PostgreSQL Management Studio",
	"",
	"KEYBOARD SHORTCUTS",
	"------------------",
	"",
	"Global",
	"  F1          Show this help",
	"  F10         Activate menu bar",
	"  (in menu)   Left/Right switch menus, Up/Down select an item,",
	"              Enter activates, Escape/F10 closes",
	"  Ctrl+Q      Quit",
	"  Click status bar  Show message history",
	"  F9          Connect to server",
	"  Ctrl+Shift+O Connect too, on terminals that encode it",
	"  Ctrl+W      Close current panel",
	"  Ctrl+C/X/V  Copy / cut / paste (dialog fields)",
	"  Ctrl+A      Select all (dialog fields)",
	"  Ctrl+Z      Undo (a dialog's multi-line field)",
	"  Ctrl+Y      Redo",
	"  Right-click Cut / Copy / Paste / Select All on any text field;",
	"              Copy and Select All on read-only text",
	"",
	"Object Explorer",
	"  View menu   Object Explorer shows and focuses the pane; the [x] on",
	"              its border hides it",
	"  Arrow keys  Navigate tree",
	"  Enter/+     Expand node",
	"  -           Collapse node",
	"  Left/Bksp   Collapse node; if already collapsed, go to parent",
	"  F5          Refresh node",
	"  Alt+G       Group by Schema on/off: tables, views, materialized views,",
	"              foreign tables, functions, procedures, aggregates,",
	"              sequences, types and domains (and their System folders)",
	"              under one node per schema; also the [⋮] on the border",
	"  Right click Context menu (also Shift+F10, Menu key, Ctrl+Space)",
	"  Ctrl+Left   Shrink explorer",
	"  Ctrl+Right  Grow explorer",
	"",
	"Properties Dialogs (Properties... on a node's context menu)",
	"  Tab         Move focus: page list -> page -> buttons",
	"  F5          Reload the current page from the server",
	"  Ctrl+Z      Revert this page to its loaded values",
	"  Ctrl+C      Copy the focused row's value",
	"  Space/Enter On a Privileges State cell, cycle Grant -> Grant With",
	"              Grant -> (none)",
	"  Space/Enter On a Member Of / Members check cell, toggle it",
	"              (checking an option grants the membership)",
	"  Add/Remove  On a Parameters or Storage page, add the typed",
	"              parameter or remove the selected one; edit its value",
	"              in Value",
	"  Up/Down     On a Columns, Constraints grid, show the selected",
	"              row's detail below it",
	"  Esc         Close; while OK/Apply/Script Changes runs, stop it",
	"              instead (so does the Cancel button)",
	"  Script Changes  Copies the statements to the clipboard and shows",
	"              them; nothing is sent",
	"",
	"Focus / Panel Tabs",
	"  Tab              Move focus between Explorer and the panels",
	"  Ctrl+Tab         Cycle focus: Explorer -> panels",
	"  Ctrl+Shift+Tab   Cycle focus in reverse",
	"  Ctrl+Shift+Right Next panel/tab (Object Explorer Details, ...)",
	"  Ctrl+Shift+Left  Previous panel/tab",
	"  Ctrl+0..9        Jump to panel N, counted from the left (0 = Object",
	"                   Explorer Details); only while a panel has focus",
	"  Some terminals reserve Ctrl+Tab/Ctrl+Shift+Tab for their own tab",
	"  switching and never forward it — Ctrl+Shift+Left/Right and Ctrl+0..9",
	"  are the reliable fallback on those.",
	"  The currently focused pane's title/header bar is highlighted.",
	"",
	"Object Explorer Details",
	"  View menu   Object Explorer Details raises and focuses the panel",
	"  Arrow keys  Move the cell cursor",
	"  Ctrl+Space  Cell menu: Show Value, Sort Ascending/Descending",
	"  The selected Object Explorer node: a folder as a list of its",
	"  objects, an object as its properties. [⟳] on the title bar re-reads",
	"  it; F5 on the tree node re-reads both",
	"",
	"Connect Dialog",
	"  Tab         Move focus: History -> the visible tab's controls",
	"              -> buttons",
	"  Up/Down     Pick a saved connection in History (fills the form)",
	"  Enter       In History, connect to the highlighted connection",
	"  Ctrl+PgUp/PgDn  Connection Properties / Connection String tab;",
	"              a string typed there (keyword/value or URI) fills the",
	"              fields when you leave it",
	"  Left/Right  On the buttons, move along Delete, Profile..., New,",
	"              Connect, Cancel (New clears the form; Delete, set",
	"              apart at the left, removes the highlighted saved",
	"              connection after confirming; Profile... names it for",
	"              the command line and sets what it may run through it)",
	"  Esc         Close; while connecting, cancel the attempt",
	"  Empty fields come from the Service's entry in ~/.pg_service.conf,",
	"  then PG* variables and libpq's defaults; no password typed, it",
	"  comes from ~/.pgpass",
	"",
	"Options (Tools menu)",
	"  Tab         Move focus: fields -> buttons",
	"  Enter       In a field, OK",
	"  Esc         Close without applying",
	"",
	"MOUSE",
	"-----",
	"  Click       Select / focus",
	"  Dbl-click   Open / expand; on an Object Explorer Details row,",
	"              navigate into that object (Show Value on a row",
	"              standing for none)",
	"  Header      In Object Explorer Details, sort by that column; click",
	"              again to reverse",
	"  Drag splitter to resize panels",
	"  Help > Key Diagnostics logs mouse events too, which is how a",
	"  modifier the terminal kept for itself is told from a wrong binding.",
}
