# Verifying a change in pgMS

Read when writing or running tests, and before calling anything done.
Commands: `CLAUDE.md` § Build & verify. The lab clusters and how to reach
them: [`testing.md`](testing.md) (the source of truth — not repeated here).

This file is goSSMS's `docs/testing.md` adapted; that document
(`~/go/gossms/docs/testing.md`) has the long-form reasons behind each rule.

## The rule

`go test ./...` passing is not "the change works" — in goSSMS nearly every
real bug was caught by driving the built binary. For TUI or database changes,
run it:

- **TUI** — headless tmux: `tmux new-session -d -s t -x 100 -y 30 ./pgms`,
  `tmux send-keys -t t ...`, `tmux capture-pane -t t -p` (`-p -e` for SGR
  codes, to tell focused from selected). Send `Escape` in its **own**
  `send-keys` (batched, tcell reads `\x1b<key>` as Alt+key). Check focus by
  capture after each key; judge alignment by display width, not by how the
  captured text looks. A `;` ending a `send-keys` argument is tmux's
  command separator and never reaches the app: type SQL as
  `send-keys -l 'SELECT 1\;'`. Alt+0 is the footer's Quit.
- **Database** — a real PostgreSQL cluster from `testing.md`, not a mock.
  Create a throwaway database or schema (`pgms_test_<random>`), exercise the
  real write, drop it — never mutate pre-existing objects, never touch the
  `radu`/`postgres` databases' own objects. A fixture's cleanup drops only
  what it created: no `DROP … IF EXISTS` of a name it did not check was
  absent first — an extension, which has a real name, above all (P8.7b's
  probe of CREATE EXTENSION rights dropped the `pg_stat_statements`
  installed in `radu` on pg15 and pg18; it was reinstalled, its statistics
  lost). Probe extensions in a throwaway database, not in `radu`.
- **Version spread** — a change to catalog SQL runs on **pg15** (the oldest,
  the floor) and **pg18** (the newest) at least; all four before a tag.
- **Subtle fix** — A/B against a kept pre-fix binary: old reproduces, new
  doesn't.

Tests assert an outcome, not "nothing panicked". Mutate the covered code and
confirm the new test fails. Run each mutation through a script that copies
the file aside and restores it in a `finally`, and counts a build failure as
"not caught" rather than as a failing test; then grep that every mutated line
is back. A shell loop whose backup path was wrong once left eleven mutations
in place (P8.1).

## Credentials in tests

Live tests and harnesses connect by **service name** (`service=pg18`) or via
`bin/pgx`. No password, and no DSN containing one, appears in a test, a flag
in a committed script, or a log. `testing.md` § Method 1 and § Method 2.

## Static checks

Part of "done", not of a tag: `staticcheck ./...` and `deadcode -test ./...`
in pgMS; `staticcheck ./...` only in pgmo and tuikit (their `deadcode` output
is exported surface, kept deliberately).

## Race detector

Anything crossing goroutines (`safego`, `postAndWake`, `latest`, a channel,
the activity collectors, the query executor's notice delivery) runs
`go test -race -count=1` on the packages it changed. The whole suite runs
under `-race` before a tag. `-race` needs cgo; the shipped binaries stay
`CGO_ENABLED=0`.

## Fuzzing

After a lexer, splitter or formatter change:
`go test ./internal/sqltext -run XXX -fuzz FuzzLexer -fuzztime 60s -fuzzminimizetime 0`,
and `FuzzLexersAgree` (pgMS's `sqltext` and pgmo's `pgsql.Spans` must find
the same comments, literals, dollar quotes and quoted identifiers). A crasher
is a bug; its `testdata/fuzz/` file stays as the regression seed.

## pgmo's live suite

Run what the change touches: `go test -tags livedb . -run '^(TestLiveA|TestLiveB)$' -livedb 'service=pg15'`,
then the same on `service=pg18`. `-short` skips tests over 15 s. The full run
is for a tag. Separate clusters can run concurrently.

After any change to a query, or a new read, also run the version sweep on
pg15: `go test -tags livedb . -run '^TestLiveVersionSweep$' -v -livedb
'service=pg15'` (pgmo `ARCHITECTURE.md` § Version sweep). A new read fails
`go test ./...` until the sweep drives it.

## Config sandbox

A test package that can save config sandboxes `os.UserConfigDir` in
`TestMain` (`XDG_CONFIG_HOME`, `HOME`, `AppData` → a temp dir) — goSSMS once
flipped the developer's real theme on every test run.

## Loads for the Activity Monitor

`cmd/amdemo/loadtest.sql` in a throwaway database (two or three copies for
Lock waits) where `pgbench` is missing. A load must be many short
statements: a backend reports its counters only when it goes idle, so one
long CALL moved nothing on the dashboards until it ended (P11.2). Stop a load
by its pid (`pgrep -f '^psql service=…'`): `pkill -f <pattern>` also matches
the shell whose command line names the pattern, and killed it.

## Lab prerequisites per phase

Some phases need cluster changes the lab does not have yet
(`PLAN.md` § Lab gaps): `pg_stat_statements` preloaded (P6, P11), `pg_cron`
(P14), `wal_level=logical` (P14). Until the author makes them, those phases
are verified against `pgmotest` fakes only, and say so in
`open-threads.md`.
