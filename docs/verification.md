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
  tmux sends `C-Tab` as plain Tab and `C-Space` not at all once a pane
  has extended keys: send them as CSI-u, `send-keys -l $'\e[9;5u'`
  (Ctrl+Tab, the focus cycle into the results grid) and `$'\e[32;5u'`
  (Ctrl+Space, a grid's cell menu).
  Mouse works too, as raw SGR: `send-keys -l $'\e[<0;COL;ROWM'` presses,
  `32;` drags, `2;` is the right button, a final `m` releases (1-based).
  Run it as `XDG_CONFIG_HOME=<tmpdir> ./pgms` so it neither reads nor
  writes the real config (killing the session is a SIGHUP: pgms saves its
  unsaved queries under `recovered/` there). The footer is Alt+digit, not
  F-keys: Alt+2 Connect, Ctrl+N a new query, F9 Connect too. Type the
  lab's host *names* (`ubusql1`), not IPs — `~/.pgpass` matches by name.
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
  the floor) and **pg19** (the newest) at least; all five before a tag.
- **Subtle fix** — A/B against a kept pre-fix binary: old reproduces, new
  doesn't.

Tests assert an outcome, not "nothing panicked". Mutate the covered code and
confirm the new test fails. Run each mutation through a script that copies
the file aside and restores it in a `finally`, and counts a build failure as
"not caught" rather than as a failing test; then grep that every mutated line
is back. A shell loop whose backup path was wrong once left eleven mutations
in place (P8.1), and a timeout that killed the script left one (W68: SIGTERM
skips a `finally`). `go test -overlay` mutates without touching the tree, and
lets mutations run side by side.

## Credentials in tests

Live tests and harnesses connect by **service name** (`service=pg18`) or via
`bin/pgx`. No password, and no DSN containing one, appears in a test, a flag
in a committed script, or a log. `testing.md` § Method 1 and § Method 2.

## Static checks

Part of "done", not of a tag: `staticcheck ./...` and `deadcode -test ./...`
in pgMS; `staticcheck ./...` only in pgmo and tuikit (their `deadcode` output
is exported surface, kept deliberately).
Before a tag, and after a change to `_windows.go`/`_unix.go`-style files or
live tests, also run them with `-tags livedb` and with `GOOS=windows` and
`GOOS=darwin` — the default run skips those files.

## Windows

After a change touching paths, files, processes, the environment or the
terminal, and before a tag: `scripts/wintest.sh` (default `go test ./...`;
any go subcommand, e.g. `scripts/wintest.sh vet ./...`). It copies pgMS and
the `replace`d siblings (pgmo, tuikit, gokit: tracked and untracked,
unignored files) to `C:\src` on `win11cli` over ssh and runs go there;
`WIN_HOST=win10cli` for the Windows 10 box. A test that compares paths
builds them with `filepath` (`filepath.FromSlash("/b/d")`), and one that
expects a missing file checks `errors.Is(err, fs.ErrNotExist)`, not the
message: Windows' separators and error texts differ.

To drive the TUI there, cross-build (`GOOS=windows CGO_ENABLED=0 go build`),
`scp` it to a new directory under `C:\src`, set `APPDATA` to a directory in it,
and open the RDP session (`remmina -c <profile>`): the session must be connected
and its Remmina tab in front, or the screen stops updating. From an xrdp desktop
Remmina misreads the arrow keys, AltGr and Super (Down arrives as keypad Enter),
so send keys with `SendInput` from a script inside the session (an interactive
scheduled task, `schtasks /it`); `xdotool` is right for mouse drags. `ubusql1`
takes 1-3 s to resolve there: wait for the query window to say `idle` before F5.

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

Send a live run's output to a file and grep the file — never pipe `go test`
into a filter: a filter that exits early (a bad grep argument, `head`)
orphans the test binary, which dies of SIGPIPE mid-test and skips its
`t.Cleanup`, leaving its throwaway database behind (P15.1.4).

Run what the change touches: `go test -tags livedb . -run '^(TestLiveA|TestLiveB)$' -livedb 'service=pg15'`,
then the same on `service=pg19`, with `~/.local/pg19/bin` first on `PATH`
(the system `pg_dump` is 18 and refuses a 19 server). `-short` skips tests over 15 s. The full run
is for a tag. Separate clusters can run concurrently.

After any change to a query, or a new read, also run the version sweep on
pg15: `go test -tags livedb . -run '^TestLiveVersionSweep$' -v -livedb
'service=pg15'` (pgmo `ARCHITECTURE.md` § Version sweep). A new read fails
`go test ./...` until the sweep drives it.

A probe on the lab touches throwaway objects only: never `GRANT`/`REVOKE`
on a shared system object (`pg_default`, a parameter, `template1`). A
`REVOKE` does not put a NULL ACL back — it leaves an explicit one, which
the sweep's checks of initdb's defaults then fail on (2026-12-15:
`pg_default` on pg15/pg18, restored by a guarded catalog `UPDATE`).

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

On HealthClinic, `todo/sql/healthclinic_load.sh` adds blocking chains and
deadlocks. A `dbname` in `~/.pg_service.conf` beats `PGDATABASE`: name the
database in the conninfo (`-d 'service=pg19 dbname=x'`), or the run goes to
`radu` (2026-12-31).

## What the lab cannot prove

`unverified.md` § Environment lists what the clusters have and lack (no standby,
no `pgaudit`, no known CA). What they cannot raise is verified against
`pgmotest` fakes only, and is listed in `unverified.md` § Not driven live.
