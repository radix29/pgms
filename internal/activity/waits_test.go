package activity

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/radix29/pgmo"
)

func TestWaitCategoryOfNamesEveryType(t *testing.T) {
	for typ, want := range map[string]WaitCategory{
		"":               WaitCPU,
		"LWLock":         WaitLWLock,
		"Lock":           WaitLock,
		"IO":             WaitIO,
		"IPC":            WaitIPC,
		"BufferPin":      WaitBuffer,
		"Buffer":         WaitBuffer, // 19's
		"Client":         WaitClient,
		"Timeout":        WaitTimeout,
		"Extension":      WaitExtension,
		"InjectionPoint": WaitOther, // 17's, and anything later
	} {
		if got := WaitCategoryOf(typ); got != want {
			t.Errorf("WaitCategoryOf(%q) = %s, want %s", typ, WaitCategoryNames[got], WaitCategoryNames[want])
		}
	}
	// A label is the server's own type name, so it reads as pg_stat_activity does.
	for c := WaitLWLock; c < WaitOther; c++ {
		if WaitCategoryOf(WaitCategoryNames[c]) != c {
			t.Errorf("WaitCategoryNames[%d] = %q, not the type it buckets", c, WaitCategoryNames[c])
		}
	}
}

// Who counts as working, measured on 15 and 18 (isWorking).
func TestIsWorking(t *testing.T) {
	for _, tc := range []struct {
		s    pgmo.Session
		want bool
	}{
		{pgmo.Session{State: "active"}, true},
		{pgmo.Session{State: "active", WaitEventType: "Lock"}, true},
		{pgmo.Session{State: "active", WaitEventType: "Client", WaitEvent: "ClientWrite"}, true},
		{pgmo.Session{State: "active", WaitEventType: "Extension"}, true}, // a foreign server's reply
		{pgmo.Session{State: "fastpath function call"}, true},
		{pgmo.Session{State: "idle", WaitEventType: "Client"}, false},
		{pgmo.Session{State: "idle in transaction", WaitEventType: "Client"}, false},
		{pgmo.Session{State: "active", WaitEventType: "Activity", WaitEvent: "WalSenderMain"}, false},
		{pgmo.Session{BackendType: "checkpointer", WaitEventType: "Activity"}, false},
		{pgmo.Session{BackendType: "pg_cron launcher", WaitEventType: "Extension"}, false},
		{pgmo.Session{BackendType: "checkpointer", WaitEventType: "IO", WaitEvent: "DataFileSync"}, true},
		{pgmo.Session{BackendType: "background writer"}, true},
	} {
		if got := isWorking(&tc.s); got != tc.want {
			t.Errorf("isWorking(%+v) = %v, want %v", tc.s, got, tc.want)
		}
	}
}

func TestWaitsCountTheWorkingSessions(t *testing.T) {
	st, waits := countSessions(fixtureSessions())
	got := waits.byCategory()
	want := [waitCategoryCount]float64{WaitCPU: 2, WaitIO: 1, WaitLock: 1}
	if got != want {
		t.Errorf("byCategory = %v, want %v", got, want)
	}
	if st.Hidden != 1 {
		t.Errorf("Hidden = %v, want 1", st.Hidden)
	}
	ev := waits.events()
	if len(ev) != 3 || ev[0].Label() != "CPU" || ev[0].Sessions != 2 {
		t.Fatalf("events = %+v, want CPU first with 2", ev)
	}
	if ev[1].Label() != "IO: DataFileRead" || ev[2].Label() != "Lock: transactionid" {
		t.Errorf("events after CPU = %+v, want type then event order", ev[1:])
	}
}

// Working is the sessions behind the counts.
func TestWorkingAgreesWithTheWaits(t *testing.T) {
	_, waits := countSessions(fixtureSessions())
	got := waitSet{}
	for _, s := range Working(fixtureSessions()) {
		e := WaitEventOf(s)
		got[waitKey{typ: e.Type, event: e.Event}]++
	}
	if !maps.Equal(got, waits) {
		t.Errorf("Working counts %v, the waits %v", got, waits)
	}
}

func TestCountWaits(t *testing.T) {
	labels := func(ev []WaitEvent) (out []string) {
		for _, e := range ev {
			out = append(out, fmt.Sprintf("%s=%d", e.Label(), e.Sessions))
		}
		return out
	}
	ev, hidden := CountWaits(fixtureSessions(), false)
	if got, want := labels(ev), []string{"CPU=2", "IO: DataFileRead=1", "Lock: transactionid=1"}; !slices.Equal(got, want) {
		t.Errorf("working = %v, want %v", got, want)
	}
	if hidden != 1 {
		t.Errorf("hidden = %d, want 1", hidden)
	}
	// all adds the idle clients and the main loops, never the reader.
	ev, _ = CountWaits(fixtureSessions(), true)
	want := []string{"Client: ClientRead=3", "CPU=2", "Activity: CheckpointerMain=1", "Activity: WalSenderMain=1",
		"Extension: Extension=1", "IO: DataFileRead=1", "Lock: transactionid=1"}
	if got := labels(ev); !slices.Equal(got, want) {
		t.Errorf("all = %v, want %v", got, want)
	}
}
