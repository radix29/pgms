# Architecture

pgMS is an application layer (`internal/tui`) that wires an
application-agnostic TUI library to PostgreSQL via `pgmo`. The TUI library is
`github.com/radix29/tuikit` (sibling `~/go/tuikit`), shared with goSSMS. The
layout mirrors goSSMS (`~/go/gossms/ARCHITECTURE.md`); where a section below
says "as goSSMS", goSSMS's text is the long-form *why* and applies unchanged.

**Status: planning.** Packages below are the target layout from
`docs/PLAN.md`; none has code yet. Each row gains detail as its phase lands.

## Why split this way

As goSSMS: `tuikit` holds all rendering, focus, scrolling and drag/resize
logic exactly once, over generic `Rect`s, `TreeNode`s with an `any` `Tag`, and
string rows. `tui` never re-implements widget mechanics; it supplies data and
callbacks.

**Invariant: tuikit imports nothing of pgMS or `pgmo`.** A widget mechanic
pgMS needs is *proposed* for tuikit (approval required — `CLAUDE.md`), never
worked around silently.

**Invariant: `pgmo` knows nothing of pgMS.** pgMS-specific behaviour stays in
`internal/`; a missing capability is added to pgmo as a library feature.

**Invariant (from P16): `internal/cli` must not reach `internal/tui`, tcell,
or any tuikit package** — goSSMS's `TestNoTUIImports` carries over with the
command line.

## Which document owns what

A rule stated twice drifts. State it once, in its owner; elsewhere summarize
and link.

| Document | Authoritative for |
|---|---|
| `CLAUDE.md` | Working rules for every task, the upstream baseline, and where to read next |
| `docs/PLAN.md` | The plan for pgmo **and** pgms: phases, parity analysis, tuikit proposals, open questions, upstream sync log |
| `docs/testing.md` | The lab clusters: hosts, ports, versions, access methods, installed client tools |
| `docs/verification.md` | What counts as verification: tmux and live-cluster harnesses, race, fuzz, static checks |
| `docs/ui-rules.md` | The enforceable form of every `internal/tui` idiom (inherits goSSMS's) |
| `docs/db-rules.md` | Permission gating, emitted SQL, Object Explorer filters, query execution |
| `docs/cli.md` | The command-line contract (post-v1, P16) |
| `ARCHITECTURE.md` | Package map, layering, data flow, threading, and the *why* behind each idiom |
| tuikit's `README.md` / `ARCHITECTURE.md` | Everything inside the library |
| `docs/open-threads.md` | Work knowingly left undone |
| `docs/decisions.md` | Settled decisions and exclusions — the "do not re-raise" record |

`README.md` is user-facing and owns features; the F1 help dialog is the
keyboard reference.

## How a query runs

Target design (P9.4); differs from goSSMS where PostgreSQL does:

1. The editor's text is split into statements by `internal/sqltext`
   (`;` outside quotes, dollar quotes and comments). There is no `GO`.
2. Each query tab owns one dedicated connection (`pgxpool` acquire, held for
   the tab's life) so session state — transaction, `SET`, temp tables —
   persists between runs, as a goSSMS query session does.
3. Each statement is sent on its own; results stream row by row to the grid's
   arena; the command tag, notices (`RAISE NOTICE`) and errors are appended
   to Messages in arrival order through the session's notice hook.
4. An error stops the script; a failed transaction is reported as such and
   left for the user to `ROLLBACK` (PostgreSQL rejects every statement until
   then). The error's `position` maps back to an editor offset.
5. Cancel sends a pgconn cancel request for the running statement; the
   context is cancelled when the tab closes.

## Threading model

As goSSMS (`~/go/gossms/ARCHITECTURE.md` § Threading model) and tuikit's
`ARCHITECTURE.md` § Threading: one UI goroutine owns all state; work runs on
goroutines started through `loop.Runner` (`safego`), and results come back
through `loop.Poster` (`postAndWake`). A newer load supersedes an older one
through `loop.Latest`.

## Per-database connections

PostgreSQL binds a connection to one database. pgmo's `Server` keeps one pool
per database, opened lazily (P2.2.3). In pgMS:

- Object Explorer reads a database's catalog through that database's pool.
- A query tab's database picker reconnects the tab (no `USE`).
- The capability probe is per connection: `Capabilities` for the cluster
  scope, `DatabasePrivileges` for every database at once (`pg_database` is
  shared, so no per-database pool is needed to ask).

## Package map

```
pgms/
├── cmd/
│   ├── pgms/                # main entry point: no argument → TUI; --version; other arguments → command line (P16)
│   ├── plandemo/            # dev harness: hosts the EXPLAIN viewer full-screen against a plan file (not shipped)
│   └── amdemo/              # dev harness: Activity Monitor dashboards on mock data (not shipped)
├── packaging/linux/         # pgms.desktop + hicolor icons for archives, Homebrew and the .deb (P15)
├── scripts/                 # wintest.sh: run go on win10cli over ssh (P15)
├── internal/
│   ├── config/              # saved connections (JSON in the user config dir /pgms/), profiles, AES-256-GCM password store (pgms.key), libpq service/pgpass lookups (D7)
│   ├── db/                  # pgmo connection wrapper: config.Connection → pgmo.ConnectionOptions, per-role application_name, capability probe, keyed single-flight
│   ├── activity/            # Activity Monitor collection over pgmo's pg_stat_* readings: differencing, wait-event categories, 30-minute store, collectors
│   ├── query/               # script executor: statement splitting (internal/sqltext), result sets, notices, command tags, cancel, cell text per type OID
│   ├── explain/             # parses EXPLAIN (FORMAT JSON) into an operator tree; derived figures; plan comparison. No TUI/DB deps
│   ├── dump/                # pg_dump / pg_restore / pg_dumpall runner: tool discovery, version check, temp PGPASSFILE, progress (P13; PLAN D12)
│   ├── scripting/           # Script As without a screen: per family, the verbs and their pgmo Scripter call; shared with the CLI
│   ├── sqltext/             # the one PostgreSQL lexer: tokens, statement splitter, StatementAt
│   ├── format/              # Format Document: the PostgreSQL SQL style; JSON and XML come from gokit
│   ├── version/             # pgms version metadata (ldflags → BuildInfo → "(devel)")
│   ├── cli/                 # the command line (P16): spec, args, connect, output, safety, audit, agent, cmd, clitest
│   └── tui/                 # the application: app shell, Object Explorer, Details, Properties, query panels, dialogs
│       ├── sqledit/         # what makes a tuikit editor a PostgreSQL editor: highlighter, line states, Ctrl+Enter statement, indent, word rules
│       ├── sqlparse/        # completion scope: tokens, CTEs, aliases, clause state
│       ├── planview/        # EXPLAIN viewer control: graph, tree, JSON, text tabs
│       ├── dashboard/       # Activity Monitor dashboard layouts over a plain view model
│       ├── gate/            # may this connection be offered this action? privileges and role attributes; fails open
│       │
│       ├── app.go           # root App: wake queue (postAndWake, drainPending), status text, panel stack, quit — the plumbing P7.4's frame grows around
│       ├── emergency_save.go # unsaved query text to config.RecoveredDir on a UI-goroutine panic (EmergencySave) or SIGHUP/SIGTERM (SaveOnSignal)
│       ├── latest.go        # latest: alias of tuikit's loop.Latest, the latest-only load lifecycle
│       └── safego.go        # safego/safegoRepair/fanOut over tuikit's loop.Runner: a background panic becomes a log entry and a status message
└── docs/                    # PLAN, testing (lab), verification, ui-rules, db-rules, decisions, open-threads, cli; ico/, release/
```

`internal/tui` is a flat package: every file gets a row here when created
(`TestPackageMapListsEveryTUIFile`, `package_map_test.go`, enforces it).

`planview`, `sqlparse` and `dashboard` are leaves (tuikit + stdlib only, never
`tui`); `gate` imports `internal/db`, `pgmo` and `tuikit/controls`, never
`tui`.

## Common tasks

Adding a dialog, a Properties page, an Object Explorer node type, a menu or
toolbar item: as goSSMS (`~/go/gossms/ARCHITECTURE.md` § Common tasks), with
pgmo in place of gosmo. Rewritten here when the first instance of each lands.

## The mouseDragging idiom, postAndWake, latest

As goSSMS (§ The mouseDragging idiom, § Async result delivery: postAndWake,
§ Latest-only loads: latest) and tuikit's `ARCHITECTURE.md` § Mouse gestures.

## Developing against local pgmo and tuikit checkouts

The `dev-with-local-pgmo` skill and `CLAUDE.md` own this. `go.mod`'s
`replace github.com/radix29/pgmo => ../pgmo` and
`replace github.com/radix29/tuikit => ../tuikit` are **active** in
development; a clone without the siblings does not build. At release: tag and
push each library, bump its `require`, comment out its `replace`, build and
test clean, then tag pgms.

## Dependencies

Planned direct requires:

| Package | Purpose |
|---------|---------|
| [github.com/gdamore/tcell/v3](https://github.com/gdamore/tcell) | Terminal rendering, keyboard and mouse events |
| [github.com/radix29/pgmo](https://github.com/radix29/pgmo) | PostgreSQL management objects |
| [github.com/radix29/tuikit](https://github.com/radix29/tuikit) | Widgets, dialogs, layout, charts |
| [github.com/radix29/gokit](https://github.com/radix29/gokit) | Shared stdlib-only helpers extracted from goSSMS (D11): fileutil, textenc, textutil, export, JSON/XML formatting — created at P7 |
| [github.com/radix29/gotuipic](https://github.com/radix29/gotuipic) | Picture viewer for `bytea` cells and image files |
| [github.com/jackc/pgx/v5](https://github.com/jackc/pgx) | The driver pgmo connects through; `internal/query` uses `pgconn` for notices, command tags and cancel |
| [github.com/clipperhouse/displaywidth](https://github.com/clipperhouse/displaywidth) | Terminal column width outside tcell (the CLI) |
| [github.com/pkg/browser](https://github.com/pkg/browser) | Only if a browser sign-in flow returns (P16.2) |
