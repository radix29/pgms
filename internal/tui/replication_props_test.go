package tui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
)

// A member without a column list publishes every column; one with a list
// shows it in order, and its filter as the server rendered it.
func TestPublicationTableRows(t *testing.T) {
	ts := []*pgmo.PublicationTable{
		{Schema: "app", Name: "orders"},
		{Schema: "app", Name: "items", Columns: []string{"id", "qty"}, RowFilter: "(qty > 0)"},
	}
	got := publicationTableRows(ts)
	want := [][]string{{"app.orders", "(all)", ""}, {"app.items", "id, qty", "(qty > 0)"}}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("rows %q, want %q", got, want)
	}
	if f := publicationFilterRows(ts); len(f) != 1 || f[0][0] != "app.items" || f[0][1] != "(qty > 0)" {
		t.Errorf("filter rows %q, want only app.items", f)
	}
}

// The Tables page says where the rest of the tables come from when the FOR
// TABLE list is not all of them.
func TestPublicationMembersNote(t *testing.T) {
	if n := publicationMembersNote(&pgmo.Publication{}, nil, nil); n != "" {
		t.Errorf("a FOR TABLE publication notes %q", n)
	}
	if n := publicationMembersNote(&pgmo.Publication{AllTables: true}, nil, nil); n == "" || strings.Contains(n, "EXCEPT") {
		t.Errorf("FOR ALL TABLES notes %q", n)
	}
	if n := publicationMembersNote(&pgmo.Publication{AllTables: true}, []string{"app.t"}, nil); !strings.Contains(n, "EXCEPT") {
		t.Errorf("FOR ALL TABLES EXCEPT notes %q", n)
	}
	if n := publicationMembersNote(&pgmo.Publication{}, nil, []string{"app"}); n == "" {
		t.Error("TABLES IN SCHEMA has no note")
	}
}

// How a 19 subscription connects and what it keeps, in words.
func TestSubscriptionOptions19(t *testing.T) {
	for _, tc := range []struct {
		s                        pgmo.Subscription
		conn, retention, timeout string
	}{
		{pgmo.Subscription{ConnInfo: "host=a", WALReceiverTimeout: "-1"}, "host=a", "False", "Server default"},
		{pgmo.Subscription{ConnInfoHidden: true, WALReceiverTimeout: "5s", RetainDeadTuples: true, RetentionActive: true},
			"N/A (superuser only)", "True", "5s"},
		{pgmo.Subscription{ConnInfoHidden: true, ForeignServerOID: 7, ForeignServer: "pub", RetainDeadTuples: true, RetentionActive: true,
			MaxRetention: time.Minute}, "Foreign server pub", "True, for at most 1m0s", ""},
		{pgmo.Subscription{ForeignServerOID: 7, RetainDeadTuples: true, MaxRetention: time.Second},
			"Foreign server with OID 7", "True, for at most 1s (stopped)", ""},
	} {
		if c, r, w := subscriptionConnInfo(&tc.s), subscriptionRetention(&tc.s), subscriptionReceiverTimeout(&tc.s); c != tc.conn ||
			r != tc.retention || w != tc.timeout {
			t.Errorf("%+v: %q, %q, %q", tc.s, c, r, w)
		}
	}
}

// Tables list their state by name and their LSN only where it is set; the
// summary counts in order of progress, an unknown state as other.
func TestSubscriptionTables(t *testing.T) {
	ts := []*pgmo.SubscriptionTable{
		{Schema: "app", Name: "a", State: pgmo.SubscriptionTableDataCopy},
		{Schema: "app", Name: "b", State: pgmo.SubscriptionTableReady, LSN: 0x16B3748},
		{Schema: "app", Name: "c", State: pgmo.SubscriptionTableReady, LSN: 0x16B3748},
		{Schema: "app", Name: "d", State: "x"},
	}
	rows := subscriptionTableRows(ts)
	if rows[0][1] != "data copy" || rows[0][2] != "" || rows[1][1] != "ready" || rows[1][2] != "0/16B3748" {
		t.Errorf("rows %q", rows)
	}
	if got, want := subscriptionStateSummary(ts), "2 ready, 1 data copy, 1 other"; got != want {
		t.Errorf("summary %q, want %q", got, want)
	}
	if got := subscriptionStateSummary(nil); got != "" {
		t.Errorf("empty summary %q", got)
	}
	tables, sequences := splitSubscriptionRelations([]*pgmo.SubscriptionTable{
		{Name: "t", Kind: pgmo.RelationTable},
		{Name: "s", Kind: pgmo.RelationSequence},
		{Name: "p", Kind: pgmo.RelationPartitionedTable},
	})
	if len(tables) != 2 || tables[0].Name != "t" || tables[1].Name != "p" || len(sequences) != 1 || sequences[0].Name != "s" {
		t.Errorf("split %v, %v", tables, sequences)
	}
	if got := subscriptionSlot(&pgmo.Subscription{}); got != "NONE" {
		t.Errorf("no slot reads %q", got)
	}
}
