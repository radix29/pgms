//go:build livedb

package query

import (
	"context"
	"flag"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
)

// livedb is a libpq connection string naming a lab cluster by service
// (docs/verification.md § Credentials in tests): -livedb 'service=pg18'.
var livedb = flag.String("livedb", "", "libpq connection string of a live cluster (service=NAME)")

// liveSession opens a Session on -livedb, closed with the test.
func liveSession(t *testing.T) *Session {
	t.Helper()
	if *livedb == "" {
		t.Skip("no -livedb")
	}
	o, err := pgmo.ParseConnectionString(*livedb)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	srv, err := pgmo.Connect(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	s, st, err := Open(ctx, srv, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if st.Database == "" || st.PID == 0 || st.Tx != TxIdle {
		t.Fatalf("state = %+v", st)
	}
	return s
}

// texts is res's Messages' texts.
func texts(res *Result) []string {
	var out []string
	for _, m := range res.Messages {
		out = append(out, m.Text)
	}
	return out
}

// TestLiveExecuteOrder runs one script of every kind of output and checks
// sets, tags and notices arrive in order, each statement on its own.
func TestLiveExecuteOrder(t *testing.T) {
	s := liveSession(t)
	script := `CREATE TEMP TABLE t (a int, b text);
INSERT INTO t VALUES (1, 'x'), (2, NULL), (3, 'NULL');
DO $$ BEGIN RAISE NOTICE 'hello %', 42; END $$;
SELECT a, b FROM t ORDER BY a;
UPDATE t SET b = 'y' WHERE a = 1 RETURNING a;
SELECT 1 AS one; SELECT 'two'::text AS two
`
	res := s.Execute(context.Background(), script)
	want := []string{"CREATE TABLE", "INSERT 0 3", "NOTICE:  hello 42", "DO", "SELECT 3", "UPDATE 1", "SELECT 1", "SELECT 1"}
	if got := texts(res); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("messages:\n got %q\nwant %q", got, want)
	}
	if len(res.Sets) != 4 || res.Statements != 7 || res.Stopped || res.HasErrors() {
		t.Fatalf("sets %d, statements %d, stopped %v", len(res.Sets), res.Statements, res.Stopped)
	}
	set := res.Sets[0]
	if set.Columns[0] != "a" || set.ColumnTypes[0] != "int4" || set.ColumnTypes[1] != "text" {
		t.Errorf("columns %q types %q", set.Columns, set.ColumnTypes)
	}
	if !set.IsNull(1, 1) || set.IsNull(2, 1) || set.Rows[2][1] != "NULL" {
		t.Errorf("NULL marks wrong: %v", set.Rows)
	}
	// The session persists between runs: the temp table is still there.
	if res := s.Execute(context.Background(), "SELECT count(*) FROM t"); res.HasErrors() || res.Sets[0].Rows[0][0] != "3" {
		t.Fatalf("second run: %q", texts(res))
	}
}

// TestLiveErrorStopsAndPoints checks an error stops the script, carries its
// SQLSTATE and maps its position to the editor line and column.
func TestLiveErrorStopsAndPoints(t *testing.T) {
	s := liveSession(t)
	script := "SELECT 1;\n\nSELECT *\n  FROM nosuch_p94;\nSELECT 2;"
	res := s.Execute(context.Background(), script, WithOrigin(Origin{Line: 10}))
	if !res.Stopped || res.Statements != 2 || len(res.Sets) != 1 {
		t.Fatalf("stopped %v statements %d sets %d", res.Stopped, res.Statements, len(res.Sets))
	}
	last := res.Messages[len(res.Messages)-1]
	if !last.IsError || last.Err == nil || last.Err.Code != "42P01" {
		t.Fatalf("last message %+v", last)
	}
	// Line 4 of the script (1-based), plus the offset; FROM's table at col 7.
	if last.Line != 14 || last.Col != 7 {
		t.Errorf("line %d col %d, want 14 7", last.Line, last.Col)
	}
	if !strings.HasPrefix(last.Text, `ERROR:  42P01: relation "nosuch_p94" does not exist`) ||
		!strings.Contains(last.Text, "\nLINE 14:   FROM nosuch_p94;\n") {
		t.Errorf("text:\n%s", last.Text)
	}
}

// TestLiveNoticesAndInternalPosition checks notices keep their order,
// severity and a meaningful SQLSTATE, and an error in a PL/pgSQL query is
// quoted as psql quotes it: LINE and caret in the QUERY text, after
// DETAIL/HINT, no editor line.
func TestLiveNoticesAndInternalPosition(t *testing.T) {
	s := liveSession(t)
	script := "DO $$ BEGIN RAISE WARNING 'w' USING HINT = 'h'; RAISE NOTICE 'n';\n" +
		"PERFORM relnam\n FROM pg_catalog.pg_class; END $$"
	res := s.Execute(context.Background(), script)
	if len(res.Messages) != 3 {
		t.Fatalf("messages %q", texts(res))
	}
	w, n, e := res.Messages[0], res.Messages[1], res.Messages[2]
	if w.Text != "WARNING:  01000: w\nHINT:  h" || w.Severity() != "WARNING" {
		t.Errorf("warning %q %q", w.Text, w.Severity())
	}
	if n.Text != "NOTICE:  n" || n.Severity() != "NOTICE" {
		t.Errorf("notice %q %q", n.Text, n.Severity())
	}
	if e.Severity() != "ERROR" || e.Line != 0 {
		t.Errorf("error severity %q line %d", e.Severity(), e.Line)
	}
	lines := strings.Split(e.Text, "\n")
	if len(lines) != 7 || lines[0] != `ERROR:  42703: column "relnam" does not exist` ||
		lines[1] != "LINE 1: SELECT relnam" || lines[2] != "               ^" ||
		!strings.HasPrefix(lines[3], "HINT:  ") ||
		lines[4] != "QUERY:  SELECT relnam" || lines[5] != " FROM pg_catalog.pg_class" ||
		!strings.HasPrefix(lines[6], "CONTEXT:  PL/pgSQL function inline_code_block line 2 at PERFORM") {
		t.Errorf("error text:\n%s", e.Text)
	}
}

// TestLiveTransactionStates walks idle → in transaction → failed →
// rolled back, and EndTransaction's commit of a failed block.
func TestLiveTransactionStates(t *testing.T) {
	s := liveSession(t)
	ctx := context.Background()
	if res := s.Execute(ctx, "BEGIN; SELECT 1"); res.Tx != TxActive {
		t.Fatalf("after BEGIN: %v", res.Tx)
	}
	if res := s.Execute(ctx, "SELECT 1/0"); res.Tx != TxFailed || res.Messages[0].Err.Code != "22012" {
		t.Fatalf("after error: %v %q", res.Tx, texts(res))
	}
	res := s.Execute(ctx, "SELECT 1")
	if res.Messages[0].Err == nil || res.Messages[0].Err.Code != "25P02" {
		t.Fatalf("in failed block: %q", texts(res))
	}
	if err := s.EndTransaction(ctx, true); err != ErrCommitRolledBack {
		t.Fatalf("commit of failed block: %v", err)
	}
	if st := s.State(); st.Tx != TxIdle {
		t.Fatalf("after end: %v", st.Tx)
	}
	s.Execute(ctx, "BEGIN; CREATE TEMP TABLE p94_keep (a int)")
	if err := s.EndTransaction(ctx, true); err != nil {
		t.Fatal(err)
	}
	if res := s.Execute(ctx, "SELECT * FROM p94_keep"); res.HasErrors() {
		t.Fatalf("committed table missing: %q", texts(res))
	}
}

// TestLiveCancel cancels a running pg_sleep: the statement fails with
// 57014, the session survives, and a transaction it was in is failed.
func TestLiveCancel(t *testing.T) {
	s := liveSession(t)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(300*time.Millisecond, cancel)
	start := time.Now()
	res := s.Execute(ctx, "BEGIN; SELECT pg_sleep(30); SELECT 2")
	if time.Since(start) > 10*time.Second {
		t.Fatal("cancel did not stop the statement")
	}
	got := texts(res)
	if len(got) < 2 || !strings.Contains(got[len(got)-2], "57014") || got[len(got)-1] != CancelledMessage {
		t.Fatalf("messages %q", got)
	}
	if res.SessionLost || res.Tx != TxFailed {
		t.Fatalf("lost %v tx %v", res.SessionLost, res.Tx)
	}
	if res := s.Execute(context.Background(), "ROLLBACK; SELECT 3"); res.HasErrors() || res.Tx != TxIdle {
		t.Fatalf("after cancel: %q %v", texts(res), res.Tx)
	}
}

// TestLiveSessionLost terminates the session's backend from another
// connection: the next run reports the session lost.
func TestLiveSessionLost(t *testing.T) {
	s := liveSession(t)
	o, _ := pgmo.ParseConnectionString(*livedb)
	ctx := context.Background()
	srv, err := pgmo.Connect(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	if _, err := srv.Pool().Exec(ctx, "SELECT pg_terminate_backend($1)", int32(s.PID())); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	res := s.Execute(ctx, "SELECT 1")
	if !res.SessionLost || !res.HasErrors() {
		t.Fatalf("lost %v messages %q", res.SessionLost, texts(res))
	}
	if res := s.Execute(ctx, "SELECT 1"); res.Messages[0].Text != ErrSessionLost.Error() {
		t.Fatalf("after loss: %q", texts(res))
	}
}

// TestLiveRefusals checks COPY … STDIN and a meta-command are not sent.
func TestLiveRefusals(t *testing.T) {
	s := liveSession(t)
	res := s.Execute(context.Background(), "SELECT 1; COPY pg_class TO STDOUT; SELECT 2")
	if res.Statements != 1 || !res.Stopped || !strings.HasPrefix(texts(res)[1], "COPY") {
		t.Fatalf("statements %d %q", res.Statements, texts(res))
	}
	res = s.Execute(context.Background(), `\d pg_class`)
	if res.Statements != 0 || !strings.HasPrefix(texts(res)[0], "psql meta-commands") {
		t.Fatalf("%q", texts(res))
	}
	if res.Tx != TxIdle || res.SessionLost {
		t.Fatalf("tx %v lost %v", res.Tx, res.SessionLost)
	}
}
