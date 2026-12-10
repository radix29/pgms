//go:build livedb

package query

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestLiveMaxRows cuts a large set at the cap: the read stops, the statement
// is cancelled (not drained), the rest of the script does not run, and the
// session goes on idle.
func TestLiveMaxRows(t *testing.T) {
	s := liveSession(t)
	start := time.Now()
	res := s.Execute(context.Background(), "SELECT a.attnum FROM pg_catalog.pg_attribute a, pg_catalog.pg_attribute b, pg_catalog.pg_attribute c; SELECT 2", WithMaxRows(100))
	if time.Since(start) > 10*time.Second {
		t.Fatal("the set was drained, not cancelled")
	}
	if len(res.Sets) != 1 || len(res.Sets[0].Rows) != 100 || !res.Sets[0].Truncated || res.MaxRows != 100 {
		t.Fatalf("sets %d rows %d", len(res.Sets), len(res.Sets[0].Rows))
	}
	if !res.Stopped || res.HasErrors() || res.Tx != TxIdle || res.SessionLost {
		t.Fatalf("stopped %v tx %v lost %v %q", res.Stopped, res.Tx, res.SessionLost, texts(res))
	}
	want := []string{"Result set 1: only the first 100 rows were fetched (Max fetch rows).",
		"The rest of the script was cancelled at Max fetch rows; its remaining statements did not run."}
	if got := texts(res); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("messages %q", got)
	}
	// A set at the cap exactly is not cut; the next statement runs.
	res = s.Execute(context.Background(), "SELECT g FROM generate_series(1, 100) g; SELECT 2", WithMaxRows(100))
	if len(res.Sets) != 2 || res.Sets[0].Truncated || res.HasErrors() {
		t.Fatalf("at the cap: %q", texts(res))
	}
}

// TestLiveMaxRowsInTransaction: inside a transaction block the cancel fails
// the transaction, and Messages says so.
func TestLiveMaxRowsInTransaction(t *testing.T) {
	s := liveSession(t)
	res := s.Execute(context.Background(), "BEGIN; SELECT a.attnum FROM pg_catalog.pg_attribute a, pg_catalog.pg_attribute b, pg_catalog.pg_attribute c", WithMaxRows(10))
	if res.Tx != TxFailed {
		t.Fatalf("tx %v %q", res.Tx, texts(res))
	}
	last := res.Messages[len(res.Messages)-1]
	if !last.IsError || !strings.Contains(last.Text, "failed the open transaction") {
		t.Fatalf("%q", texts(res))
	}
	if res := s.Execute(context.Background(), "ROLLBACK"); res.HasErrors() || res.Tx != TxIdle {
		t.Fatalf("rollback: %q", texts(res))
	}
}

// memSink is a RowSink keeping what it was handed.
type memSink struct {
	sets  [][]string
	oids  [][]uint32
	rows  [][]string
	nulls [][]bool
	ends  []int
}

func (m *memSink) BeginSet(cols []string, oids []uint32) error {
	m.sets, m.oids = append(m.sets, cols), append(m.oids, oids)
	return nil
}

func (m *memSink) Row(cells []string, isNull []bool) error {
	m.rows = append(m.rows, append([]string(nil), cells...))
	m.nulls = append(m.nulls, append([]bool(nil), isNull...))
	return nil
}

func (m *memSink) EndSet(n int) error { m.ends = append(m.ends, n); return nil }

// TestLiveExecuteToSink streams every set to the sink, NULLs marked, and
// cuts at the cap as the grid path does.
func TestLiveExecuteToSink(t *testing.T) {
	s := liveSession(t)
	var m memSink
	res := s.ExecuteToSink(context.Background(), "SELECT 1 AS a, NULL::text AS b; SELECT a.attnum FROM pg_catalog.pg_attribute a, pg_catalog.pg_attribute b, pg_catalog.pg_attribute c", &m, WithMaxRows(5))
	if len(res.Sets) != 0 || res.RowsWritten != 6 || res.SinkSetsTruncated != 1 {
		t.Fatalf("sets %d written %d cut %d %q", len(res.Sets), res.RowsWritten, res.SinkSetsTruncated, texts(res))
	}
	if len(m.sets) != 2 || m.oids[0][0] != 23 || m.ends[0] != 1 || m.ends[1] != 5 {
		t.Fatalf("sink %+v", m)
	}
	if !m.nulls[0][1] || m.rows[0][1] != "NULL" || m.nulls[0][0] {
		t.Fatalf("nulls %v rows %v", m.nulls[0], m.rows[0])
	}
	if res.HasErrors() || res.Tx != TxIdle {
		t.Fatalf("%q", texts(res))
	}
}
