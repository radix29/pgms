package tui

import (
	"context"
	"testing"
)

// latest is tuikit's loop.Latest, whose contract is pinned by its own tests
// (tuikit loop/latest_test.go). What is left here is the two test-only views
// of its token that gossms's tests used to get by touching its fields.

// latestAt advances l until token n is the current one, as if n runs had been
// started; n must not be below l's current token. It stands in for a test
// that needs a specific run current without starting it (a panic repair or a
// stale-guard check driven directly).
func latestAt(l *latest, n int) {
	for !l.Current(n) {
		l.Abandon()
	}
}

// latestToken returns l's current token — the run a test is about to check
// is (or is no longer) current. Tokens start at 0 and only grow.
func latestToken(l *latest) int {
	for n := 0; ; n++ {
		if l.Current(n) {
			return n
		}
	}
}

// The two views agree with each other and with Begin/Done: a run superseded by
// another is no longer current, and its stale Done is refused. The contract
// itself is tuikit's; this pins that the alias and the helpers above read it.
func TestLatestHelpersFollowBegin(t *testing.T) {
	var l latest
	_, first := l.Begin(context.Background())
	if latestToken(&l) != first {
		t.Fatalf("latestToken = %d, want the run just begun (%d)", latestToken(&l), first)
	}
	_, second := l.Begin(context.Background())
	if l.Done(first) {
		t.Error("a superseded run's Done was accepted")
	}
	latestAt(&l, second+2)
	if got := latestToken(&l); got != second+2 {
		t.Errorf("after latestAt(%d), latestToken = %d", second+2, got)
	}
	if l.Current(second) {
		t.Error("an advanced latest still reports the older run current")
	}
}
