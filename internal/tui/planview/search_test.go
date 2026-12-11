package planview

import (
	"testing"
	"unicode/utf8"

	"github.com/gdamore/tcell/v3"
)

// typeString feeds each rune of s through HandleKey, as if typed.
func typeString(v *PlanView, s string) {
	for _, r := range s {
		v.HandleKey(keyRune(r))
	}
}

func TestSearch_FindsAndJumpsToMatch(t *testing.T) {
	v := newTreeTabView(t)
	if !v.HandleKey(keyRune('/')) {
		t.Fatal("HandleKey('/') returned false")
	}
	if !v.searchSt.active {
		t.Fatal("searchSt.active = false after '/'")
	}
	typeString(v, "bitmap heap")
	if !v.HandleKey(namedKey(tcell.KeyEnter)) {
		t.Fatal("HandleKey(Enter) returned false")
	}
	if v.searchSt.active {
		t.Error("searchSt.active = true after confirming, want false")
	}
	if len(v.searchSt.matches) == 0 {
		t.Fatal("no matches found for \"bitmap heap\", want the Bitmap Heap Scan")
	}
	n := v.selectedNode()
	if n == nil || n.NodeType != "Bitmap Heap Scan" {
		t.Errorf("selected node = %+v, want the Bitmap Heap Scan", n)
	}
}

func TestSearch_NoMatchesReportsStatus(t *testing.T) {
	v := newTreeTabView(t)
	var status string
	v.OnStatus = func(msg string) { status = msg }
	v.HandleKey(keyRune('/'))
	typeString(v, "nonexistentnode")
	v.HandleKey(namedKey(tcell.KeyEnter))
	if len(v.searchSt.matches) != 0 {
		t.Fatalf("matches = %v, want none", v.searchSt.matches)
	}
	if status == "" {
		t.Error("OnStatus was never called to report no matches")
	}
}

func TestSearch_EscapeCancelsWithoutMovingSelection(t *testing.T) {
	v := newTreeTabView(t)
	start := v.selectedID
	v.HandleKey(keyRune('/'))
	typeString(v, "doctors")
	if !v.HandleKey(namedKey(tcell.KeyEscape)) {
		t.Fatal("HandleKey(Escape) returned false while searching")
	}
	if v.searchSt.active {
		t.Error("searchSt.active = true after Escape, want false")
	}
	if v.selectedID != start {
		t.Errorf("selectedID changed to %d after cancelling search, want unchanged %d", v.selectedID, start)
	}
}

func TestSearch_DigitDuringSearchDoesNotSwitchTabs(t *testing.T) {
	v := newTreeTabView(t)
	v.HandleKey(keyRune('/'))
	v.HandleKey(keyRune('1')) // would switch to TabPlan if not swallowed by search
	if v.activeTab != TabTree {
		t.Errorf("activeTab = %v after typing '1' during search, want it to stay TabTree", v.activeTab)
	}
	if v.searchSt.query != "1" {
		t.Errorf("searchSt.query = %q, want \"1\" to have been appended", v.searchSt.query)
	}
}

func TestSearch_NextPreviousCycle(t *testing.T) {
	v := newTreeTabView(t)
	v.HandleKey(keyRune('/'))
	typeString(v, "seq scan") // matches 3 leaf nodes in the fixture
	v.HandleKey(namedKey(tcell.KeyEnter))
	if len(v.searchSt.matches) < 2 {
		t.Fatalf("matches = %v, want at least 2 to test cycling", v.searchSt.matches)
	}
	first := v.selectedID
	v.HandleKey(keyRune('n'))
	if v.selectedID == first {
		t.Error("selectedID unchanged after 'n', want it to advance to the next match")
	}
	v.HandleKey(keyRune('N'))
	if v.selectedID != first {
		t.Errorf("selectedID = %d after 'N', want back to %d", v.selectedID, first)
	}
}

func TestJumpToWarning_MovesToWarnedOperator(t *testing.T) {
	v := newTreeTabView(t)
	// Force a warning onto a specific node, the only one, so the test doesn't
	// depend on the warnings the fixture happens to carry.
	for _, n := range v.currentStatement().Nodes() {
		n.Warnings = nil
	}
	target := v.currentStatement().Nodes()[5]
	target.Warnings = []string{"Test Warning"}
	v.HandleKey(keyRune('w'))
	if v.selectedID != target.ID {
		t.Errorf("selectedID = %d after 'w', want %d (the only warned node)", v.selectedID, target.ID)
	}
}

func TestEstimatedToggle_TileRowsText(t *testing.T) {
	v := newTreeTabView(t)
	n := v.currentStatement().Nodes()[0]
	if !n.Analyzed {
		t.Fatal("fixture's first node was not analyzed — test assumption broken")
	}
	before := v.tileRowsText(n)
	v.HandleKey(keyRune('p'))
	if !v.showEstimated {
		t.Fatal("showEstimated = false after 'p', want true")
	}
	after := v.tileRowsText(n)
	if before == after {
		t.Errorf("tileRowsText unchanged (%q) after toggling showEstimated, want the estimate instead of the actual", before)
	}
}

// TestSearch_BackspaceRemovesWholeCharacter pins E3: Backspace used to cut
// one byte, leaving half of a multi-byte character in the query.
func TestSearch_BackspaceRemovesWholeCharacter(t *testing.T) {
	v := newTreeTabView(t)
	v.HandleKey(keyRune('/'))
	typeString(v, "xé")
	v.HandleKey(namedKey(tcell.KeyBackspace2))
	if v.searchSt.query != "x" || !utf8.ValidString(v.searchSt.query) {
		t.Errorf("query after Backspace = %q, want \"x\"", v.searchSt.query)
	}
	v.HandleKey(namedKey(tcell.KeyBackspace2))
	if v.searchSt.query != "" {
		t.Errorf("query after second Backspace = %q, want empty", v.searchSt.query)
	}
}
