package activity

import (
	"cmp"
	"slices"
	"strings"

	"github.com/radix29/pgmo"
)

// WaitCategory groups what the working sessions wait on into the buckets
// the dashboard plots: PostgreSQL's own wait_event_type, which already is a
// small fixed set, plus CPU for a working session that waits on nothing.
type WaitCategory int

const (
	WaitCPU WaitCategory = iota
	WaitLWLock
	WaitLock
	WaitIO
	WaitIPC
	WaitBuffer
	WaitClient
	WaitTimeout
	WaitExtension
	WaitOther
	waitCategoryCount
)

// WaitCategoryNames label the categories, indexed by WaitCategory: the
// server's wait_event_type names, so a label matches what pg_stat_activity
// and the documentation say. Buffer is 19's, BufferPin before (WaitCategoryOf).
var WaitCategoryNames = [waitCategoryCount]string{
	"CPU", "LWLock", "Lock", "IO", "IPC", "Buffer", "Client", "Timeout", "Extension", "Other",
}

// WaitCategoryOf maps a wait_event_type to its bucket; empty (not waiting)
// is CPU. A type a later release adds (17's InjectionPoint) is Other. 19 renames
// BufferPin Buffer and moves the buffer content locks into it, LWLock's before.
func WaitCategoryOf(waitEventType string) WaitCategory {
	switch waitEventType {
	case "":
		return WaitCPU
	case "LWLock":
		return WaitLWLock
	case "Lock":
		return WaitLock
	case "IO":
		return WaitIO
	case "IPC":
		return WaitIPC
	case "Buffer", "BufferPin":
		return WaitBuffer
	case "Client":
		return WaitClient
	case "Timeout":
		return WaitTimeout
	case "Extension":
		return WaitExtension
	}
	return WaitOther
}

// isWorking reports a process counted in the waits: one at work at the read,
// waiting or not, rather than idle. Measured on 15 and 18:
//
//   - A client session is working while its state is active (or a fastpath
//     call); an idle one waits on Client/ClientRead, which is no load.
//   - The server's own processes report no state. Idle, they wait in their
//     main loop — wait_event_type Activity (CheckpointerMain, WalWriterMain,
//     IoWorkerMain, …), which the documentation defines as idle — or, an
//     extension's background worker (pg_cron's launcher), on Extension.
//     Anything else is work: a checkpointer writing waits on IO, or on
//     nothing while it runs.
//   - Activity is idle whatever the state: a WAL sender reports active
//     while it waits in WalSenderMain.
//
// Hidden sessions (no state, no wait to read) are the caller's to leave out.
func isWorking(s *pgmo.Session) bool {
	if s.WaitEventType == "Activity" {
		return false
	}
	switch s.State {
	case "active", "fastpath function call":
		return true
	case "":
		return s.WaitEventType != "Extension"
	}
	return false
}

// waitKey is one wait event, by type and name; both empty for a working
// session waiting on nothing (CPU).
type waitKey struct {
	typ, event string
}

// waitSet is the working sessions at one read, counted by wait event.
type waitSet map[waitKey]int

// byCategory sums the counts by WaitCategory.
func (w waitSet) byCategory() (out [waitCategoryCount]float64) {
	for k, n := range w {
		out[WaitCategoryOf(k.typ)] += float64(n)
	}
	return out
}

// WaitEvent is one wait event's working sessions at the read: Type and Event
// as pg_stat_activity names them, both empty for CPU.
type WaitEvent struct {
	Category WaitCategory
	Type     string
	Event    string
	Sessions int
}

// Label is "Type: Event", or the category's name for CPU.
func (w WaitEvent) Label() string {
	if w.Type == "" {
		return WaitCategoryNames[w.Category]
	}
	return w.Type + ": " + w.Event
}

// WaitEventOf is what s waits on, CPU for nothing.
func WaitEventOf(s *pgmo.Session) WaitEvent {
	return WaitEvent{Category: WaitCategoryOf(s.WaitEventType), Type: s.WaitEventType, Event: s.WaitEvent, Sessions: 1}
}

// Working is the sessions the waits count (isWorking), without the reading one
// and those whose details are hidden from the role.
func Working(sessions []*pgmo.Session) []*pgmo.Session {
	var out []*pgmo.Session
	for _, s := range sessions {
		if s != nil && !s.IsCurrent && !s.DetailsHidden && isWorking(s) {
			out = append(out, s)
		}
	}
	return out
}

// events lists the set most sessions first, then by type and event, so a
// display never inherits map order.
func (w waitSet) events() []WaitEvent {
	out := make([]WaitEvent, 0, len(w))
	for k, n := range w {
		out = append(out, WaitEvent{Category: WaitCategoryOf(k.typ), Type: k.typ, Event: k.event, Sessions: n})
	}
	slices.SortFunc(out, func(a, b WaitEvent) int {
		return cmp.Or(cmp.Compare(b.Sessions, a.Sessions), strings.Compare(a.Type, b.Type), strings.Compare(a.Event, b.Event))
	})
	return out
}

// CountWaits is the processes of one pg_stat_activity read counted by what
// they wait on, as the Waits chart counts them: the working ones only, or
// with all every process whose wait the role may see — the idle clients'
// ClientRead and the background processes' main loops too. The reading
// session is left out, as are the sessions whose details are hidden from
// the role: hidden is their number. Most sessions first, then by type and
// event.
func CountWaits(sessions []*pgmo.Session, all bool) (events []WaitEvent, hidden int) {
	w := waitSet{}
	for _, s := range sessions {
		switch {
		case s.IsCurrent:
		case s.DetailsHidden:
			hidden++
		case isWorking(s):
			w[waitKey{typ: s.WaitEventType, event: s.WaitEvent}]++
		case all && s.WaitEventType != "":
			w[waitKey{typ: s.WaitEventType, event: s.WaitEvent}]++
		}
	}
	return w.events(), hidden
}
