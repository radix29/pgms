package query

import "testing"

// TestNoBegin holds noBegin to psql's command_no_begin, statement by
// statement (src/bin/psql/common.c; the VACUUM, DISCARD ALL, CLUSTER and
// SAVEPOINT rows driven through psql -v AUTOCOMMIT=off on pg18).
func TestNoBegin(t *testing.T) {
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"SELECT 1", false},
		{"insert into t values (1)", false},
		{"BEGIN", true},
		{"start transaction", true},
		{"Commit;", true},
		{"END", true},
		{"ABORT", true},
		{"ROLLBACK", true},
		{"rollback to savepoint a", true},
		{"SAVEPOINT a", false},
		{"RELEASE a", false},
		{"PREPARE TRANSACTION 'x'", true},
		{"PREPARE q AS SELECT 1", false},
		{"/* lead */ VACUUM t", true},
		{"-- c\nvacuum", true},
		{"CLUSTER", true},
		{"cluster;", true},
		{"CLUSTER t", false},
		{"CREATE DATABASE d", true},
		{"CREATE TABLESPACE s LOCATION '/x'", true},
		{"CREATE INDEX CONCURRENTLY i ON t (a)", true},
		{"create unique index concurrently i on t (a)", true},
		{"CREATE INDEX i ON t (a)", false},
		{"CREATE TABLE t (a int)", false},
		{"ALTER SYSTEM SET work_mem = '8MB'", true},
		{"ALTER TABLE t ADD b int", false},
		{"DROP DATABASE d", true},
		{"DROP TABLESPACE s", true},
		{"DROP INDEX CONCURRENTLY i", true},
		{"DROP INDEX i", false},
		{"DROP TABLE t", false},
		{"REINDEX DATABASE d", true},
		{"REINDEX SCHEMA public", true},
		{"REINDEX SYSTEM", true},
		{"REINDEX INDEX i", false},
		{"REINDEX TABLE CONCURRENTLY t", true},
		{"REINDEX TABLE t", false},
		{"REINDEX (VERBOSE) DATABASE postgres", true},
		{"REINDEX (CONCURRENTLY) INDEX public.idx_test", true},
		{"REINDEX (VERBOSE, CONCURRENTLY) TABLE public.test_table", true},
		{"reindex /* between */ (verbose, concurrently) index \"Odd.Name\"", true},
		{"ReInDeX (CONCURRENTLY) TABLE \"MixedCase\"", true},
		{"REINDEX (CONCURRENTLY FALSE) INDEX public.i", false},
		{"REINDEX (CONCURRENTLY TRUE) INDEX public.i", true},
		{"REINDEX (CONCURRENTLY OFF, VERBOSE ON) TABLE t", false},
		{"REINDEX (CONCURRENTLY 1, VERBOSE FALSE) TABLE t", true},
		{"REINDEX (TABLESPACE \"concurrently\", VERBOSE) INDEX i", false},
		{"REINDEX (VERBOSE, CONCURRENTLY TRUE) SCHEMA public", true},
		{"REINDEX INDEX CONCURRENTLY \"Mixed\"", true},
		{"REPACK", true},
		{"repack ;", true},
		{"REPACK (VERBOSE)", true},
		{"REPACK USING INDEX", true},
		{"REPACK t", false},
		{`REPACK "T"`, false},
		{`REPACK "using"`, false},
		{"REPACK (ANALYZE) app.t USING INDEX i", false},
		{"REPACK (CONCURRENTLY) app.t", true},
		{"REPACK (CONCURRENTLY off) app.t", false},
		{"REPACK (", false},
		{"REINDEX (", false},
		{"REINDEX (VERBOSE,)", false},
		{"REINDEX (VERBOSE", false},
		{"UPDATE t SET a = 1", false},
		{"DELETE FROM t", false},
		{"DROP INDEX CONCURRENTLY i", true},
		{"DISCARD ALL", true},
		{"DISCARD TEMP", false},
		{"", false},
		{"(SELECT 1)", false},
	} {
		if got := noBegin(tc.text); got != tc.want {
			t.Errorf("noBegin(%q) = %v, want %v", tc.text, got, tc.want)
		}
	}
}
