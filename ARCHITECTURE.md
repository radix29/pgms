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
│   └── amdemo/              # dev harness: Activity Monitor dashboards on mock data (not shipped); loadtest.sql, a psql load that moves every panel
├── packaging/linux/         # pgms.desktop + hicolor icons for archives, Homebrew and the .deb (P15)
├── scripts/                 # wintest.sh: run go on win10cli over ssh (P15)
├── internal/
│   ├── config/              # saved connections (JSON in the user config dir /pgms/), profiles, AES-256-GCM password store (pgms.key), libpq service/pgpass lookups (D7)
│   ├── db/                  # pgmo connection wrapper: config.Connection → pgmo.ConnectionOptions, per-role application_name, Custom Properties, the Connect preview, PasswordSource (D7); capability probe cached per connection over a keyed single-flight (flight.go)
│   ├── activity/            # Activity Monitor collection over pgmo's pg_stat_* readings: differencing, wait-event categories, 30-minute store, collectors
│   ├── query/               # script executor: a Session per query tab (pgmo OpenSession), statements sent one by one (extended protocol), result sets, notices, command tags, psql-worded errors, transaction state, cancel; Max fetch rows (stop reading, cancel the statement), a RowSink for Results To File, column kinds per type OID (cells stay the server's text)
│   ├── explain/             # parses EXPLAIN (FORMAT JSON) into an operator tree; derived figures and warnings; the plan as FORMAT TEXT; plan comparison. No TUI/DB deps
│   ├── dump/                # pg_dump / pg_restore / pg_dumpall runner: tool discovery, version check, temp PGPASSFILE (P10.3's pg_dump --schema-only; the rest P13; PLAN D12)
│   ├── maintenance/         # the Maintenance menu without a screen: VACUUM/ANALYZE/REINDEX/CLUSTER/REFRESH through pgmo's writes on a session of the run's own, its pg_stat_progress_* row (by PID) worded as one sentence, its notices kept
│   ├── scripting/           # Script As without a screen: per family, the verbs and their pgmo Scripter call; shared with the CLI
│   ├── sqltext/             # the one PostgreSQL lexer: tokens, statement splitter, StatementAt
│   ├── format/              # Format Document: the PostgreSQL SQL style; JSON and XML come from gokit
│   ├── version/             # pgms version metadata (ldflags → BuildInfo → "(devel)")
│   ├── cli/                 # the command line (P16): spec, args, connect, output, safety, audit, agent, cmd, clitest
│   └── tui/                 # the application: app shell, Object Explorer, Details, Properties, query panels, dialogs
│       ├── generate_scripts_dialog.go # Generate Scripts... on a database: General (engine pgMS or the local pg_dump --schema-only, privileges, query window or file) and Objects (scripting.ObjectGroups ticks); runs as a Background Task
│       ├── sqledit/         # what makes a tuikit editor a PostgreSQL editor: highlighter, line states, Ctrl+Enter statement, indent, word rules
│       ├── sqlparse/        # completion scope: tokens, cursor context, the query tree (CTEs, derived tables, aliases, set operations, DML targets), clause state
│       ├── planview/        # EXPLAIN viewer control: graph, tree, JSON, text tabs
│       ├── dashboard/       # Activity Monitor dashboard layouts over a plain view model
│       ├── gate/            # may this connection be offered this action? privileges and role attributes; fails open
│       │
│       ├── activity_monitor.go # Activity Monitor panel (Tools menu, toolbar 📈, a server's context menu, footer Monitor): tabs, the one collector feed (rate, Pause, Retry), its own RoleActivityMonitor connection, layout; showActivityMonitorFor
│       ├── activity_monitor_draw.go # its title, tab bar, toolbar and the dashboard canvas (cached by amCanvasKey, blitted through a viewport)
│       ├── activity_monitor_history.go # the store → dashboard.HistoryView: series per panel, KPIs, chart and wait colours
│       ├── activity_monitor_input.go # its keys (Tab, P, R, +/-, I/S, scrolling) and mouse (tabs, toolbar, scrollbars, pinning a chart column, the process grids)
│       ├── activity_monitor_locks.go # pg_locks and pg_stat_progress_* reads → the Locks and Progress grids' rows, each joined to its process; relations of other databases named (relNames)
│       ├── activity_monitor_processes.go # a pg_stat_activity read → the Processes and Blocking grids' rows (procRows): NULLs, ages on the server's clock, the blocking tree drawn
│       ├── activity_monitor_proctab.go # the Processes, Blocking, Locks and Progress tabs (amProcTab, gossms's Sessions/Block): read on show and R, Idle/System, Waiting Only and Auto Refresh switches, Cancel Query / Terminate Session gated on gate.SignalRights
│       ├── activity_monitor_sample.go # the newest sample → dashboard.SampleView: bars, top wait events, busiest databases
│       ├── activity_monitor_toolbar.go # its rate/Pause/Retry row (a process tab's switches), the title's Refresh, the first-load spinner, header()
│       ├── activity_monitor_tooltip.go # a History chart's pinned readout (charts.Pin): bucket times, follow, drop
│       ├── app.go           # root App: NewApp, Run (event loop, frame coalescing), buildUI, layoutAll, draw, wake queue (postAndWake, drainPending), quit, setStatus/logStatus
│       ├── app_connections.go # Object Explorer's connections: connectServer (background dial, cancel), rememberConnection, Disconnect, closeConnections; activeServerConn/connOrFirst; connectForActivityMonitor (the panel's own RoleActivityMonitor connection)
│       ├── app_dialogs.go   # dialogOf lazy slots: one accessor per dialog type, registered in App.modals on first use; setScreen, builtDialog
│       ├── app_explorer_data.go # the App's side of Object Explorer: loadChildren (background, latest, repair on panic), selection → status bar, database-privilege priming and Details, the node context menu, refreshSelected
│       ├── app_events.go    # handleKey/handleGlobalKey (app-wide bindings), handleMouse, routeRelease, gesture ownership, overlay snapshot
│       ├── app_focus.go     # explorer/panels focus, hiding and showing Object Explorer, Ctrl+Tab cycle, next/prev/jump panel
│       ├── app_panel_actions.go # File > Open (openPath: a query file decoded by its BOM, or a picture file by its bytes), `pgms file.sql` (OpenAtStartup, connected by the first connect)
│       ├── app_panel_close.go # closing a panel (Disposable, memory reclaim), Ctrl+W and requestQuit with their open-transaction and unsaved-text prompts
│       ├── app_query_actions.go # query panels from the App: New Query, connectForQueryPanel/dialQueryPanel (own RoleQuery connection + session), File > Save/Save As (writeQueryFile, the file's own encoding and line ends), the Query menu, toolbar buttons, confirmOpenTransaction
│       ├── app_saves.go     # config.json saves off the UI goroutine (saveConfig, one job at a time) and FlushSaves after the loop
│       ├── cell_value.go    # Show Value by column type OID: json/jsonb pretty-printed and xml in a highlighted value panel, a bytea picture in a PicturePanel, text sniffed by shape; setLanguage (format.Language → highlighter)
│       ├── clipboard.go     # Copy/Cut/Paste/Select All over the active target (dialog field or panel host), the text-field right-click menu
│       ├── completion_candidates.go # IntelliSense's popup rows: relations, schemas, routines, types, columns, references (pgsql.QuoteIdent on every insert), nameMatch, sortItems, softenExactMatches
│       ├── completion_inventory.go # IntelliSense's metadata: one pgmo.Catalog per identity and database (completionKey), loaded on first use (latest, repair on panic), indexed by schema and name, search_path lookups, the editors waiting on a load
│       ├── completion_keywords.go # IntelliSense's keyword lists per position: a statement's first word, after a FROM item, beside an expression's columns
│       ├── completion_provider.go # the SQL editor's completion provider (installCompletion): the cursor's statement and scope (sqlparse), then relations, columns, members, types or keywords by position
│       ├── completion_relations.go # resolving a statement's references to columns: relations through the search_path, CTEs ahead of tables, derived tables' and CTE bodies' select lists, functions' result columns, alias column lists
│       ├── connect_dialog.go # Connect to Server: fields, Service and SSL Mode choices, the editable Connection String tab (pgmo.ParseConnectionString), the attempt's spinner and cancel
│       ├── connect_dialog_draw.go # its layout (two panes or one by terminal width), tab bar, password hint, spinner
│       ├── connect_dialog_history.go # its History pane: saved connections, row labels, Delete and Profile...
│       ├── connect_dialog_input.go # its keys and mouse: focus ring, tabs, buttons, dropdown overlays, field gestures
│       ├── database_props.go # Database Properties: General (owner, encoding/locale, size), Options (ALLOW_CONNECTIONS, CONNECTION LIMIT, IS_TEMPLATE), Parameters, Privileges, Default Privileges (read-only), Comment
│       ├── detail_browser.go # Object Explorer Details: the always-present first panel (title bar, [⟳], grid), ShowNodeDetails, the per-node cache, Invalidate/Forget/PurgeConn, View > Object Explorer Details
│       ├── detail_browser_backfill.go # its slow columns: detailFill (Databases' per-row Size, Tables' one TableSizes read), runFill, backfillRows over fanOut
│       ├── detail_browser_charts.go # the chart strip under a database's record: SPACE BY KIND and ROWS bars, the pinned readout, the grid/strip split
│       ├── detail_browser_drill.go # its double-click: a row standing for a child selects it in the tree (DrillInto, waiting for the folder's load), childFolderRows
│       ├── detail_browser_group_schema.go # its Group by Schema views: a grouped folder's schemas counted, a group's objects narrowed from its folder's
│       ├── detail_browser_loaders.go # what it reads: fetchNodeDetails — the server's record, a folder's list and an object's record from the tree's own loaders re-run (an object's narrowed by its name, detailListing)
│       ├── detail_browser_module_definition.go # what the object view reads: a function's, procedure's, trigger's or event trigger's CREATE statement, an unreadable one's reason as SQL comments
│       ├── detail_browser_object_pane.go # its object view: objectDetailConfig per node type — a read-only SQL editor over the whole body in place of the grid, or a composite (a table's, view's, materialized view's): the grid as a folder selector beside the metrics or definition, over an embedded browser listing the selected folder (keys, Tab cycle, mouse, clipboard, unchanged-refresh state)
│       ├── detail_browser_ops.go # its write path: the grid menu's Delete over the selected rows (selectedRowObjects, one confirmation for a batch, a solo type withheld with a note, gated per row)
│       ├── detail_browser_rows.go # what it shows of each object: nodeDetail (a folder-list row, extra record rows) built by the tree loaders from their listing, detailColumns per folder
│       ├── detail_browser_runs.go # its fetch lifecycle: detailRuns (latest-only, pending per node), fetch dispatch, panicRepair, the cache write, a filled view's stages (postPartial, cacheOnly)
│       ├── detail_browser_sort.go # its column sort: header click, the cell menu's Sort items, kept per node across reloads
│       ├── detail_browser_table_summary.go # what the composite Table Details shows beside its folders: owner, column count, partitioning, estimated live and dead rows, sizes, last vacuum and analyze
│       ├── detail_browser_view_summary.go # what the composite View Details shows above its folders: a view's or materialized view's CREATE statement alone (pgmo ScriptViewDefinition)
│       ├── dialog_common.go # what the hand-rolled (FieldRing) dialogs share: the focusable alias
│       ├── dialog_stack.go  # Dialog: alias of tuikit's dialogs.Dialog, the shape App.modals holds
│       ├── emergency_save.go # unsaved query text to config.RecoveredDir on a UI-goroutine panic (EmergencySave) or SIGHUP/SIGTERM (SaveOnSignal)
│       ├── explorer_drag.go # the node drag toward a query editor: isDraggableNode, explorerDragText (D14 quoting, schema objects qualified), dropExplorerNode (inserts at the drop point in the query editor), the ghost
│       ├── extension_props.go # Extension Properties: General (SET SCHEMA when relocatable, UPDATE TO a reachable version), Members (read-only), Comment
│       ├── explorer_filter.go # the folder filter's model: filterProps per folder type, nodeFilter → pgmo.ObjectFilter (objectFilter, server-side only), savedFilters by IdentityKey/database/type, applyNodeFilter
│       ├── explorer_group_schema.go # Group by Schema (Alt+G, View menu, the explorer's title button): a grouped folder's flat list re-parented under one NodeSchemaGroup per schema, in place, no query; listingParent
│       ├── explorer_loaders.go # childLoaders: NodeType → loader registry, fetchChildren, loaderCtx (node/folder builders, DatabaseRef), listChildren, errExplorerNode
│       ├── explorer_new_menu.go # a folder's New <object>... item (P8.7b): newObjectEntries (folder type → dialog, the gate's rights; a Sequences schema group too), showNewObject re-asking the gate
│       ├── explorer_object_actions.go # the Delete, Rename and Move to Schema flows: confirm (typed for a database, CASCADE unticked), Script (pgmo.WithScript), run behind the progress dialog, reload the listing folder, the selection following a rename/move
│       ├── explorer_object_menu.go # the Rename / Move to Schema / Delete menu group: objectWithheld (system, extension member, template, the connected database or role), objectGate (the gate's target and right groups per action), objectDataName
│       ├── explorer_object_ops.go # objectOps: per node type, the noun, pgmo's Drop/Rename/SetSchema, the CASCADE checkbox, warnings, typed/solo
│       ├── explorer_objects.go # a database's folders and their loaders: one schema.name list per family, its System folder first (pgmo's ObjectFilter.System), extension members marked
│       ├── explorer_relations.go # a table's, view's, materialized view's and foreign table's folders (Columns, Constraints, Indexes, Triggers, Policies, Partitions, Rules, Statistics) and their loaders
│       ├── explorer_server.go # cluster-scope loaders: server folders, Databases (Template Databases first), Roles (Login/Group/System), Tablespaces, Settings
│       ├── format_document.go # Edit > Format Document (Alt+Shift+F): the selection's lines or the whole text through internal/format, a selection guarded in the whole document, large texts off the UI goroutine (formatRun, abandonStaleFormat)
│       ├── filter_dialog.go # Filter Settings: a Name (and Schema) row per filterable property, operator dropdown and value field, a value refused when it folds to no name
│       ├── index_props.go   # Index Properties (a table's or materialized view's index): General (method, key, uniqueness, predicate, its CREATE INDEX read-only), Storage (tablespace, ALTER INDEX … SET (…)), Comment; definitionRow
│       ├── help_dialog.go   # F1 help: the keyboard and mouse reference (helpLines) in a tuikit TextDialog
│       ├── latest.go        # latest: alias of tuikit's loop.Latest, the latest-only load lifecycle
│       ├── log_viewer.go    # Server Log viewer (P11.6, gossms's Log File Viewer): one panel per connection over pgmo's server log — state (format, selected files, follow tail), construction, layout
│       ├── log_viewer_draw.go # its toolbar, grid and details pane (the entry's every field and text)
│       ├── log_viewer_files.go # its Format and File selectors, the merge checklist, Export; Tools > Server Log and the server menu's entry (showLogViewerFor)
│       ├── log_viewer_input.go # its keys (F5, F for Follow, Tab, Alt+↑/↓), mouse gestures, clipboard
│       ├── log_viewer_load.go # its read (ServerLog, LogFiles, each file's last 16 MB through LogParser), Follow's step (new bytes, truncation, rotation), Rotate (pg_rotate_logfile)
│       ├── log_viewer_rows.go # its grid columns (optional ones by what the entries carry), the filter, the summary line, the sort
│       ├── log_viewer_toolbar.go # its toolbar cells, Rotate's gate (ServerLog.CanRotate), the selectors' labels
│       ├── maintenance.go   # Object Explorer's Maintenance cascade (database, table, materialized view, index): verbs, gate (owner, database owner, MAINTAIN/pg_maintain on 17+), confirmation with Script, the run behind the progress dialog, server notices shown after
│       ├── menu.go          # the menu bar (buildMenus), Edit's Undo/Redo, About pgMS
│       ├── new_database_dialog.go # New Database: General (name, owner, template, tablespace, strategy, encoding and locale), Options (connections, Is template) — one CREATE DATABASE — Privileges, Comment
│       ├── new_extension_dialog.go # New Extension: an extension the database has not installed, its version, schema and CASCADE (the control file's facts shown), Comment; an untrusted one refused to a non-superuser
│       ├── new_in_schema.go # what the P8.7c New dialogs for an object in a schema share: the prefetch (schemas, pgmo UsedNames, roles), the Name/Schema rows and their check (taken per namespace, CREATE on the schema), typed name lists (SplitIdentifiers), relFolderDialog for a relation's folder
│       ├── new_index_dialog.go # New Index (a table's or materialized view's Indexes): General (name or the server's, method, UNIQUE, NULLS NOT DISTINCT, CONCURRENTLY, INCLUDE, WHERE), Columns (keys or (expressions), order, nulls, opclass, collation), Storage — one CREATE INDEX — Comment; readRelation, shared with Trigger and Policy
│       ├── new_object_dialog.go # newObjectDialog[P]: the shell every New dialog is built on — one prefetch building every page, OK/Apply/Script Changes running each page's apply in order, a half-done create reported (createFailed); dbFolderDialog for a database's folder
│       ├── new_object_lists.go # itemList: the list page of the P8.7c New dialogs (columns, keys, arguments, labels, attributes, checks) — a ListEditor over new items, detail rows locked with none selected, Move Up/Down where order is the object's
│       ├── new_object_pages.go # what the New dialogs share: the typed name (FoldIdent, 63 bytes, taken), the Owner picker, the Privileges and Comment pages run after the CREATE
│       ├── new_policy_dialog.go # New Policy (a table's Policies): name, permissive/restrictive, command, roles, USING/WITH CHECK checked per command, the table's row level security shown — one CREATE POLICY — Comment
│       ├── new_role_dialog.go # New Role: General (attributes gated per right, password, expiry), Member Of (IN ROLE, gated), Members (ROLE / ADMIN) — one CREATE ROLE — Comment
│       ├── new_routine_dialog.go # New Function / New Procedure: General (name, schema, language — USAGE from its ACL, an untrusted one a superuser's — a function's result), Arguments (modes, types, defaults, ordered), Definition (the body, dollar-quoted), a function's Options, Parameters (SET clauses into the CREATE) — one CREATE — Privileges, Comment
│       ├── new_schema_dialog.go # New Schema: General (name, AUTHORIZATION owner), Privileges, Comment
│       ├── new_sequence_dialog.go # New Sequence: General (name, schema — refused without CREATE on it — UNLOGGED, every CREATE SEQUENCE option, bounds checked as the server works them out), Privileges, Comment
│       ├── new_table_dialog.go # New Table: General (name, schema, UNLOGGED, PARTITION BY), Columns (type, NOT NULL, default/identity/generated, Primary key ticks), Constraints (PK, UNIQUE, CHECK, FK, EXCLUDE; rows locked by kind), Storage (tablespace, WITH) — one CREATE TABLE — Privileges, Comment
│       ├── new_tablespace_dialog.go # New Tablespace: General (name, owner, location), Options (the four planner/I/O parameters), Privileges, Comment
│       ├── new_trigger_dialog.go # New Trigger (a table's, view's or foreign table's Triggers: timing, events, UPDATE OF, row/statement, WHEN, a function returning trigger and its arguments, constraint trigger, transition tables; TRIGGER on the relation from its ACL) and New Event Trigger (event by version, tags, a function returning event_trigger) — one CREATE — Comment
│       ├── new_type_dialog.go # New Type ▸ Enum (labels, ordered) / Composite (attributes) / Range (subtype and its options), and New Domain (base type, collation, default, NOT NULL, CHECKs) — one CREATE — Privileges, Comment
│       ├── new_view_dialog.go # New View (columns, check option, security barrier/invoker, the query) and New Materialized View (columns, WITH NO DATA, the query, Storage) — one CREATE — Privileges, Comment
│       ├── object_explorer.go # Object Explorer pane: explorerNode, the TreeView driven by a controls.TreeModel (rows, Reload, SetChildren, selection survival by nodeKey), roots per connection, node paths
│       ├── options_dialog.go # Tools > Options (icons, color theme, cell/text lengths, indent, fetch rows, IntelliSense, export) and applyColorTheme
│       ├── panel_title.go   # a monitor panel's title bar: the server and refresh time (dashboard.DrawMonitorHeader), the [⟳] button and its tint; connectionHeader
│       ├── prop_apply.go    # the Properties OK/Apply/Script Changes pipeline: dirty pages' applies in order, pgmo's statement observer telling which reached the server (those reload), Details staleness; ScriptDialog (the script, copied to the clipboard, until P9's query window)
│       ├── prop_comment.go  # the Comment page every sheet shows (COMMENT ON; clearing removes it)
│       ├── prop_dialog.go   # PropDialog: the Properties dialog over tuikit's propsheet.PropertySheet — propPage, show, page loads (latest per page, repair on panic), requireConn
│       ├── prop_grid_helpers.go # helpers Properties pages share: redrawGrid/resetGrid, autoAlignFormGrids, the Owner picker's stand-in
│       ├── prop_parameters.go # the Parameters list editor: ALTER DATABASE/ROLE … SET defaults (a role's per-database ones under a Database column), a routine's SET clauses, a relation's or index's storage parameters (literal values, under a Storage page's lead rows)
│       ├── prop_privileges.go # the Privileges page: grantees (PUBLIC, every role) over the privileges a securable kind accepts, cells cycling Grant / Grant With Grant / (none), one GRANT or REVOKE per change kind and grantee
│       ├── picture_panel.go # PicturePanel: a bytea cell's picture (\x… hex) decoded off the UI goroutine and rendered by gotuipic, zoom, tone, sextant/ASCII, sniffPictureHex
│       ├── picture_panel_draw.go # the picture panel's toolbar facts and the art, centred or scrolled
│       ├── picture_panel_input.go # the picture panel's toolbar, keys, mouse and Save As (the original bytes)
│       ├── profile_dialog.go # names a saved connection for the command line and sets its operation ceiling (Connect's Profile...)
│       ├── plan_panel.go    # PlanPanel: a top-level window over one planview.PlanView (Top Queries' Show Plan), openPlanPanel
│       ├── progress_job.go  # runWithProgress: a menu-driven write behind tuikit's progress dialog (Cancel, the reveal delay, serverWriteTimeout)
│       ├── query_panel.go   # QueryPanel (P9.4): editor over results behind a splitter, its connection/session/transaction-state fields, Results To Grid/Text/File mode, Dirty/Text, layout, focus
│       ├── query_panel_draw.go # the connection bar (server | user (pid) | database | transaction state), the results status line and its Max fetch rows alert
│       ├── query_panel_exec.go # Execute/Execute Selection on the session in the background, Cancel (cancel request), Reconnect, Close, endTransaction, setResult
│       ├── query_panel_input.go # keys (F5, Ctrl+Enter, Ctrl+R, Ctrl+PgUp/PgDn, splitter) and mouse routing with drag zones
│       ├── query_panel_export.go # Results To File (the destination asked first, rows streamed to CSV through a temp file committed only by a clean run) and Export Results (the set on screen, in the order shown, to CSV/TSV/JSON/XML; gokit export, kinds by type OID)
│       ├── query_panel_session.go # the session settings toolbar under the connection bar (P9.8): Database picker (a new connection — no USE; Use Database on a database node, the active window's database emphasised), search_path and statement_timeout (set_config, set again on the next session), Autocommit off (psql's); the Query menu's items for them
│       ├── query_panel_sort.go # the results grid's column sort: header click / cell menu, by type OID (integers, floats, numeric exactly, timestamptz by instant, NULL last), display-only permutation, large sets off the UI goroutine
│       ├── query_panel_tabs.go # result tabs: a grid (or text) per set, Messages (error lines coloured, Enter/double-click goes to the error's line), alignment by column kind
│       ├── query_panel_text.go # Results To Text: a set in psql's aligned format (centred headers, numbers right, "+" continuations, "(n rows)"), large sets formatted off the UI goroutine
│       ├── role_membership.go # Role Properties' Member Of and Members pages: a toggle grid of Granted/Admin (+ Inherit/Set on 16+) per other role, one GRANT or REVOKE per change
│       ├── role_props.go    # Role Properties: General (attributes, connection limit, password and its expiry), the membership pages, Parameters, Comment
│       ├── routine_props.go # Function and Procedure Properties: General (owner; a procedure's SECURITY DEFINER), a function's Options (ALTER FUNCTION's attributes), Parameters (SET clauses), Definition (read-only), Privileges (EXECUTE), Comment; the overload found by argument types (routineKey)
│       ├── safego.go        # safego/safegoRepair/fanOut over tuikit's loop.Runner: a background panic becomes a log entry and a status message
│       ├── schema_props.go  # Schema Properties: General (owner), Privileges, Default Privileges (read-only), Comment; Properties... on the context menu (propertiesAction, app_explorer_data.go)
│       ├── scripting.go     # Object Explorer's Script <Noun> as ▸ verb ▸ New Query Editor Window / File... / Clipboard cascade: node type → internal/scripting family, generated off the UI goroutine
│       ├── sequence_props.go # Sequence Properties: General (owner, every ALTER SEQUENCE option, Restart with, bounds following AS), Privileges, Comment
│       ├── server_settings_props.go # Server Settings (the Settings folder's and each setting's Properties): Settings (pg_settings filtered, the selected one's details, ALTER SYSTEM SET/RESET then pg_reload_conf), Configuration Files (pg_file_settings, read-only)
│       ├── table_props.go   # Table Properties: General (owner, row-level security), Columns and Constraints (read-only grid + detail), Storage (size, tablespace, storage parameters; storageForm, shared), Privileges, Comment
│       ├── tasks.go # the Background Tasks registry over tuikit's loop.Tasks: wiring, the status bar's "N tasks running", each finish's wording
│       ├── tasks_dialog.go # Tools > Background Tasks: every task, running or finished, and Cancel Task
│       ├── text_encoding.go # decodeTextFile/encodeTextFile: a query file's bytes ↔ editor text by its BOM and line ends (gokit textenc)
│       ├── tablespace_props.go # Tablespace Properties: General (owner, location, size), Options (the four planner/I/O parameters), Privileges, Comment
│       ├── status_history_dialog.go # every status message this session, newest first (click the status line)
│       ├── status_menu.go   # the footer's ten numbered buttons (Midnight Commander's function-key bar): the focused pane's actions, Alt+1..9/Alt+0, More
│       ├── top_queries_panel.go # Top Queries (P11.5, gossms's Query Store panel): pg_stat_statements through one database — the orders, state, layout, the chart
│       ├── top_queries_panel_actions.go # its Show Plan (EXPLAIN of the normalised text, generic on 16+, as JSON), Open in Query Window, Reset Statement/All
│       ├── top_queries_panel_input.go # its keys, mouse gestures, clipboard; Tools > Top Queries and the context menus' entry (showTopQueriesFor)
│       ├── top_queries_panel_load.go # its read (StatStatements + Top), the summary line, the details pane's counters
│       ├── top_queries_panel_toolbar.go # its selector and action rows: labels, gates and reasons, the selectors' menus
│       ├── tree_node.go     # NodeType (the tree's node kinds), nodeData (the PostgreSQL payload of a node), nodeKey
│       ├── tree_node_icons.go # nodeIcon: a node's glyph per icon style, folder open/closed, dimmed
│       ├── tree_node_kinds.go # nodeKinds: one row per NodeType (folder/object/expandable, display name, glyphs)
│       ├── view_props.go    # View Properties (General: owner, check option, security_barrier/invoker; Definition; Columns; Privileges; Comment) and Materialized View Properties (General, Definition, Columns, Storage, Privileges, Comment)
│       └── viewer_panel.go  # viewerPanel (gossms's): a toolbar row over a grid and a details pane either side of a splitter — the Server Log viewer's shell
└── docs/                    # PLAN, testing (lab), verification, ui-rules, db-rules, decisions, open-threads, cli; ico/, release/
```

`internal/tui` is a flat package: every file gets a row here when created
(`TestPackageMapListsEveryTUIFile`, `package_map_test.go`, enforces it).

`planview`, `sqlparse` and `dashboard` are leaves (tuikit, gokit + stdlib
only, never `tui`; `planview` also `internal/explain`); `gate` imports `internal/db`, `pgmo` and `tuikit/controls`, never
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
| [github.com/radix29/gokit](https://github.com/radix29/gokit) | Shared stdlib-only helpers extracted from goSSMS (D11): fileutil (OpenLog included), secret (pgms.key and password sealing), textenc, textutil, export, JSON/XML formatting — created at P7 |
| [github.com/radix29/gotuipic](https://github.com/radix29/gotuipic) | Picture viewer for `bytea` cells and image files |
| [github.com/jackc/pgx/v5](https://github.com/jackc/pgx) | The driver pgmo connects through; `internal/query` uses `pgconn` for notices, command tags and cancel |
| [github.com/clipperhouse/displaywidth](https://github.com/clipperhouse/displaywidth) | Terminal column width outside tcell (the CLI) |
| [github.com/pkg/browser](https://github.com/pkg/browser) | Only if a browser sign-in flow returns (P16.2) |
