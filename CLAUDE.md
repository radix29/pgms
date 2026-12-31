# CLAUDE.md

Context for Claude Code sessions on **pgMS**. It routes to the other docs
rather than repeating them.

## What this is

pgMS (`pgms`) is a portable terminal TUI for managing PostgreSQL, in Go 1.27:
one build for Linux/macOS/Windows, no CGO, no build tags. It is the
PostgreSQL counterpart of **goSSMS** (`~/go/gossms`) and must look, feel and
behave like it, adapted to PostgreSQL. Reuse goSSMS's structure, UX,
keybindings, conventions and test approach; copy nothing SQL Server-specific.
**What gossms already implements, pgms ports — its mechanism, names and
structure — rather than re-designing; only the PostgreSQL-specific part is
new** (the author, 2026-12-10).

- Depends on the author's sibling checkouts `~/go/pgmo` (management objects,
  PostgreSQL's gosmo), `~/go/tuikit` (TUI widgets), `~/go/gotuipic` (picture
  viewer) and `~/go/gokit` (stdlib-only helpers from goSSMS, D11).
- `go.mod`'s `replace … => ../pgmo`, `../tuikit` and `../gokit` are
  deliberately **active** during development; they are commented out only to
  tag a release against pushed tags of all three (the `dev-with-local-pgmo`
  skill).

## Upstream baseline

pgMS is ported from gossms, gosmo, tuikit and gotuipic at fixed commits.
`docs/upstream.md` § Upstream baseline has them; § Checking upstream for changes
to port has the procedure. Port a test from gossms's file at `origin/main`, not
from the commit's diff, because later commits revise it (W27).

## Required reading by task

Read the named document only when the task touches it.

| If touching… | Read first |
|---|---|
| What to build next, scope | `docs/open-threads.md` § Open work |
| Upstream baseline, porting, tuikit change log | `docs/upstream.md` |
| User-facing behaviour or features | `README.md` |
| Key bindings | the F1 help (`internal/tui/help_dialog.go`) |
| The command line (`internal/cli`) | `docs/cli.md` |
| Anything spanning packages | `ARCHITECTURE.md` § Package map, § Which document owns what |
| Widgets, grids, dialogs, menus, clipboard, mouse, async UI | `docs/ui-rules.md`, then goSSMS's `docs/ui-rules.md` |
| Permission gating, emitted SQL, OE filters, query execution | `docs/db-rules.md` |
| The lab servers (hosts, ports, versions, access) | `docs/testing.md` — the source of truth; never copy its facts elsewhere |
| Writing/running tests, or calling anything done | `docs/verification.md` |
| tuikit (`~/go/tuikit`) | `~/go/tuikit/CLAUDE.md`, then its `README.md` § Design principles and `ARCHITECTURE.md` § Mouse gestures |
| pgmo or tuikit changes / the `replace` directives | the `dev-with-local-pgmo` skill; `~/go/pgmo/CLAUDE.md` |
| How goSSMS did it | `~/go/gossms` at the baseline — read-only reference |
| Known bugs, deferred scope | `docs/open-threads.md` |
| What was never proven live, what the lab lacks | `docs/unverified.md` |
| Whether a question is already settled | `docs/decisions.md` |

## The one rule that matters most: verify against real source, don't guess

Never write `tcell`/`pgx`/`pgmo`/`tuikit` calls from memory of similar APIs —
check `go doc`, the module cache (`go env GOMODCACHE`), `~/go/pgmo` or
`~/go/tuikit` first. Never write PostgreSQL catalog SQL from memory either:
run it against the oldest lab cluster (pg15) and the newest (pg19) first
(`bin/pgx pg15 -c '…'`).

- tcell v3 has no `Screen.PollEvent`/`PostEvent` — use the `EventQ()` channel.
  The modifier accessor is `Modifiers()`, not `Mod()`.
- pgmo follows gosmo's conventions: catalog state is exported *fields*;
  **a method ending in `Ref` is a lookup-free handle**, `XByName` reads the
  catalog — not interchangeable (`~/go/pgmo/CLAUDE.md` § Conventions).
- PostgreSQL has no `USE`: a connection is bound to one database. Anything
  touching another database goes through that database's pool.

## Build & verify

```sh
gofmt -w .  &&  go vet ./...       # format, vet
staticcheck ./...  &&  deadcode -test ./...   # must stay clean
go test -race -count=1 ./internal/<pkg>/...  # a change crossing goroutines
scripts/wintest.sh [go args]       # go on win11cli over ssh (WIN_HOST=win10cli)
```

**Green tests are not verification** — drive the built binary in tmux
(`docs/verification.md`), against the lab clusters in `docs/testing.md`.

## Scope and testing

- Do what was asked. Other work worth doing goes at the end of the reply (and
  in `docs/open-threads.md`), not into the change.
- Run the tests for what you changed once, and the full suite once at the end.
  Don't re-run passing tests: it costs time and shows nothing new.
- Treat another agent's report as a claim to check, not as fact.

## Credentials

**Never write a password, connection string with a password, or token into
any file, test, command line or commit.** Lab access goes through
`~/.pg_service.conf` + `~/.pgpass` (`psql service=pg18`) or `bin/pgx` (ssh +
peer auth). Live tests take a service name (`-livedb 'service=pg18'`).

## Changing pgmo or tuikit

pgmo is the author's library: add what pgms needs there as a library feature
rather than working around it — any time, no approval needed, breaking
pgmo's API included (the author, 2026-12-05). Build and test inside the
library first.

**tuikit is shared with goSSMS and other projects: announce, then apply.**
Tell the author before making a tuikit change — what changes and why,
whether it is breaking, and its impact on gossms (the author, 2026-12-05);
record it in `docs/upstream.md` § tuikit changes. Build and test gossms against
it too. Don't create a branch in tuikit: edit the checked-out tree, since the
author handles git.

**Never remove or narrow a pgmo or tuikit capability because pgms doesn't
call it** — they have other users.

**gosmo and gossms are read-only references.** Never edit, build into, or
commit in them from a pgms session.

## Coding conventions

The goSSMS conventions apply unchanged (gossms `CLAUDE.md` § Coding
conventions): match comment density; `internal/db` is context-first with one
form; `core.DisplayWidth(s)`, never `len(s)`, for column math; property-sheet
labels fit `propsheet.LabelWidth` (30); `internal/tui` files one per purpose;
over ~900 non-test lines is a prompt to split; a new `internal/tui` file gets
an `ARCHITECTURE.md` § Package map row in the same commit.

Write `\uXXXX` literals through a script, then check with
`grep -nP '[^\x00-\x7F]'`: Write/Edit can turn them into raw characters, and a
raw BOM breaks the build.

PostgreSQL-specific:

- Identifiers in generated text go through pgmo's `pgsql.QuoteIdent` — never
  hand-quote, never `fmt` a name into SQL.
- Prefer a bound parameter (`$1`) wherever PostgreSQL accepts one; DDL cannot
  take parameters, so DDL uses pgmo's quoting.
- Never rely on the session `search_path` for pgMS's own catalog reads:
  schema-qualify (`pg_catalog.pg_class`).
- Names match exactly — no case-insensitive fallback; a name the user typed
  goes through `pgsql.FoldIdent` first (`docs/db-rules.md`).
- Keywords fold in ASCII only, as PostgreSQL's lexer: never test a word
  for a keyword through `strings.ToUpper` alone (`ın` became `IN`, P15.1.5).

## Repo hygiene

- Never commit, amend, merge, rebase, push or tag unless the user explicitly
  asks.
- Preserve `LICENSE`, `.gitignore`, `.claude/settings.json`, `bin/` and
  `docs/testing.md`.
- Don't edit `CHANGELOG.md`/`RELEASE.md` in a feature or fix unless asked.
- **Check a path exists before writing to it.**
- **Never `git checkout`/`git restore` a file to undo your own edit.**
- Tooling installed for development is reported to the user.

## Self learning

Turn mistakes into rules where they will be loaded again: a one-line rule →
this file; longer → the owning doc (`docs/ui-rules.md`, `docs/db-rules.md`,
`docs/verification.md`, `ARCHITECTURE.md`). Work knowingly left undone, or a
bug found and not fixed → `docs/open-threads.md`. **Only actionable work goes
there**: a check that could not be run → `docs/unverified.md`; an accepted
limitation → `docs/decisions.md` § Accepted limitations. A settled question →
`docs/decisions.md`. Delete an item when it is done.
