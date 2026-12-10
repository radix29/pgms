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

- Module `github.com/radix29/pgms` (GPL-3.0-or-later). Depends on
  `github.com/radix29/pgmo` (the author's management-object library,
  sibling `~/go/pgmo`, PostgreSQL's gosmo), `github.com/radix29/tuikit` (the
  author's TUI library, sibling `~/go/tuikit`), `github.com/radix29/gotuipic`
  (picture viewer, sibling `~/go/gotuipic`), `github.com/radix29/gokit`
  (stdlib-only helpers extracted from goSSMS, sibling `~/go/gokit`, D11) and
  `github.com/gdamore/tcell/v3`.
- `go.mod`'s `replace … => ../pgmo`, `../tuikit` and `../gokit` are
  deliberately **active** during development; commented out only to tag a
  release against pushed tags of all three (the `dev-with-local-pgmo` skill).
- **Status: planning.** No Go code exists yet. `docs/PLAN.md` is the plan for
  both pgmo and pgms; work follows its phase IDs (`P9.4`).

## Upstream baseline

pgMS is modelled on these sibling commits (`docs/PLAN.md` § Upstream baseline
is the authority and has the full table):

| Repo | Commit | Date |
|---|---|---|
| gossms | `1613e24866d77ea1f5eb13f20a355417f29fad70` | 2026-12-08 |
| gosmo | `23435669672e118c75f485d207077fa87e1337c0` | 2026-11-19 |
| tuikit | `54225788557f4bb439c0f8a5e72f4888e605d0f7` | 2026-11-20 |
| gotuipic | `3408a60c547d48cf439943f4b78b048d2830ffe2` | 2026-11-10 |

To find upstream fixes or features worth porting:

```bash
git -C ~/go/gossms log --oneline --no-merges 1613e24866d7..origin/main
git -C ~/go/gosmo  log --oneline --no-merges 23435669672e..origin/main
git -C ~/go/tuikit log --oneline --no-merges 54225788557f..origin/main
```

Triage each commit as port / n/a / already, port with the upstream sha in the
commit message, log the review in `docs/PLAN.md` § Upstream sync log, then
move the baseline here and in the plan.

## Required reading by task

Read the named document only when the task touches it.

| If touching… | Read first |
|---|---|
| What to build next, scope, phase order | `docs/PLAN.md` |
| User-facing behaviour or features | `README.md` |
| Key bindings | the F1 help (`internal/tui/help_dialog.go` once it exists); until then goSSMS's `internal/tui/help_dialog.go` |
| Anything spanning packages | `ARCHITECTURE.md` § Package map, § Which document owns what |
| Widgets, grids, dialogs, menus, clipboard, mouse, async UI | `docs/ui-rules.md`, then goSSMS's `docs/ui-rules.md` |
| Permission gating, emitted SQL, OE filters, query execution | `docs/db-rules.md` |
| The lab servers (hosts, ports, versions, access) | `docs/testing.md` — the source of truth; never copy its facts elsewhere |
| Writing/running tests, or calling anything done | `docs/verification.md` |
| tuikit (`~/go/tuikit`) | `~/go/tuikit/CLAUDE.md`, then its `README.md` § Design principles and `ARCHITECTURE.md` § Mouse gestures |
| pgmo or tuikit changes / the `replace` directives | the `dev-with-local-pgmo` skill; `~/go/pgmo/CLAUDE.md` |
| How goSSMS did it | `~/go/gossms` at the baseline — read-only reference |
| Known bugs, deferred scope | `docs/open-threads.md` |
| Whether a question is already settled | `docs/decisions.md` |

## The one rule that matters most: verify against real source, don't guess

Never write `tcell`/`pgx`/`pgmo`/`tuikit` calls from memory of similar APIs —
check `go doc`, the module cache (`go env GOMODCACHE`), `~/go/pgmo` or
`~/go/tuikit` first. Never write PostgreSQL catalog SQL from memory either:
run it against the oldest lab cluster (pg15) and the newest (pg18) first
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
go build -o pgms ./cmd/pgms        # build
go run ./cmd/pgms                  # run
go test ./...                      # test
gofmt -w .  &&  go vet ./...       # format, vet
staticcheck ./...  &&  deadcode -test ./...   # must stay clean
go test -race -count=1 ./internal/<pkg>/...  # a change crossing goroutines
scripts/wintest.sh [go args]       # Windows run over ssh (once ported from gossms)
```

**Green tests are not verification** — drive the built binary in tmux
(`docs/verification.md`), against the lab clusters in `docs/testing.md`.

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
record it in `docs/PLAN.md` § tuikit changes. Build and test gossms against
it too.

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

PostgreSQL-specific:

- Identifiers in generated text go through pgmo's `pgsql.QuoteIdent` — never
  hand-quote, never `fmt` a name into SQL.
- Prefer a bound parameter (`$1`) wherever PostgreSQL accepts one; DDL cannot
  take parameters, so DDL uses pgmo's quoting.
- Never rely on the session `search_path` for pgMS's own catalog reads:
  schema-qualify (`pg_catalog.pg_class`).
- Names match exactly — no case-insensitive fallback; a name the user typed
  goes through `pgsql.FoldIdent` first (`docs/db-rules.md`).

## Repo hygiene

- **Never `git commit` (or amend, rebase, push, tag) — only the user commits.**
- Preserve `LICENSE`, `.gitignore`, `.claude/settings.json`, `bin/` and
  `docs/testing.md`.
- Don't edit `CHANGELOG.md`/`RELEASE.md` in a feature or fix unless asked.
- **Check a path exists before writing to it.**
- **Never `git checkout`/`git restore` a file to undo your own edit.**
- Tooling installed for development is reported to the user.

## Self learning

Turn mistakes into rules where they will be loaded again: a one-line rule →
this file; longer → the owning doc (`docs/ui-rules.md`, `docs/db-rules.md`,
`docs/verification.md`, `ARCHITECTURE.md`). Work knowingly left undone →
`docs/open-threads.md`. A settled question → `docs/decisions.md`.
