# Plan: pgmo and pgms

The one plan for both PostgreSQL projects:

- **pgmo** (`~/go/pgmo`, `github.com/radix29/pgmo`): the management-object
  library, PostgreSQL's counterpart of **gosmo**.
- **pgms** (`~/go/pgms`, `github.com/radix29/pgms`): the terminal management
  tool, PostgreSQL's counterpart of **goSSMS**. Display name **pgMS**.

Both look, feel and behave like their SQL Server siblings, adapted to
PostgreSQL's object model, catalogs and features. Structure, UX, keybindings,
conventions and test approach carry over; nothing SQL Server-specific does.

`pgmo/docs/PLAN.md` points here. This file is the only plan; update it in place.

**How to use it.** Phases → steps → substeps, each a checkbox. Every phase
names its owner (**[pgmo]**, **[pgms]** or **[both]**), what it depends on, and
an exit criterion. Tick a box when its work is merged *and verified* (pgms
`docs/verification.md`). Reorder or split freely; keep the IDs stable so
commits and `docs/open-threads.md` can cite them (`P4.3`).

---

## Contents

1. [Settled decisions](#settled-decisions)
2. [Upstream baseline](#upstream-baseline)
3. [Feature-parity analysis](#feature-parity-analysis)
4. [Phase overview and dependencies](#phase-overview-and-dependencies)
5. [Phases](#phases) — P0 to P16
6. [tuikit changes (awaiting approval)](#tuikit-changes-awaiting-approval)
7. [Lab gaps](#lab-gaps)
8. [Open questions](#open-questions)
9. [Upstream sync log](#upstream-sync-log)

---

## Settled decisions

Decided with the author on 2026-11-20. Changing one is a plan change: record it
here and in pgms `docs/decisions.md`.

| # | Decision | Choice | Why |
|---|---|---|---|
| D1 | Driver | **pgx v5, native** (`pgxpool` + `pgconn`), not `database/sql` | COPY, notices interleaved with results, per-statement cancel, `LISTEN/NOTIFY`, OIDs and typed decoding. pgmo exposes its own narrow connection interface instead of `*sql.DB`, which is also what `pgmotest` fakes. |
| D2 | Minimum server | **PostgreSQL 15** | The oldest lab cluster: every version gate is live-testable. PG 14 reaches EOL on 2026-11-12. |
| D3 | Module layout | Separate modules, **active `replace => ../pgmo` and `replace => ../tuikit`** in pgms `go.mod` during development, commented out to tag | gossms's workflow and skill, unchanged. No `go.work` (both repos ignore it). |
| D4 | v1 scope beyond the core | **EXPLAIN plan viewer**, **backup/restore through `pg_dump`/`pg_restore`**, **read-only replication view and pg_cron jobs** | The command-line mode is post-v1 (P16). |
| D5 | Naming | Binary `pgms`; display name `pgMS`; config `~/.config/pgms/config.json` (`%APPDATA%\pgms`); `application_name` `pgMS`, `pgMS - Query`, `pgMS - Activity Monitor`; library package `pgmo`, its stdlib-only text layer `pgmo/pgsql`, its test kit `pgmotest` | Mirrors goSSMS / gosmo / `tsql` / `gosmotest`. |
| D6 | Sibling reuse | **tuikit** (UI), **gotuipic** (picture viewer for `bytea` cells), **homebrew-tap + apt repo** for distribution | No Discord docs for now. |
| D7 | libpq files | pgms honours **`~/.pgpass` and `~/.pg_service.conf`** (service name in the Connect dialog; password falls back to `.pgpass` when none is saved) **plus** its own AES-256-GCM store, as goSSMS | Matches the lab setup (`docs/testing.md`) and every PostgreSQL user's habits. |
| D8 | Docs set | Mirror gossms (root + `docs/`), and gosmo for pgmo | `docs/testing.md` is kept as the lab connectivity doc; goSSMS's "how to verify" content goes to `docs/verification.md`. |
| D9 | Licences | pgmo **MIT** (as gosmo), pgms **GPL-3.0-or-later** (as gossms) | Already the `LICENSE` files in each repo. |
| D10 | Lab clusters (Q1) | **Reconfigure all four**: preload `pg_stat_statements` and `pg_cron`, install `postgresql-NN-cron`, `wal_level = logical`, `cron.database_name = 'radu'`, `cron.use_background_workers = on` | Every phase live-testable. Done 2026-11-20. |
| D11 | Shared non-TUI helpers (Q2) | **New module `github.com/radix29/gokit`** (`~/go/gokit`), created at P7 by extracting `fileutil`, `textenc`, `textutil`, `export` and `format`'s JSON/XML formatters from gossms at that commit | pgms imports it; gossms switches over later in its own change, with the author's approval. |
| D12 | `pg_dump` runner (Q3) | pgms `internal/dump` | pgmo stays a pure SQL library. |
| D13 | Object Explorer (Q4) | One server node; each database expands on its own lazily opened pool (capped, LRU) | SSMS parity. |
| D14 | Quoting in generated text (Q5) | Quote only when needed (`quote_ident` rule) | What `pg_dump` and PostgreSQL users write. |
| D15 | Keybindings (Q6) | Identical to goSSMS; PostgreSQL-only actions on free keys only | goSSMS's F1 help is the reference. |
| D16 | Logo (Q7) | Text placeholder until v0.1.0 | Icon needed only for packaging (P15.2.4). |

---

## Upstream baseline

pgmo and pgms are modelled on these commits. Module paths and locations were
read from the siblings' `go.mod` files: gossms requires
`github.com/radix29/gosmo` and `github.com/radix29/tuikit` with active
`replace … => ../gosmo` and `replace … => ../tuikit`; there is no `go.work`
anywhere under `~/go`. **"gotuikit" is `github.com/radix29/tuikit` at
`~/go/tuikit`** — there is no repo named `gotuikit`.

| Repo | Module | Path | Baseline commit | Commit date | Nearest tag |
|---|---|---|---|---|---|
| gosmo | `github.com/radix29/gosmo` | `~/go/gosmo` | `23435669672e118c75f485d207077fa87e1337c0` | 2026-11-19 10:21:58 +01:00 | `v0.3.0-10-g2343566` (v0.4.0 unreleased) |
| gossms | `github.com/radix29/gossms` | `~/go/gossms` | `ffa8e8b6afc7302fc8e82ca8596cf911392cfe96` | 2026-11-20 21:59:43 +01:00 | `v0.2.1-57-gffa8e8b` |
| tuikit | `github.com/radix29/tuikit` | `~/go/tuikit` | `54225788557f4bb439c0f8a5e72f4888e605d0f7` | 2026-11-20 21:59:37 +01:00 | `v0.0.3-35-g5422578` |
| gotuipic | `github.com/radix29/gotuipic` | `~/go/gotuipic` | `3408a60c547d48cf439943f4b78b048d2830ffe2` | 2026-11-10 20:32:04 +01:00 | (gossms requires v0.0.2) |

Working-tree state at baseline (not part of the baseline, but watch for it):
gossms had an untracked `docs/tuikit-reuse-plan-round-13.md`; tuikit had
uncommitted edits to `layout/splitter.go` and its test (the
`NewStackSplitter` preset, round-13 item 1 — see [T1](#tuikit-changes-awaiting-approval)).
By the end of P0 (same day) work on round-13 items 1–2 was under way in both
working trees, outside this task: tuikit had new `charts/pin.go` and edits to
`charts/readout.go`, and gossms had edits adopting them in its Activity
Monitor and panel files. T1/T2 may land upstream before pgMS needs them; the
first upstream check will show it.

Toolchain at baseline: Go 1.27 (siblings' `go` directive 1.27.4; local
`go1.27.3`), tcell v3.6.0, displaywidth v0.11.0.

### Checking upstream for changes to port

Run periodically, and before each pgmo/pgms release:

```bash
cd ~/go
git -C gosmo  fetch -q && git -C gosmo  log --oneline --no-merges 23435669672e..origin/main
git -C gossms fetch -q && git -C gossms log --oneline --no-merges ffa8e8b6afc7..origin/main
git -C tuikit fetch -q && git -C tuikit log --oneline --no-merges 54225788557f..origin/main
git -C gotuipic fetch -q && git -C gotuipic log --oneline --no-merges 3408a60c547d..origin/main
# detail for one commit, excluding tests and SQL Server-only files:
git -C gosmo show --stat <sha>
```

1. For each commit, decide: **port** (a fix or feature whose idea applies to
   PostgreSQL — a UI bug, a convention, a test technique), **n/a** (SQL
   Server-only), or **already** (pgmo/pgms has it).
2. Port with a commit message citing the upstream sha (`port gossms ffa8e8b: …`).
3. tuikit and gotuipic are *dependencies*, not references: a new tag there is a
   `go.mod` bump (P15), not a port — but read their commits for behaviour
   changes pgms must follow.
4. Record the review in [Upstream sync log](#upstream-sync-log), then move the
   baseline row (here **and** in both `CLAUDE.md` files) to the reviewed commit.

---

## Feature-parity analysis

Disposition of every gosmo/goSSMS feature family:

- **reuse** — carries over as is (UI mechanics, conventions, infrastructure).
- **adapt** — same feature, PostgreSQL catalogs and syntax.
- **replace** — the SQL Server feature has no counterpart; a PostgreSQL
  equivalent takes its place.
- **drop** — no meaningful equivalent; recorded in pgms `docs/decisions.md`.

"Phase" is where the work lands. "v1" = in the first release.

### Connection and server

| gosmo / goSSMS | PostgreSQL | Disposition | Phase |
|---|---|---|---|
| `Connect`, `ConnectionOptions`, pool | `pgxpool`, `ConnectionOptions` (host, port, dbname, user, sslmode, …) | adapt | P2 |
| `NewServer(ctx, *sql.DB)` | `NewServer(ctx, Pool)` over pgmo's own pool interface | adapt | P2 |
| SQL login auth | password / SCRAM-SHA-256 / md5 (driver-negotiated) | adapt | P2 |
| Windows / Kerberos | GSSAPI (pgx needs a registered provider) | drop v1 | — |
| 13 Entra ID flows, `EntraCache` | Entra / AWS IAM token as password (managed PostgreSQL) | replace, post-v1 | P16 |
| Encrypt / TrustServerCertificate / Strict | `sslmode` (disable…verify-full), `sslrootcert`, client certs | adapt | P2 |
| Named instance, SQL Browser | — | drop | — |
| Custom properties, Connection String tab | libpq keyword/value and URI (`postgres://`) | adapt | P2, P7 |
| — | `~/.pgpass`, `~/.pg_service.conf`, `PG*` env vars | new | P2, P7 |
| Application name per role | `application_name` per role (`pgMS - Query`) | reuse | P2 |
| Retry of reads (`withRetry`), write never retried | same rule; pgx errors classified by SQLSTATE | adapt | P2 |
| `ServerInfo`, version, edition | `server_version_num`, `version()`, `pg_settings`, `pg_is_in_recovery()`, managed-service detection | adapt | P3 |
| Azure MI / Fabric DW branches | managed PostgreSQL (RDS, Azure Flexible, Cloud SQL): detect, no superuser | replace, post-v1 | P16 |
| `sp_configure` (`Configurations`, `ApplyConfiguration`) | `pg_settings`, `ALTER SYSTEM`, `pg_reload_conf()`, pending-restart flag | adapt | P4, P8 |
| Trace flags | — | drop | — |
| Error log, Log File Viewer | server log via `pg_ls_logdir()` + `pg_read_file()` (superuser / `pg_monitor`) | adapt | P6, P11 |
| Server filesystem, volumes | `pg_ls_dir` family (superuser only) | drop v1 | — |
| Server triggers (DDL) | **event triggers** | replace | P4 |
| Linked servers | `postgres_fdw` / `dblink` servers | replace (see FDW) | P4 |
| Endpoints, mirroring | — | drop | — |
| Database Mail | — | drop | — |
| Resource Governor | per-role / per-database `SET` defaults (`ALTER ROLE … SET`) | replace (as role/database settings) | P4 |
| Server-side `InTransaction` | same, and PostgreSQL DDL is transactional | reuse | P2 |

### Security

| gosmo / goSSMS | PostgreSQL | Disposition | Phase |
|---|---|---|---|
| Logins, server roles | **roles** (cluster-wide; `LOGIN` attribute, `pg_*` predefined roles) | replace | P4 |
| Users, database roles, application roles | roles + `CONNECT`/privileges per database; no per-database users | replace (merged into roles) | P4 |
| Schemas | schemas (owner, `search_path`) | adapt | P4 |
| Permissions, `ApplyPermission`, effective permissions | `GRANT`/`REVOKE` on every object kind, `aclexplode`, `has_*_privilege`, `ALTER DEFAULT PRIVILEGES` | adapt | P4, P5 |
| Column permissions | column privileges | adapt | P4 |
| — | **row-level security policies** | new | P4 |
| Capability probe + permission gate (`gate`) | role attributes (`rolsuper`, `rolcreatedb`, `rolcreaterole`), `pg_has_role`, `has_*_privilege`, predefined roles (`pg_monitor`, `pg_read_all_stats`, `pg_signal_backend`) | adapt | P2, P8 |
| Credentials (server/database scoped) | FDW **user mappings** | replace | P4 |
| Certificates, asymmetric/symmetric keys, master key | — (pgcrypto is functions, not objects) | drop | — |
| Always Encrypted, TDE | — | drop | — |
| Audits, audit specifications | `pgaudit` (not available in the lab) | drop v1 | — |
| Security scripting (`ScriptDatabaseSecurity`) | roles + grants + default privileges script | adapt | P5 |

### Database and storage

| gosmo / goSSMS | PostgreSQL | Disposition | Phase |
|---|---|---|---|
| Databases list, state, create/drop/rename | `pg_database` (`datallowconn`, `datistemplate`, `datconnlimit`), `CREATE/DROP/ALTER DATABASE` (`WITH (FORCE)` on drop) | adapt | P4 |
| Database options (`ALTER DATABASE SET`) | database-level `SET` defaults, owner, connection limit, template flag, tablespace | adapt | P4 |
| Scoped configurations | `ALTER DATABASE … SET`, `ALTER ROLE … IN DATABASE … SET` (`pg_db_role_setting`) | replace | P4 |
| Files, filegroups | **tablespaces** | replace | P4 |
| Space reports, `sp_spaceused`, table sizes | `pg_database_size`, `pg_total_relation_size`, `pg_indexes_size`, TOAST | adapt | P4, P6 |
| Log space, VLFs | WAL: `pg_current_wal_lsn`, `pg_ls_waldir`, `pg_stat_wal` | replace | P6 |
| Shrink | `VACUUM FULL` (per table) | replace | P6 |
| `CHECKDB` | `amcheck` (`bt_index_check`, `verify_heapam`) when installed | replace | P6 |
| Detach/attach, snapshots | — | drop | — |
| Change tracking | — (logical decoding is the analogue; out of scope) | drop | — |
| Extended properties | `COMMENT ON` | replace | P4, P5 |
| Collations | collation objects (libc / ICU), database `datlocprovider` | adapt | P4 |
| Compatibility level | — | drop | — |
| Recovery model | — (`wal_level` is cluster-wide) | drop | — |
| — | **extensions** (`pg_extension`, `pg_available_extensions`, create/update/drop) | new | P4 |

### Objects

| gosmo / goSSMS | PostgreSQL | Disposition | Phase |
|---|---|---|---|
| Tables, columns, defaults, identity, computed | tables, columns, defaults, `GENERATED … AS IDENTITY`, generated columns (stored; virtual in 18) | adapt | P4 |
| System tables | `pg_catalog` / `information_schema` (hidden by default, as SSMS's System folders) | adapt | P8 |
| Temporal, memory-optimized, FileTable, graph, ledger tables | — | drop | — |
| External tables | **foreign tables** | replace | P4 |
| — | **unlogged tables**, inheritance | new | P4 |
| Partitions, partition functions/schemes | declarative partitioning (`PARTITION BY`, `ATTACH/DETACH PARTITION`) | replace | P4 |
| Indexes (clustered, nonclustered, columnstore, XML, spatial, filtered) | B-tree, hash, GiST, SP-GiST, GIN, BRIN; partial, expression, `INCLUDE`; `CLUSTER` | adapt | P4 |
| Keys, check/unique/FK constraints | same, plus exclusion constraints, `DEFERRABLE`, `NOT VALID` | adapt | P4 |
| Statistics, `UPDATE STATISTICS` | `pg_stats`, extended statistics (`CREATE STATISTICS`), `ANALYZE` | adapt | P4, P6 |
| Index fragmentation | `pgstattuple` / `pgstatindex` (extension), bloat estimate | replace | P6 |
| Views | views, **materialized views** (`REFRESH`) | adapt | P4 |
| Stored procedures | procedures (`CREATE PROCEDURE`, 11+) | adapt | P4 |
| Functions (scalar, TVF) | functions (any language, `RETURNS TABLE`/`SETOF`), **identity is the signature** (overloads) | adapt | P4 |
| — | aggregates, window functions, operators, casts | new (read + script) | P4 |
| DML triggers | triggers + trigger functions | adapt | P4 |
| Database DDL triggers | **event triggers** (database-wide) | replace | P4 |
| Sequences | sequences | reuse | P4 |
| Synonyms | — | drop | — |
| User-defined data types, table types | **domains, enums, composite, range/multirange types** | replace | P4 |
| Rules, defaults (legacy objects) | `pg_rewrite` rules (read-only, shown on their table) | replace (read-only) | P4 |
| XML schema collections | — | drop | — |
| CLR assemblies | **procedural languages** (`pg_language`), extensions | replace | P4 |
| Plan guides | — | drop | — |
| External data sources, file formats, libraries | **foreign data wrappers, foreign servers, user mappings** | replace | P4 |
| Service Broker | `LISTEN`/`NOTIFY` (no catalog objects) | drop v1 | — |
| Full-text catalogs, stoplists, indexes | **text search configurations, dictionaries, parsers, templates** (read + script) | replace | P4 |
| Dependencies / dependents | `pg_depend`, `pg_shdepend` | adapt | P4 |
| Search (objects, definitions) | `pg_get_functiondef`, `pg_get_viewdef`, catalog search | adapt | P4 |

### Scripting

| gosmo / goSSMS | PostgreSQL | Disposition | Phase |
|---|---|---|---|
| `Scripter` (CREATE / ALTER / DROP per object) | pgmo's own DDL generator over the catalog and `pg_get_*def` functions; parity checked against `pg_dump --schema-only` | adapt | P5 |
| `ScriptDatabaseObjects` (dependency order) | dependency order from `pg_depend` | adapt | P5 |
| `WithScript` (collect instead of execute) | same | reuse | P5 |
| Script As (CREATE, DROP, DROP and CREATE, SELECT/INSERT/UPDATE/DELETE, EXECUTE) | same verbs; `CREATE OR REPLACE` where PostgreSQL has it | adapt | P10 |
| Generate Scripts… | same, plus "via `pg_dump`" as an alternative engine | adapt | P10, P13 |

### Backup, jobs, high availability

| gosmo / goSSMS | PostgreSQL | Disposition | Phase |
|---|---|---|---|
| `BACKUP`/`RESTORE` (server-side), history, `PlanRestore` | **`pg_dump` / `pg_restore` / `pg_dumpall` client tools**, run by pgms (no server-side history) | replace | P13 |
| Logical backup devices, backup to URL | — | drop | — |
| SQL Server Agent jobs, steps, schedules | **pg_cron** jobs (`cron.job`, `cron.job_run_details`) when installed | replace | P14 |
| Agent alerts, operators, categories | — | drop | — |
| Always On AGs, replicas, listeners | **physical replication** status: `pg_stat_replication`, `pg_replication_slots`, `pg_stat_wal_receiver` (read-only) | replace | P14 |
| Replication (publications, subscriptions, monitor) | **logical replication**: publications, subscriptions, `pg_stat_subscription` (read-only v1) | replace | P14 |

### Monitoring and performance

| gosmo / goSSMS | PostgreSQL | Disposition | Phase |
|---|---|---|---|
| Activity Monitor (processes, waits, I/O, expensive queries) | `pg_stat_activity` (`wait_event_type`), `pg_locks`, `pg_blocking_pids()`, `pg_stat_database`, `pg_stat_io` (16+), `pg_stat_bgwriter` / `pg_stat_checkpointer` (17 split) | adapt | P6, P11 |
| Kill session | `pg_cancel_backend` / `pg_terminate_backend` | adapt | P6, P11 |
| sp_WhoIsActive, sp_block | blocking tree from `pg_blocking_pids()` | replace | P11 |
| TempDB tab | temp files (`pg_stat_database.temp_bytes`) | replace | P11 |
| Query Store, `TopQueries` | **`pg_stat_statements`** (needs `shared_preload_libraries`) | replace | P6, P11 |
| Extended Events, XEvent viewer | — (server log + `auto_explain` cover some) | drop | — |
| Deadlock graphs | deadlock reports in the server log | drop v1 | — |
| Live Query Statistics | — ; `pg_stat_progress_*` (vacuum, analyze, create index, cluster, copy, basebackup) | replace | P6, P11 |
| Execution plans (estimated / actual), Compare Showplan, missing indexes | **`EXPLAIN (FORMAT JSON)`** / `EXPLAIN (ANALYZE, BUFFERS, …)` | replace | P6, P12 |
| Maintenance (rebuild/reorganize, update stats) | `VACUUM`, `ANALYZE`, `REINDEX [CONCURRENTLY]`, `CLUSTER`, `REFRESH MATERIALIZED VIEW` | replace | P6, P10 |
| Bulk copy (`BulkInsert`) | `COPY … FROM STDIN` (pgx `CopyFrom`) | replace | P6 |

### goSSMS application features

| goSSMS | pgMS | Disposition | Phase |
|---|---|---|---|
| App shell: menus, toolbars, panels, tabs, dialog stack, F1 help, themes (Dark, Light, mc, mc-retro), options | same | reuse | P7 |
| Config, saved connections, AES-GCM password store, emergency save, recovered tabs | same, plus libpq files (D7) | reuse / adapt | P7 |
| Connect dialog (history, profiles, two tabs) | same; PostgreSQL fields (host, port, database, user, sslmode, service) | adapt | P7 |
| Object Explorer, Group by Schema, folder filter, drag name into editor | same; `"quoted"` identifiers; one tree per database (PostgreSQL cannot cross databases on one connection) | adapt | P8 |
| Object Explorer Details pane, charts | same | adapt | P8 |
| Properties dialogs (propsheet pages) | per PostgreSQL object | adapt | P8 |
| Query editor, highlighter, Ctrl+Enter statement, smart indent | PostgreSQL lexer: dollar quotes, `E''`, `U&''`, nested `/* */`, `::` casts | adapt | P9 |
| `GO` batch splitting | no `GO`: split on `;` outside quotes/dollar-quotes; psql `\` meta-commands not supported in v1 | replace | P9 |
| IntelliSense | `search_path`-aware completion | adapt | P9 |
| Results to grid / text / file, max fetch rows, export CSV/TSV/JSON/XML | same; arrays, JSON/JSONB, ranges, intervals, `NUMERIC` exact | adapt | P9 |
| Messages tab (PRINT, errors, rows affected) | `NOTICE`/`WARNING`/`INFO` (`RAISE`), errors with SQLSTATE, detail, hint, position, command tags | adapt | P9 |
| Picture viewer (gotuipic) | on `bytea` cells | reuse | P9 |
| Format Document | PostgreSQL keyword set | adapt | P9 |
| Activity Monitor dashboards | adapt | P11 |
| Query Store panel | `pg_stat_statements` panel | replace | P11 |
| Plan viewer (graphical, tree, XML tabs) | EXPLAIN viewer (graphical, tree, JSON/text tabs) | replace | P12 |
| Backup / Restore dialogs | `pg_dump` / `pg_restore` dialogs | replace | P13 |
| Agent node, job properties, history | pg_cron node (when the extension exists) | replace | P14 |
| AG dashboard | replication dashboard (read-only) | replace | P14 |
| XEvent viewer, Database Mail, Service Broker, Resource Governor, Full-Text, audit, keys UIs | — | drop | — |
| Fabric DW / Azure MI layouts | — | drop | — |
| Command line (`gossms <group> <command>`), profiles, safety classifier, audit log, agent guide | same contract (`pgms <group> <command>`) | adapt, **post-v1** | P16 |
| Windows test runner (`scripts/wintest.sh`) | same | reuse | P15 |
| Release workflow, cosign, Homebrew, APT | same | reuse | P15 |

---

## Phase overview and dependencies

| Phase | Owner | Title | Depends on | v1 |
|---|---|---|---|---|
| P0 | both | Foundations: decisions, docs, skeleton (this task) | — | ✔ |
| P1 | pgmo | Module scaffold, `pgsql` text layer, errors, version gating | P0 | ✔ |
| P2 | pgmo | Driver and connection layer | P1 | ✔ |
| P3 | pgmo | Catalog and metadata layer | P2 | ✔ |
| P4 | pgmo | Object model (reads, then writes) | P3 | ✔ |
| P5 | pgmo | Scripting (DDL generation, `WithScript`) | P4 | ✔ |
| P6 | pgmo | Monitoring, EXPLAIN, maintenance, COPY | P3 | ✔ |
| P7 | pgms | Application shell, config, Connect dialog | P2, tuikit | ✔ |
| P8 | pgms | Object Explorer, Details, Properties | P4, P7 | ✔ |
| P9 | pgms | Query editor, execution, results | P2, P7 | ✔ |
| P10 | pgms | Script As, Generate Scripts, maintenance actions | P5, P8 | ✔ |
| P11 | pgms | Activity Monitor, `pg_stat_statements`, log viewer | P6, P7 | ✔ |
| P12 | pgms | EXPLAIN plan viewer | P6, P9 | ✔ |
| P13 | pgms | Backup and restore through `pg_dump`/`pg_restore` | P7, P8 | ✔ |
| P14 | both | Replication (read-only) and pg_cron jobs | P4, P8 | ✔ |
| P15 | both | Testing infrastructure (continuous), packaging and release | — / all | ✔ |
| P16 | both | Post-v1: command line, managed-cloud auth, deferred families | v1 | — |
| T | tuikit | Proposed tuikit changes — **only after approval** | — | — |

```mermaid
flowchart LR
  P0 --> P1 --> P2 --> P3 --> P4 --> P5
  P3 --> P6
  P2 --> P7
  P7 --> P8
  P4 --> P8
  P2 --> P9
  P7 --> P9
  P5 --> P10
  P8 --> P10
  P6 --> P11
  P7 --> P11
  P6 --> P12
  P9 --> P12
  P8 --> P13
  P4 --> P14
  P8 --> P14
  P10 & P11 & P12 & P13 & P14 --> REL[P15 release v0.1.0]
  REL --> P16
```

**Ordering rule (pgmo before pgms).** A pgms phase starts only when the pgmo
API it uses exists *and* has a live test against at least pg15 and pg18. pgms
may start P7 (shell) and P9 (editor and lexer) as soon as P2 lands, so UI work
overlaps pgmo's P3–P6. Each pgms need discovered on the way becomes a pgmo
change (a library feature, not a shim — gosmo's rule), never a workaround in
pgms.

**tuikit** changes (section T) gate nothing: pgms is built so that each one is
a later simplification. pgms copies the gossms pattern until the change is
approved and tagged.

---

## Phases

### P0 [both] Foundations

- [x] P0.1 Read gosmo, gossms, tuikit; record the baseline commits.
- [x] P0.2 Settle the open decisions (D1–D9).
- [x] P0.3 Directory skeletons mirroring gossms (pgms) and gosmo (pgmo), `.gitkeep` only.
- [x] P0.4 Docs: this plan; `CLAUDE.md`, `ARCHITECTURE.md`, `README.md`,
  `CONTRIBUTING.md`, `CHANGELOG.md`, `RELEASE.md` in both; pgms `docs/`
  rule files; pgmo `OPEN-THREADS.md` and `docs/PLAN.md` pointer; the
  `dev-with-local-pgmo` skill.
- [x] P0.5 Answer the [open questions](#open-questions) (2026-11-20: D10–D16).
- [x] P0.5.1 Lab reconfiguration (D10) — done 2026-11-20; see [Lab gaps](#lab-gaps).
- [x] P0.6 Approve, reject or defer each [tuikit change](#tuikit-changes-awaiting-approval): T1–T4 approved; T5/T6 deferred to P11/P12.
- [x] P0.7 Author commits the skeleton and docs in both repos.

**Exit:** both repos committed with docs and skeleton; open questions answered.

### P1 [pgmo] Module scaffold, text layer, errors, version gating

- [x] P1.1 Module
  - [x] P1.1.1 `go.mod`: `module github.com/radix29/pgmo`, `go 1.27.4`, require `github.com/jackc/pgx/v5`.
  - [x] P1.1.2 `doc.go`, `version/` (pgmo's own version metadata, as `gosmo/version`).
  - [x] P1.1.3 staticcheck clean; `go vet -tags livedb ./...` wired.
- [x] P1.2 `pgsql/` — the stdlib-only text layer (gosmo's `tsql/`)
  - [x] P1.2.1 `QuoteIdent` (double quotes, doubled `"`; only when needed — D14), `QualifiedName`, `QuoteLiteral` (standard-conforming strings; `E''` only when needed), `UnquoteIdent`.
  - [x] P1.2.2 `Spans` scanner: comments (`--`, nested `/* */`), `'…'`, `E'…'`, `U&'…'`, `B''`/`X''`, `"ident"`, `U&"ident"`, dollar quotes (`$$…$$`, `$tag$…$tag$`), positional `$1`.
  - [x] P1.2.3 `CommentSafe` / `BlockCommentSafe` (nested block comments in PostgreSQL!).
  - [x] P1.2.4 `TestImportsOnlyStdlib`; fuzz targets `FuzzSpans`, `FuzzNames`.
  - [x] P1.2.5 Cross-check quoting against PostgreSQL's own `quote_ident`/`quote_literal` (live test on all four clusters).
- [x] P1.3 Errors
  - [x] P1.3.1 Sentinels mirroring gosmo: `ErrNotFound`, `ErrUnsupported`, `ErrInvalidRequest`, `ErrAmbiguous`, `ErrSchemaRequired`, `ErrHandleNotLoaded`, `ErrUnsupportedVersion`, `ErrDefinitionHidden` (where a definition is unreadable).
  - [x] P1.3.2 `AsPgError` over `*pgconn.PgError`: SQLSTATE class helpers (`IsRetryable`: `08*`, `40001`, `40P01`, `57P01`; permission `42501`; undefined object `42P01`/`42704`/`42883`; duplicate `42P07`/`42710`). Done 2026-11-20; live-checked codes widened the lists: undefined adds `3F000`/`3D000`, duplicate adds `42723`/`42P06`/`42P04`, retryable adds `57P02`/`57P03`/`57P05`; `IsQueryCanceled` (`57014`) added (pgmo `ARCHITECTURE.md` § Errors).
  - [x] P1.3.3 `invalidf`/`unsupportedf`/`notFoundf`, the `pgmo: ` prefix rule, `invalid_request_test.go`. Done 2026-11-21: the three share one `refusalError` (sentinel + optional `%w` cause) instead of gosmo's three types; gosmo's `notFoundfAlso` not ported (no legacy sentinel to keep). The AST guards (`TestEveryArgumentRefusalWrapsErrInvalidRequest`, `TestNoWrapOfAnAlreadyPrefixedError`) carry fixture self-tests, since pgmo has no refusals of its own yet; gosmo's public-API sample of refusals waits for the first ones.
- [x] P1.4 Version gating
  - [x] P1.4.1 `version_gate.go`: `atLeast`/`before` on `server_version_num`; `colSince`; floor constant `MinimumServerVersion = 150000`; never gate at or below 15. Done 2026-11-21: `ServerVersion` is a `server_version_num` (`PostgreSQL15`…`PostgreSQL18`, `Major`/`Minor`/`String`); gates are free functions on the number (0 = unread = newest) plus `hasColumnSince`; the `Server`/`Database` method forms wait for P2. No `bitSince`/`buildAtLeast` (a minor-release gate is just a `server_version_num` compare).
  - [x] P1.4.2 Known gates to hold from day one: `pg_stat_io` (16), `pg_stat_checkpointer` split from `pg_stat_bgwriter` (17), `pg_stat_progress_copy` (14, below floor: ungated), `pg_database.datlocprovider` (15) / ICU builtin provider (17), `MERGE … RETURNING` (17), virtual generated columns and `pg_stat_io` byte columns (18), `pg_stat_statements` column renames (`*_exec_time`, 13; `jit_*`, 15+), `pg_stat_activity` / `pg_stat_replication` column drift. Done 2026-11-21: hand-written inventory `version_gate_inventory_test.go` (catalog, statement and extension gates, from diffing pg_attribute on pg15–pg18 and running each probe), live-checked both directions by `live_version_gates_test.go` on all four (mutation-checked). Findings: 17 renames `daticulocale`→`datlocale` and `colliculocale`→`colllocale`; 18 drops `pg_stat_io.op_bytes` and `pg_stat_wal`'s write/sync counters; `pg_stat_activity`/`pg_stat_replication` do *not* drift 15–18 (held as `stableColumns`); `pg_stat_statements` gates on the extension's installed version (1.11 renames `blk_*_time`→`shared_blk_*_time`), not the server's. Added `colUntil` (removed columns) and `extensionAtLeast` to `version_gate.go`. pgmo `ARCHITECTURE.md` § Version gating has the table.
  - [x] P1.4.3 `TestVersionGatesGoThroughAtLeast`; `testdata/version_gates/*.sql`. Done 2026-11-21: three source-reading guards, each with a fixture self-test (pgmo has no gated reads yet) and mutation-checked on a planted file. `TestVersionGatesGoThroughAtLeast` (AST, not gosmo's line regex) flags an ordering on a version, `== 0`, equality with a release constant, a text compare of an extension version, and any gate on `PostgreSQL15` or below or on a non-constant version. `TestEveryVersionGateIsInTheInventory` holds each `colSince`/`colUntil` column (and a rename's old name), each `atLeast`/`before`/`hasColumnSince` release and each `extensionAtLeast` version to the inventory. `version_gate_golden_test.go` ports gosmo's golden files (`-updategolden`, rendered at 15–18, CRLF-tolerant, stale-file check), checks the renderings against `catalogGates`, holds every gate call site to a golden query, and checks arity with a `pgsql.Spans`-aware select-list splitter. `goldenQueries` is empty and `testdata/version_gates/` holds only `.gitkeep` until P2's first gated read; the fixture's four renderings were run on their own clusters.

**Exit:** `go test ./...`, fuzzers 60 s clean, quoting live-tested on pg15–pg18; staticcheck clean.

### P2 [pgmo] Driver and connection layer

- [x] P2.1 `ConnectionOptions`
  - [x] P2.1.1 Fields: `Host` (comma list for multi-host), `Port`, `Database`, `User`, `Password`, `Service`, `SSLMode`, `SSLRootCert`, `SSLCert`/`SSLKey`, `ApplicationName`, `ConnectTimeout`, `TargetSessionAttrs`, `Params` (extra runtime parameters), `ConnString` (raw keyword/value or URI). Done 2026-11-21: `connection.go` declares the struct (fields only; resolution and validation are P2.1.2) with typed `SSLMode` (`SSLModeDisable`…`SSLModeVerifyFull`) and `TargetSessionAttrs` (`TargetSessionAny`…`TargetSessionPreferStandby`); `ConnectTimeout` is a `time.Duration` rounded up to whole seconds; one `Port` applies to every host (per-host ports go in `ConnString`); a `Params` key that a field controls is to be refused, not merged (gosmo's `ExtraParams` rule). `connection_test.go` holds every constant to what `pgconn.ParseConfig` accepts (mutation-checked). Pool tuning fields wait for P2.2.
  - [x] P2.1.2 Resolution order identical to libpq: explicit field → `ConnString` → service file (`PGSERVICEFILE`, `~/.pg_service.conf`) → env (`PG*`) → `.pgpass` (`PGPASSFILE`). Use pgx's `ParseConfig` (it already reads service files and `.pgpass`); pgmo validates fields *before* dialling and names its own field in the error (gosmo's rule). Done 2026-11-21: `connection_dsn.go`'s `poolConfig` validates (refusals `ErrInvalidRequest`, prefixed `pgmo: connection options:`, naming the field), writes the set fields after `ConnString` in its own form (pgx keeps the last repeat; a URI query parameter beats the authority) and calls `pgxpool.ParseConfig`; `Password` is set on the parsed config so no string or error carries it, and the `*pgconn.ParseConfigError` (unredacted `ConnString`) is dropped from the chain, its cause kept. `Params` refuses field keywords and pgx/pgxpool connection keywords (`connectionKeywords`, pinned to pgx), case-insensitively. Default `application_name` `pgmo`. `connection_dsn_test.go` walks env → service → `ConnString` (both forms) → fields on what pgx parses, plus password order, quoting round-trips, timeout rounding and every refusal (12 mutations, all caught); `TestLiveConnectionOptionsResolve` green on pg15 and pg18. pgx-vs-libpq gaps (no `PGSYSCONFDIR`, one `.pgpass` lookup per multi-host config, `sslmode` unchecked on sockets) are in pgmo `ARCHITECTURE.md`. P2.1.3 is largely covered by these tests.
  - [x] P2.1.3 A DSN test asserts what pgx parses (`pgconn.ParseConfig` result), not only what pgmo writes (gosmo's lesson). Done 2026-11-21: `connection_dsn_test.go` adds `TestEveryFieldReachesPgx` (every field, over no `ConnString` and both forms naming another value; the table must name every field, so a field never written into the string fails), `TestTLSReachesPgx` (each `sslmode` ± root file → the primary and fallback `tls.Config`s and `RootCAs`), `TestClientCertificateReachesPgx`, `TestHostsReachPgx` (host lists, IPv6, socket directories, `Port` across hosts, a ConnString's per-host ports pairing with the field's hosts, a host/port count mismatch failing as in libpq) and `TestMissingRootCertFailsInEveryMode`, pinning a new pgx-vs-libpq gap found here (pgx reads `sslrootcert` in every `sslmode`; libpq, checked with psql on pg18, ignores a missing one below `verify-ca`), added to pgmo `ARCHITECTURE.md`. Mutation-checked: dropping each field's keyword, or the host in URI form, is caught; a new field without a check fails.
- [x] P2.2 `Connect`, `NewServer`, the pool
  - [x] P2.2.1 `Connect(ctx, opts) (*Server, error)` over `pgxpool`; `NewServer(ctx, pool)` wraps an existing pool; `Server.Pool()` returns it (gosmo's `DB()`). Done 2026-11-21: `server.go` — `Server` holds the pool, `Version()` (`server_version_num`, read once via `pg_catalog.current_setting` by the single constructor) and gosmo's lifetime `Context()` cancelled by `Close`. Below `MinimumServerVersion` → `ErrUnsupportedVersion` (`checkServerVersion`, in `version_gate.go` since it is the one gate on the floor). `Connect` refuses options before dialling and closes its pool on any failure; `NewServer` takes `*pgxpool.Pool` (the `Querier` seam is P2.2.2), leaves it open on failure, owns it on success. `Close()` returns nothing, as `pgxpool.Pool.Close`; idempotent. gosmo's `bound` waits for the first read path. `server_test.go` drives both offline against a pgproto3 fake backend (old-server refusal, pool closed, pg_catalog-qualified read, password kept out of a dial error; 5 mutations, all caught); `TestLiveServerConnect`/`TestLiveNewServer` green on pg15 and pg18.
  - [x] P2.2.2 pgmo's narrow interface (`Querier`: `Query`, `QueryRow`, `Exec`, `CopyFrom`, `Begin`) that `pgmotest` fakes. Done 2026-11-21: `querier.go` — `Querier` has pgx's signatures, asserted against `*pgxpool.Pool`, `*pgxpool.Conn`, `*pgx.Conn` and `pgx.Tx`. `NewServer(ctx, Querier)` (was `*pgxpool.Pool`; a nil or nil-pointer querier is refused), `Server.Querier()` added, `Pool()` is nil unless the querier is a pool; `Close` ends the querier by its type (pool/conn closed, `*pgxpool.Conn` released, `pgx.Tx` left to its caller), once. `pgmotest/`: `Fake` (`New`, `On`/`OnExec`, `Rows`/`Fail`/`Tag`, `Queries`, `Server`, default answer to the version read from `Fake.Version`), rows encoded and scanned through pgx's own type map (a NULL into `*string` fails as on a server), pgx's leading options applied, transactions and COPY recorded as the statements pgx sends, unclosed rows and unended transactions fail the test. 17 offline mutations caught; `TestLiveNewServerOverOneSession` green on pg15 and pg18. Not yet faked (per-database, Hold/DropConn, notices): pgmo `OPEN-THREADS.md`.
  - [x] P2.2.3 **Per-database pools.** PostgreSQL cannot switch database on a connection (no `USE`): `Server` holds one pool per database, opened lazily, closed by `Server.Close`, capped and LRU-evicted. Replaces gosmo's `USE [db]` / `perDatabaseExec` machinery. Settle limits in `ARCHITECTURE.md`. Done 2026-11-21: `database_pools.go` — `versionQuery` also reads `current_database()` (`Server.CurrentDatabase()`); `Server.DatabaseQuerier(name)` is lookup-free (the Server's own `Querier` for the current database, else a handle that leases the database's `Querier` per statement, opening it on first use and reopening after eviction). Opened from `WithDatabaseOpener`, else `Connect`'s options re-resolved with `Database` replaced (`.pgpass` per database, as libpq), else the wrapped pool's `Config()` (hooks kept), else `ErrUnsupported`. `Connect`/`NewServer` take `...ServerOption`: `WithMaxDatabasePools` (default 8), `WithDatabasePoolMaxConns` (default 4, never above the own pool's `MaxConns`), derived pools with `MinConns`/`MinIdleConns` 0. LRU evicts only idle entries (no lease, no acquired connection, or `Idle() bool`), so the cap is soft; limits and rationale in pgmo `ARCHITECTURE.md` § Per-database pools. `pgmotest`: `Fake.Database(name)` (own rules/Queries, closed on eviction, reopened, `Opens()`), `Fake.CurrentDatabase`, `Fake.Idle`, `Fake.Server(opts...)`. Offline `database_pools_test.go` against the pgproto3 backend + pgmotest's 16-goroutine `-race` stress; 12 mutations, all caught; `TestLiveDatabasePools` (two throwaway databases, cap 1, sessions checked in `pg_stat_activity`) green on pg15–pg18.
  - [x] P2.2.4 `search_path` pinned to `pg_catalog` on pgmo's catalog reads (schema-qualify everything; never trust a user's `search_path`). Done 2026-11-21: by qualification, not a run-time `SET` — a temporary table shadows a bare catalog relation even under `search_path = ''`, and a schema ahead of `pg_catalog` shadows bare functions and non-keyword cast types (`::text`, `::int4`, `::bool`, `::regclass`, `::json`, `date '…'`), all checked on pg15 and pg18. pgmo `search_path_test.go`: `TestCatalogReadsAreSchemaQualified` reads every SQL literal in the package (through `pgsql.Spans`) and flags bare function calls, bare relations after `FROM`/`JOIN`, other bare `pg_` names, and casts/typed literals of non-keyword types (CTEs, aliases, grammar constructs exempt); `TestUnqualifiedNameScan` pins it; 8 mutations caught. `TestLiveReadsIgnoreTheSessionSearchPath` connects under a path of look-alike `current_setting`/`current_database` and gets the real version and database (green on pg15 and pg18; unqualifying `versionQuery` fails it). Operators stay bare (pg_catalog is first unless the path lists it later): accepted in pgmo `OPEN-THREADS.md` § Name resolution; rules in pgmo `ARCHITECTURE.md` § Name resolution and `docs/db-rules.md`.
  - [x] P2.2.5 Retry: reads retry on connection-class SQLSTATEs (`withRetry`), writes never (`execScan` for `RETURNING`); `write_through_read_test.go`. Done 2026-11-21: `retry.go` adds `withRetry` (3 tries, 50 ms × n, `IsRetryable`; a done `ctx` returns its error joined with the cause); `statement.go` holds the only statement helpers — `query[T]` (`pgx.CollectRows`), `queryRow`, `queryRowScan` retried, `execScan` run once. The retried unit is the whole read (rows scanned, `Err` checked), since pgx reports a failure during execution through `Rows.Err`; never retried on a `pgx.Tx`. `newServer`'s version read goes through `queryRowScan` (a `ConnectTimeout` expiry is `DeadlineExceeded`, not retried). `write_through_read_test.go` ports gosmo's guard (go/types over the package, consts and locals followed, generic calls seen) with a PostgreSQL write scan over `pgsql.Spans`-blanked code: DML incl. data-modifying CTEs, DDL, utility commands, effectful built-ins (`nextval`, `set_config`, `pg_terminate_backend`, advisory locks, `lo_*`, …); pinned by `TestWriteInSQLScan` and a planted-file self-test. `statement_test.go` covers late failure after rows (discarded), exhaustion, non-retryable, `ErrNoRows`, `pgx.Tx`, `execScan`; pgmotest needs no `DropConn` (a failing-then-answering Responder scripts it; `TestTransientFailureIsRetried`). 9 mutations caught; `TestLiveReadRetriesATerminatedSession` (`pg_terminate_backend` on the pool's one session) green on pg15 and pg18, and fails with the retry removed. Rules in pgmo `ARCHITECTURE.md` § Retry of reads.
  - [x] P2.2.6 Notices: an `OnNotice` hook per session, delivered in order with results (needed by pgms P9). Done 2026-11-21: `session.go` — `Server.OpenSession(ctx, database, onNotice) (*pgx.Conn, error)` opens a dedicated connection outside the pools (`""` = `CurrentDatabase`) whose `OnNotice` calls `NoticeHandler func(*pgconn.Notice)`; pgx runs the hook on the reading goroutine as each notice is read, so it lands before the row, completion or error that followed it. pgx fixes the hook at dial time, so a per-session hook needs a session of its own; the caller owns and closes it (`Server.Close` does not). Opened from `serverConfig` (split out of `databasePoolConfig`): `Connect`'s options re-resolved, else the wrapped pool's `Config()` with `BeforeConnect`/`AfterConnect` run as pgxpool runs them and a configured `OnNotice` chained first; over anything else `ErrUnsupported`; after `Close` `ErrInvalidRequest`. `session_test.go` drives it offline against the pgproto3 backend (8 mutations, all caught); `TestLiveSessionNotices` (per-row `RAISE NOTICE` from a `pg_temp` function, `INFO`/`WARNING` before an exception, pool notices kept out) green on pg15–pg18. pgmotest does not fake notices (a session is a `*pgx.Conn`): pgmo `OPEN-THREADS.md`. Found a pre-existing `-race` flake in `TestDatabasePoolsUnderConcurrency` (logged there).
  - [x] P2.2.7 Cancel: context cancel → `pgconn` cancel request; test it against `pg_sleep`. Done 2026-11-21: pgx's default already sends a cancel request on a cancelled context but closes the session (checked on pg15 and pg18), losing a query tab's state and a pool's connection. `cancel.go` — `UseCancelRequests(*pgconn.Config)` installs pgx's `CancelRequestContextWatcherHandler`: cancel request (TLS like the session), then the statement fails with 57014 and the session survives (idle, or `'E'` in a transaction); if the server does not answer within `cancelFallback` (5 s) the session is closed after all. `poolConfig` sets it, so `Connect`'s pool, derived database pools and `OpenSession` sessions all cancel this way; a pool given to `NewServer` keeps its own configuration (opt in with `UseCancelRequests`). The statement helpers join `ctx.Err()` to a 57014 that ctx caused (`cancelCause`), so `errors.Is(err, context.Canceled)` holds alongside `IsQueryCanceled`. `pgmotest`: `Hold` (answers `Canceled()`, 57014, when the context ends) and a done context sends nothing, as pgx. `cancel_test.go` against the pgproto3 backend (per-session process ID/key, `sleep` until cancelled) + pgmotest tests; 13 mutations, all caught. `TestLiveCancel` (`pg_sleep(60)` on the pool, another database, a session with a temp table, inside a transaction) green on pg15–pg18, fails without the handler. Rules in pgmo `ARCHITECTURE.md` § Cancel and `docs/db-rules.md`; limits in pgmo `OPEN-THREADS.md` § Cancel.
- [x] P2.3 Transactions and script capture
  - [x] P2.3.1 `InTransaction(ctx, fn)`; nested call refused. Done 2026-11-21: `transaction.go` — `Server.InTransaction` begins on the Server's own Querier and hands `fn` a context carrying the `pgx.Tx`; nil commits, an error / panic (re-raised) / `ctx` or `Close` ending rolls back (`ROLLBACK` on `WithoutCancel`, 5 s bound). Statements reach it by context: `s.on(ctx)` and `s.onDatabase(ctx, name)` (another database refused, `ErrUnsupported`; a session is bound to one), the rule for every later method (pgmo `CLAUDE.md`); `refuseInTx` for statements PostgreSQL refuses in a transaction block. A nested call — same Server or another — is `ErrInvalidRequest` before anything is sent (gosmo joins; `docs/decisions.md`). A failure `fn` tolerated aborts the transaction on the server, so `COMMIT` comes back `ROLLBACK`: reported wrapping `pgx.ErrTxCommitRollback` (no gosmo `fail` bookkeeping; a savepoint rollback counts as the server counts it). `fn`'s context is bound to the Server (`Server.bound`, added), so `Close` cancels a statement in flight. Over a `pgx.Tx` it is a savepoint. `transaction_test.go` over pgmotest (11 tests, 12 mutations caught); `TestLiveInTransaction` (shared session sees its uncommitted DDL, another does not; rollback; tolerated 42P07 not committed; `Close` cancels `pg_sleep`) green on pg15–pg18, fails with routing removed. WithScript under InTransaction is P2.3.2. Rules in pgmo `ARCHITECTURE.md` § Transactions.
  - [x] P2.3.2 `WithScript(ctx)` / `Scripting(ctx)`: writes collected, parameters bound to literals (`bindScriptArgs` over `pgsql.QuoteLiteral`). Done 2026-11-21: `script.go` — `ScriptCollector` (`Entries`, `Len`, `Add`, `String`) of `ScriptEntry{Database, SQL}`; `String` terminates each statement once (a `;` after a trailing `--` comment goes on its own line) and, across databases, opens each run with `-- database <name>` (no `USE`). The write chokepoints `Server.exec` (own database, via `on`) and `execIn` (via `onDatabase`, so its refusals hold while scripting) capture under `WithScript`, else run once on the Server-bound context. `bindScriptArgs` substitutes only the lexer's `$N` (`pgsql.Spans` `SpanParam`), requires every `$N` bound and every argument used (`ErrInvalidRequest`); `scriptLiteral` renders what pgx binds — `QuoteLiteral` strings, `'\x…'` bytea, `[]string` array text, negatives parenthesised, NaN/±Infinity/−0 typed, a time in its own zone with its offset (a `timestamptz` reads the instant, a `timestamp` the wall clock, as pgx binds), pointers and `driver.Valuer` followed; anything else `ErrUnsupported`. `InTransaction` under `WithScript` captures `BEGIN` … `COMMIT` (`ROLLBACK` on error/panic) and refuses as for real (`docs/decisions.md`). `setIfApplied`/`setPtrIfApplied`/`createdObject` ported. `script_test.go` + `script_bind_test.go` (19 mutations, all caught after one added assertion); `TestLiveScriptLiteralsMatchBinding` (each value bound vs. scripted, `standard_conforming_strings` on and off, non-UTC `TimeZone`; found −0 and `timestamp`, fixed) and `TestLiveScriptRunsAsCaptured` green on pg15–pg18. Not ported (observer, `WithScriptServer`, `execAtomic`): pgmo `OPEN-THREADS.md`. Rules in pgmo `ARCHITECTURE.md` § Script mode.
  - [x] P2.3.3 Secrets: `execSecret` for `PASSWORD`, `secret_redaction_test.go`; `ALTER ROLE … PASSWORD` sent pre-hashed (SCRAM verifier computed client-side, as psql's `\password`) so the cleartext never reaches the server log. Done 2026-11-21: `secret.go` — `execSecret(ctx, stmt, shown)` runs `stmt` and captures `shown` unless `WithScriptSecrets`; both built by one function of the secret (gosmo's `redactSecrets` not ported). `PasswordPlaceholder` is written bare, so an unreplaced script fails to parse instead of setting a known password (`docs/decisions.md`). `passwordClause` → `passwordVerifier`: fresh 16-byte salt, the session's `scram_iterations` (`current_setting(…, true)`, NULL → 4096 on 15; read on `s.on(ctx)`, skipped with the PBKDF2 when scripting without secrets); always SCRAM. Empty password, NUL, a bad `scram_iterations` refused (`ErrInvalidRequest`). `alterRolePassword` is the write P4.13.2 builds on. `internal/scram`: `Verifier`/`NewVerifier`/`Parse`/`Verifies`, and `Normalize` = PostgreSQL's `pg_saslprep` (not pgx's PRECIS/NFC login preparation — they differ for passwords NFKC changes; pgmo `OPEN-THREADS.md`), over RFC 3454 tables generated from Python's `stringprep` (`gen_tables.py`) and checked code point for code point against pg15's and pg18's `saslprep.c`. Offline: vectors from Python `hashlib`, every SASLprep branch, `TestSecretsNeverCapturedOrSent` over `secretWrites` (18 mutations, all caught but one equivalent; 3 after added cases). `TestLiveRolePasswordMatchesServer`: for 24 passwords across every SASLprep branch the server's own hash, recomputed with its salt, is identical; pgx logs in with pgmo's verifier; `SET LOCAL scram_iterations` honoured; cleartext in no `pg_stat_statements` entry — green on pg15–pg18. New dependency: `golang.org/x/text` direct (was indirect via pgx). Rules in pgmo `ARCHITECTURE.md` § Secrets and passwords.
- [x] P2.4 Capabilities of the connected role
  - [x] P2.4.1 `Capabilities(ctx)`: `rolsuper`, `rolcreaterole`, `rolcreatedb`, `rolreplication`, `rolbypassrls`, membership in `pg_monitor`/`pg_read_all_settings`/`pg_read_all_stats`/`pg_signal_backend`/`pg_read_server_files`/`pg_checkpoint`/`pg_maintain` (17). Done 2026-11-21: `capabilities.go` — `Server.Capabilities(ctx)` reads `current_user` (not `session_user`; through `s.on(ctx)`, so `SET LOCAL ROLE` inside `InTransaction` applies) in one `pg_roles` query: `Role`, the five attributes as stored, and `PredefinedRoles` = for each `ProbedPredefinedRoles` name the server defines, `pg_has_role(…, 'USAGE')` — inherited privileges, what the server checks; a `NOINHERIT` member reads false (`'MEMBER'` would say true; checked on pg15/pg18). An undefined role (`pg_maintain` < 17) has no key (`Defines`), found from the catalog, no version gate. Nil-safe accessors `Probed`, `IsSuperuser`, `InRole`, `Defines`; no three-way state (no NULL answers), the gate fails open on `!Probed()`. `capabilities_test.go` over pgmotest (13 mutations, all caught); `TestLiveCapabilities` (superuser, a throwaway role with every attribute in `pg_monitor` holding its nested roles, a `NOINHERIT` member of `pg_signal_backend`) green on pg15–pg18. Rules in pgmo `ARCHITECTURE.md` § Capabilities of the connected role.
  - [x] P2.4.2 Database-level: `has_database_privilege(…,'CREATE'/'CONNECT'/'TEMP')`. Done 2026-11-21: `capabilities.go` — `Server.DatabasePrivileges(ctx)` → `map[string]DatabasePrivileges` for every database in one `pg_database` read (shared catalog: no per-database pool), `current_user` through `s.on(ctx)`. `Create`/`Connect`/`Temporary` from `has_database_privilege(oid, …)` (inherited; `NOINHERIT` member's group grant reads false), plus `AllowConnections` (`datallowconn`) and `Invalid` (`datconnlimit = -2`), since a superuser with every privilege still cannot connect to `template0` or an invalid database; `CanConnect()` combines the three. Unit tests over pgmotest (10 mutations, all caught); `TestLiveDatabasePrivileges` green on pg15–pg18. Rules in pgmo `ARCHITECTURE.md` § Capabilities of the connected role.

**Exit:** connect to all four clusters by service name, by `.pgpass`, by URI and by fields, under `sslmode` `require` and `verify-full` (see [Lab gaps](#lab-gaps)); cancel and notice tests green live; fake-backed suite green.

### P3 [pgmo] Catalog and metadata layer

- [x] P3.1 `ServerInfo`: version (`server_version_num`, `version()`), `in_recovery`, data directory (superuser only, else empty and documented), `max_connections`, start time (`pg_postmaster_start_time()`), managed-service hints. Done 2026-11-21: `server_info.go` — `Server.Info(ctx)` reads afresh each call (not cached at connect as gosmo: `InRecovery` flips on promotion) in one row: `Version`, `VersionString` (`server_version`), `Banner` (`version()`), `InRecovery`, `MaxConnections`, `SuperuserReservedConnections`, `StartTime`, `ConfigLoadTime` (`pg_conf_load_time()`), `ClusterName`, `Encoding`, `DataChecksums`; `DataDirectory`/`ConfigFile`/`HBAFile` from `pg_settings` (NULL, not 42501, for a role without `pg_read_all_settings`) → empty + `PathsHidden`; `Managed` (`ManagedService`) from the services' administrator roles (`rds_superuser`, `azure_pg_admin`, `cloudsqlsuperuser`, `alloydbsuperuser`) and `aurora_version()` — a hint, fake-tested only. `TestLiveServerInfo` (superuser, plain role, `pg_read_all_settings` member) green on pg15–pg18; pgmo `ARCHITECTURE.md` § Server info.
- [x] P3.2 Source of truth: **`pg_catalog`** for everything pgmo reads; `information_schema` only where it is the documented portable view and no detail is lost (never for identity: it hides objects the role cannot use). Done 2026-11-21: checked on pg15 and pg18. `information_schema` hides a table the role has no privilege on (`pg_class` shows it), leaves materialized views out of `.tables`, has no indexes/extensions/publications/owners, merges two tables' same-named `CHECK` constraints in `constraint_column_usage` (`(constraint_schema, constraint_name)` is not unique), tells overloads apart only by `specific_name`, and renders `ARRAY`/`USER-DEFINED`. The plan's "truncates `sql_identifier`" was wrong: it is a domain over `name`, with the catalog's 63-byte limit. pgmo `catalog_source_test.go`: `TestCatalogReadsUsePgCatalog` flags any `information_schema` view, function, type or `Sprintf` verb in a package SQL literal unless `portableViews` (empty, reason required) allows it; `TestInformationSchemaScan` pins the scan. The literal walker `sqlLiterals` is now shared with `TestCatalogReadsAreSchemaQualified`. 6 mutations + a planted read, all caught. Rules in pgmo `ARCHITECTURE.md` § Source of truth, pgmo `CLAUDE.md`, `docs/db-rules.md`.
- [x] P3.3 Identity: every object carries its `oid` plus schema-qualified name; functions/procedures/aggregates carry their **identity arguments** (`pg_get_function_identity_arguments`) — a name alone is not unique. Done 2026-11-21: pgmo `identity.go` — `OID` (`uint32`), `RoutineKind` (`prokind`, `Keyword()`), `RoutineIdentity` for the P4.6 families to embed: `OID`, `Schema`, `Name`, `Kind`, `ArgumentTypes []OID` (`proargtypes`, the exact key: `SameArguments`), `ArgumentTypeNames`, `IdentityArguments` (`pg_get_function_identity_arguments`, display only), `QualifiedName()`, `Signature()`. Found on pg15/pg18: `pg_get_function_identity_arguments` and `regprocedure` text leave a type unqualified when the session's `search_path` finds it, so neither is a DDL key; `routineIdentityColumns` builds the type names itself (`pg_catalog` types by `format_type`, others `schema.name`, arrays `elem[]`). `Signature()` is accepted after `ROUTINE` for every kind and after the kind's keyword except a zero-argument aggregate (`ag(*)`). `routineByName` (unexported until P4.6): `ErrSchemaRequired`, exact names, overloads without argument types → `ErrAmbiguous` naming each signature (new `ambiguousf` builder), with them → the exact overload. Offline `identity_test.go` over pgmotest; `TestLiveRoutineIdentity` (overloads, user/odd-named array types, domain, VARIADIC, INOUT/OUT, zero-arg and ordered-set aggregates, a case-only name) replays every `Signature` under a `search_path` of look-alike types — resolves to its own OID and `COMMENT ON` lands on it — green on pg15–pg18. 12 mutations, all caught (one after an added assertion). pgmo `ARCHITECTURE.md` § Identity; left for P4.6/P5 in pgmo `OPEN-THREADS.md` § Identity.
- [x] P3.4 Row-iteration rules (gosmo's): `scanRows`, `readByName`, `foundRow`; the same message wraps query, scan and `rows.Err()`; never query inside a row loop (fetch children in one query, group in Go). Done 2026-11-21: pgmo `rows.go` — `scanRows[T](ctx, q, what, scan, sql, args…)` over the retrying `query` (`pgx.CollectRows` closes and checks `Err`), one `wrapRead` ("pgmo: <what>: %w", bare for an empty `what`) for the query's, a scan's and `Err`'s failure; `readByName[O, T](ctx, q, o, scanX, sql, args, notFound, what)` — owner and `Querier` separate, unlike gosmo, since the statement runs on `s.on`/`s.onDatabase`; `foundRow`/`rowErr` map `pgx.ErrNoRows` (`errors.Is`) to the caller's `notFound`. A scan is handed only the row's `Scan`. `DatabasePrivileges` and `routineByName` moved to `scanRows`; single-row reads whose row always exists (`Info`, `Capabilities`) stay on `queryRowScan`. Found: `query` returned an empty non-nil slice despite its doc — now nil. Guards in `rows_test.go`: `TestRowIterationGoesThroughTheHelpers` (no `Query`/`QueryRow`/`Next()` loop/`pgx` collector/direct `query`/`queryRow` outside `statement.go`, `rows.go`, `database_pools.go`'s forwarding), `TestNoQueryInsideARowScan` (every scan handed to a helper, following package functions: no statement helper, routing, `Querier` method or call given `ctx`), each with a planted self-test; `TestNoWriteGoesThroughARetryingRead` covers the new helpers. 13 mutations, all caught. `TestLiveDatabasePrivileges`, `TestLiveRoutineIdentity`, `TestLiveCapabilities` green on pg15 and pg18. pgmo `ARCHITECTURE.md` § Row iteration.
- [x] P3.5 Name matching: `matchName` exact first; PostgreSQL folds unquoted names to lower case, so the case-insensitive fallback **must not** apply (two names differing only by case are two objects). Decide and pin in `CLAUDE.md`. Done 2026-11-21: decided exact, no fallback at all (`docs/decisions.md`). pgmo `names.go` — `matchName[T](items, name, key)`: exact; none → `ErrNotFound`, several → `ErrAmbiguous`, bare for the caller to wrap. Typed input is the caller's step: new `pgsql.FoldIdent` = the server's `parse_ident` on one part (trim; `"…"` unquoted; else ASCII `A`–`Z` lowered only — `ÄbC` means `Äbc`; no truncation), checked on pg15–pg18. Guard `TestNoCaseFoldingOfNames` (root, `pgsql/`, `pgmotest/`): no Go case folding (`strings`/`bytes`/`unicode`/`x/text/cases`) and no SQL `lower(`/`upper(`/`initcap(`/`casefold(`/`ILIKE`/`~*` in code, except `caseFoldingAllowed` entries with a reason (one: `validateParams`, setting names); scans pinned by `TestSQLCaseFoldingScan`/`TestGoCaseFoldingScan`. `TestMatchName`, `TestFoldIdent`, `FuzzNames` (`FoldIdent(QuoteIdent(n)) == n`, 60 s clean); 13 mutations, all caught. Live `TestLiveFoldIdentMatchesServer`, `TestLiveNamesDifferingByCase` (six case-variant tables, ASCII and `Ä`/`ä`, are six OIDs; `to_regclass` of each typed form lands where `FoldIdent` points) green on pg15–pg18. Pinned in pgmo `CLAUDE.md` § Conventions, this `CLAUDE.md`, `docs/db-rules.md`; pgmo `ARCHITECTURE.md` § Name matching.
- [x] P3.6 Filters: `ListOptions` (schema, name pattern, include system) pushed into the query, as gosmo's filtering. Done 2026-11-21: named `ObjectFilter` after gosmo's (pgMS ports goSSMS's folder filter onto it) — pgmo `object_filter.go`: `Name`/`Schema` `[]TextCriterion` (`TextContains`/`TextNotContains`/`TextEquals`/`TextNotEquals`, AND-ed) and `System *bool` (nil both; `systemSchema`: `pg_*` — a prefix `CREATE SCHEMA` refuses, 42939 — or `information_schema`); gosmo's `Created`/`MemoryOptimized` dropped (no creation date in the catalog). `clause(filterColumns, args)` appends `AND …` terms numbered after the query's own `$n`. Case rule decided (`docs/decisions.md`): text folded with `pgsql.FoldIdent` (psql's `\d` rule), then matched exactly — `strpos(col, $n)`/`col = $n::pg_catalog.text`, no `lower()`/`ILIKE`/`LIKE`, so `%`, `_`, `\` are literal and a value over 63 bytes is not truncated to a `name`. Unknown `TextOp` → `ErrInvalidRequest`. Checked on pg15/pg18 first: `strpos`/`starts_with` on `name` keep `"C"`, `name = text` exists, `pg_` is reserved. `object_filter_test.go` (full SQL and args per operator, numbering, no aliasing, dropped columns, refusals); `TestLiveObjectFilter` (case variants, `%`, `_`, `\`, `"`, `Ä`, a 63-byte name, System split) green on pg15–pg18; 13 mutations, all caught. No listing uses it yet — the P3 exit reads and P4 families take an `ObjectFilter`; P3.7 reuses `systemSchema` for `IsSystem` and decides whether extension members count as system. pgmo `ARCHITECTURE.md` § Object filters, pgmo `CLAUDE.md` § Conventions, `docs/db-rules.md`.
- [x] P3.7 System objects: `pg_catalog`, `information_schema`, `pg_toast*`, `pg_temp_*` flagged `IsSystem`; extension-owned objects flagged (`pg_depend.deptype = 'e'`). Done 2026-11-21: pgmo `system_objects.go` — `Origin` for the P4 families to embed: `IsSystem` (`systemSchema`, the P3.6 rule; Go `IsSystemSchema`, exact case) and `Extension` (owning extension's name, `""` none; `IsExtensionMember()`), read by `originColumns(nsp, catalog, oid)`/`scanOrigin`; membership is `pg_depend` `classid`/`objid`/`objsubid = 0`/`refclassid = pg_extension`/`deptype = 'e'` — `'x'` (`DEPENDS ON EXTENSION`) is not membership. `catalogTable` constants (`pg_class`, `pg_proc`, `pg_type`, `pg_namespace`) are the only catalogs written into the SQL. Decided (`docs/decisions.md`): an extension member is **not** system — flagged separately, filtered by the new `ObjectFilter.ExtensionMember *bool` (`isExtensionMember`, `filterColumns.extension`). Checked on pg15/pg18 first: lab members span `pg_class`, `pg_proc`, `pg_type` (pg18), `pg_language`, `pg_namespace` (pg_cron's `cron` schema is a member), no object in two extensions. `system_objects_test.go` (rule, full SQL pin), `object_filter_test.go` (`ExtensionMember` clause, `Empty`); `TestLiveSystemObjects` (throwaway database: `citext`, `seg`, `ALTER EXTENSION ADD` table and schema, a `DEPENDS ON EXTENSION` function, a temp table; Origins of relations/functions/types/schemas; `IsSystemSchema` agrees with SQL on every schema; the four `System` × `ExtensionMember` filters partition relations as their Origins) green on pg15–pg18; 14 mutations, all caught. Left for the families in pgmo `OPEN-THREADS.md` § System objects. pgmo `ARCHITECTURE.md` § System objects, pgmo `CLAUDE.md`, `docs/db-rules.md`.
- [x] P3.8 `TestLiveVersionSweep` equivalent: every read called against pg15 (oldest) after any query change. Done 2026-11-21: pgmo `live_versionsweep_test.go` — a throwaway database with one of each object kind the families read (`sweepSchema`: keyed tables, index, partitions, view, matview, foreign table, sequence, enum/composite/domain, collation, overloads, procedure, aggregate, trigger, statistics, policy, publication, rule, `citext`), swept twice: as the connected role and as a privilege-less `NOLOGIN` role (`SET LOCAL ROLE`, a transaction per call so one failure cannot abort the next). Reflective half (`versionsweep_reflect_test.go`, offline) as gosmo's: every ctx-only (or zero-`ObjectFilter`) method of a `sweptTypes` receiver under `WithScript`, a write failing as one that wrote (`sweepSkip`, empty). By hand: `routineByName` (ambiguous overloads, exact match, procedure, aggregate), `passwordVerifier`, `NewServer`'s version read, and the fragments no read sends yet (`originColumns` over its four catalogs, `ObjectFilter.clause` with every criterion), each asserting the fixture's row. Beyond gosmo, completeness is held offline: `TestSweepCoversEveryRead` finds every function calling a read helper and requires a `sweepReaders` entry mapped to a `sweepMustCall` label; `TestSweepReachesEveryContextMethod` requires every exported ctx-first method to be swept, driven by hand or named in `sweepNotReads`; live `checkCoverage` fails an uncalled label. 14 mutations caught, among them a planted `pg_stat_io` read in `Server.Info` (42P01 on pg15) and a planted unswept reader. 17 calls per role, 0 failed, 0 refused on pg15.20, pg16.16, pg17.12, pg18.7. Found: `pgmotest`'s `TestDatabasePoolsUnderConcurrency` flakes (`closed pool`, ~1 run in 3) — pgmo `OPEN-THREADS.md`. pgmo `ARCHITECTURE.md` § Version sweep, pgmo `CLAUDE.md`, `docs/verification.md`.

**Exit:** `Databases`, `Schemas`, `Relations` (tables/views/matviews/foreign/partitioned), `Functions` read live on pg15–pg18; sweep clean on pg15.

### P4 [pgmo] Object model

Reads first (P4.1–P4.12), writes after (P4.13). Every family: `XByName`
(catalog read) + `XRef` (lookup-free handle) + `CreateX(ctx, CreateXRequest)`
+ handle methods for writes + `XChanges` for partial alters (gosmo's
conventions, unchanged).

- [x] P4.1 Databases: list, by name, size, owner, encoding, locale/provider, connection limit, template, allow-conn, tablespace, settings (`pg_db_role_setting`), comment. Done 2026-11-21: pgmo `database.go` — `Server.Databases(ctx, ObjectFilter)` (name criteria pushed down; no schema/system notion), `DatabaseByName` (exact, `ErrNotFound`), `DatabaseRef` (lookup-free), `Database.Server()`/`IsInvalid()` (`datconnlimit = -2`). Fields: `OID`, `Name`, `Owner`, `Encoding`, `LocaleProvider` (catalog letter, `String()`; for collations too), `Collate`, `CType`, `Locale` (`daticulocale` → `datlocale` 17), `ICURules` (16+), `CollationVersion`, `IsTemplate`, `AllowConnections`, `ConnectionLimit`, `Tablespace`, `Settings []ParameterSetting` (`setrole = 0` only; role-in-database settings are P4.2's), `Comment`. One read through the Server's own database (`pg_database` is shared; template0 takes no connections). `Database.Size(ctx)` on demand, not a listing column (the server walks the files): through `pg_database` by bound name, so missing → `ErrNotFound`; no `CONNECT` and no `pg_read_all_stats` → the server's 42501. First gated read: `testdata/version_gates/database.sql`. `Database` swept (23 calls per role, 0 failed, pg15–pg18). Fixed in pgmotest: an empty text value was encoded as NULL (`Encode` into a nil buffer); `TestEmptyIsNotNull`. Offline `database_test.go`; `TestLiveDatabases` (ICU template with rules on 16+ taking no connections, list setting holding `=`, role-in-database setting excluded, case-only names, builtin provider on 17+, `Size` as four roles) green on pg15–pg18. Mutations: 11 offline, 10 caught, 1 equivalent; `setrole = 0` dropped caught live. Left: pgmo `OPEN-THREADS.md` § Databases.
- [x] P4.2 Roles: attributes, membership (with `ADMIN`/`INHERIT`/`SET` options, 16+), settings, comment, password expiry; predefined roles flagged. Done 2026-11-21: pgmo `role.go` — one principal for gosmo's `Login` and `ServerRole`: `Server.Roles(ctx, ObjectFilter)` (name pushed down; `System` = the predefined roles), `RoleByName` (exact, `ErrNotFound`), `RoleRef` (lookup-free), `Role.Server()`, derived `IsPredefined()` (`OID < 16384`, not 10), `IsBootstrapSuperuser()`, `PasswordExpired(now)`. Fields: `OID`, `Name`, the seven attributes, `ConnectionLimit`, `ValidUntil` (NULL/`infinity` → zero, `-infinity` → `ValidUntilNegativeInfinity`), `Settings` (`setdatabase = 0`), `DatabaseSettings` (role-in-database, P4.1's leftover), `MemberOf`/`Members` as `RoleMembership{Role, Member, Grantor, Admin, Inherit, Set}`, `Comment`. One statement through the Server's own database from `pg_roles` (readable by all, so no password flag — `pg_authid` is superuser-only): settings and both membership directions are parallel `array_agg`s in `LATERAL` subqueries, zipped in Go. Found on the lab: 16+ records a superuser's grant as the bootstrap superuser's and allows one role granted twice by different grantors; 15 can leave a dropped grantor (`LEFT JOIN`, empty name). Before 16 `Inherit` is the member's `rolinherit` (`inheritOption`, a `hasColumnSince` branch — a different column, not a rename) and `Set` is `true`; gated read `testdata/version_gates/role.sql`. The gate-inventory guard now reads `true`/`false` as literals. `Role` swept (27 calls per role, 0 failed, pg15–pg18). Offline `role_test.go`; `TestLiveRoles` (every attribute, settings in every/one database, NOINHERIT member, two grantors on 16+ / dropped grantor on 15, ±infinity, case-only names, bootstrap superuser, `pg_monitor`, `System` both ways, listing identical as a plain role) green on pg15–pg18. Mutations: 14 offline, 13 caught, 1 equivalent; 2 live, both caught. Left: pgmo `OPEN-THREADS.md` § Roles.
- [x] P4.3 Schemas: owner, privileges, default privileges (`pg_default_acl`). Done 2026-11-25: pgmo `schema.go` — `Database.Schemas(ctx, ObjectFilter)` (Name/Schema on `nspname`, System, ExtensionMember pushed down), `SchemaByName` (exact, `ErrNotFound`), `SchemaRef` (lookup-free), `Schema.Database()`; read through the database's own pool (`onDatabase`). Fields: `Origin`, `OID`, `Name`, `Owner` (`public` is `pg_database_owner`'s), `Privileges []PrivilegeGrant{Grantee, Grantor, Privilege, Grantable}` (PUBLIC = `""`), `PrivilegesDefault` (`nspacl IS NULL`), `DefaultPrivileges` (IN SCHEMA entries), `Comment`. pgmo `privileges.go`, for every later family: ACLs read as `aclexplode(COALESCE(acl, acldefault(kind, owner)))` `WITH ORDINALITY` (server's ACL order, never parsed `aclitem` text) in `aclLateral`; `DefaultPrivileges{Role, Schema, ObjectType, Grants}`, `DefaultPrivilegeObjectType` (catalog code, `String()` = ON clause); `Database.DefaultPrivileges(ctx)` reads every entry, database-wide first — one with no `Grants` gives new objects none. Checked on the lab first: identical on pg15 and pg18; the server stores PUBLIC's item ahead of a named grantee's for one GRANT; a GRANT then REVOKE leaves the ACL set. Offline `schema_test.go`; `TestLiveSchemas` (grants with/without GRANT OPTION and to PUBLIC, IN SCHEMA entries by two roles, database-wide incl. an emptied entry, case-only names, never-set vs reset ACL, an adopted extension schema, `public`, System/ExtensionMember, listing identical as a plain role) green on pg15–pg18. Sweep: `sweepSchemas` (33 calls per role, 0 failed, pg15–pg18). 16 mutations, all caught (PUBLIC mapping live only; one after a tightened row). pgmo `ARCHITECTURE.md` § Schemas and privileges; left: pgmo `OPEN-THREADS.md` § Schemas.
- [x] P4.4 Tables: columns (type via `format_type`, default, identity, generated, collation, storage, statistics target, not-null), constraints (PK, unique, FK, check, exclusion; deferrable; validated), indexes (`pg_get_indexdef`, method, partial predicate, `INCLUDE`, validity), triggers, policies (RLS), partitions (bounds, parent, default), inheritance, storage params (`reloptions`), persistence (unlogged/temp), comment, privileges, row estimate (`reltuples`), sizes. Done 2026-11-25: pgmo `table.go` — `Database.Tables(ctx, ObjectFilter)` (relkind `r`/`p`, partitions included; Name/Schema/System/ExtensionMember pushed down), `TableByName(ctx, schema, name)` (exact; empty schema `ErrSchemaRequired`; a view/sequence `ErrNotFound`), `TableRef` (lookup-free); `Table` fields: `Origin`, `OID`, `Schema`, `Name`, `Owner`, `Kind` (`RelationKind`, every relkind), `Persistence`, `IsPartition`, `PartitionKey` (`pg_get_partkeydef`), `PartitionBound`, `Parents []ObjectName` (`inhseqno` order), `Tablespace`, `Options` (reloptions + TOAST's as `toast.*`), `RowSecurity`/`ForceRowSecurity`, `RowEstimate` (`reltuples`, -1 never analyzed), `Privileges`/`PrivilegesDefault`, `Comment`. Parts on demand, keyed by OID (`TableRef` → `ErrHandleNotLoaded` before sending): `Columns` (`table_column.go`: type from `format_type` qualified outside `pg_catalog` whatever the path, default vs generation expression, identity, generated incl. virtual 18, explicit collation only, storage, statistics target, local/inherited, column ACL, comment), `Constraints` (`table_constraint.go`: `pg_get_constraintdef`, key/referenced columns, deferrable, validated, `Enforced` — `conenforced` 18 gated, golden `constraint.sql` — inheritance, enforcing index, FK actions/match; 18's NOT NULL rows listed; constraint triggers not), `Indexes` (`index.go`), `Triggers` (`trigger.go`: `tgtype` decoded, `UPDATE OF` columns, enabled state, constraint flags, inherited; internal FK triggers not read), `Policies` (`policy.go`), `Children` (partitions with bounds / INHERITS children, detach-pending), `Size` (`pg_table_size`/`pg_indexes_size`/`pg_total_relation_size`, any role). Found on the lab: `pg_get_expr`/`pg_get_constraintdef`/`pg_get_triggerdef` (function names) and `format_type` follow the session's `search_path` (`nextval('s')` vs `'app.s'`) — structured fields are qualified, rendered text left as the server gives it (P5 must render under a fixed path); `attstattarget` is `int4` on 15–16 and nullable `int2` from 17 (`COALESCE(…, -1)` reads both); 18 stores NOT NULL in `pg_constraint`. Offline `table_test.go`; `TestLiveTables` (see pgmo `ARCHITECTURE.md` § Tables) green on pg15–pg18; `Table` swept (50 calls per role, 0 failed, pg15–pg18). 30 mutations: 29 caught (8 live only, one of them after the fixture's parents were put in two schemas), 1 equivalent (an array's element-type namespace join, removed as redundant). Left: pgmo `OPEN-THREADS.md` § Tables.
- [x] P4.5 Views and materialized views: definition (`pg_get_viewdef`), columns, `WITH CHECK OPTION`, security barrier/invoker, matview populated flag. Done 2026-11-25: pgmo `view.go` — two types, as two statements and two OE folders: `Database.Views`/`ViewByName`/`ViewRef` (relkind `v`) and `Database.MaterializedViews`/`MaterializedViewByName`/`MaterializedViewRef` (relkind `m`); each by-name read finds its own kind alone (a table/view/matview of the name is `ErrNotFound` to the others), empty schema `ErrSchemaRequired`; listings take the tables' filter (`tableFilterColumns` renamed `relationFilterColumns`). `View`: `Origin`, `OID`, `Schema`, `Name`, `Owner`, `Definition` (`pg_get_viewdef(oid)`, non-pretty as `pg_dump`), `CheckOption` (`ViewCheckOption`: `""`/`local`/`cascaded`), `SecurityBarrier`, `SecurityInvoker`, `Options` (reloptions as stored), `Privileges`/`PrivilegesDefault`, `Comment`. `MaterializedView`: the same identity/definition/ACL/comment plus `Populated` (`relispopulated`), `Tablespace`, `Options` (+ TOAST's as `toast.*`), `RowEstimate`. Parts by OID with the tables' own queries (a Ref → `ErrHandleNotLoaded` before sending): `View.Columns`, `MaterializedView.Columns`/`Indexes`/`Size`. Found on the lab first (pg15, pg18): reloptions keep a boolean as written (`on`, `1`, `true`), so the security flags are cast `::boolean` server-side from `pg_options_to_table`; `WITH LOCAL CHECK OPTION` is stored as `check_option=local`; `pg_get_viewdef` follows the session's `search_path` (`FROM t` vs `FROM app.t`) like every rendered expression in P4.4. Offline `view_test.go`; `TestLiveViews` (flags written as `on`/`1` with a cascaded check option, a local check option over a view, a column default and grant, PUBLIC grant, comments, a case-only name, an extension member with an extension type, `information_schema` as system, a `WITH NO DATA` matview with its own and TOAST parameters, a populated analyzed one with a unique index, the definition under two paths, by-name reads refusing other kinds, Refs refused, listings + parts identical as a plain role) green on pg15–pg18. Sweep: `View`/`MaterializedView` swept types, `sweepViews` (64 calls per role, 0 failed, pg15–pg18). 16 mutations: 14 caught, 1 more after an added assertion (the tablespace column), 1 equivalent; one of them (listing order) caught offline only. pgmo `ARCHITECTURE.md` § Views and materialized views; left: pgmo `OPEN-THREADS.md` § Views.
- [x] P4.6 Functions, procedures, aggregates: language, arguments, return type, volatility, strictness, `SECURITY DEFINER`, `search_path` setting, parallel safety, cost/rows, body (`pg_get_functiondef`); C functions show `AS 'obj','sym'`. Done 2026-11-25: pgmo `routine.go` — three types, as three statements and three OE folders: `Database.Functions`/`FunctionByName`/`FunctionRef` (prokind `f`, `w`), `Procedures`/`ProcedureByName`/`ProcedureRef` (`p`), `Aggregates`/`AggregateByName`/`AggregateRef` (`a` with `pg_aggregate`), each embedding `Origin` and `RoutineIdentity`; by-name reads take `args []OID` and share `routineByName`'s overload rule (new `pickOverload`: nil → unique in the family or `ErrAmbiguous` naming each `Signature`), another family's routine `ErrNotFound`; `Database.RoutineByName` exports the any-kind lookup; a Ref takes argument type names, for writes. Fields: `Owner`, `Language`, `Arguments []RoutineArgument{Mode, Name, TypeOID, Type, Default}` (every argument incl. OUT/TABLE; `ArgumentMode.IsInput`; defaults by `pg_get_function_arg_default`), `ReturnType`/`ReturnsSet`/`Result`, `Volatility`, `Strict`, `SecurityDefiner`, `Leakproof`, `Parallel`, `Cost`, `Rows`, `Settings` (proconfig, `search_path` among them), `SupportFunction`, `ObjectFile` (probin), `SQLStandardBody`, ACL (`acldefault('f')`), `Comment`; a procedure the subset CREATE PROCEDURE takes; an aggregate its kind, direct arguments, every support function (`ObjectName`), state types/spaces, final extra/modify, initial conditions (with `Has…`, empty ≠ none), `SortOperator` as `OPERATOR(schema.op)`. Bodies on demand (`docs/decisions.md`): `Function.Body`/`Procedure.Body` → `RoutineBody{Source, Definition}` (`prosrc`, `pg_get_functiondef`; C ends `AS 'obj', 'sym'`) — a listing of pg15's own functions would carry 577 KB. Checked on the lab first: `pg_proc`/`pg_aggregate` identical on 15 and 18 (no gate); `proargtypes` = the IN/INOUT/VARIADIC inputs for every routine (OUT of a procedure excluded), so the identity's type names are derived from `Arguments` and checked. Found on pg15/pg18: the first form (a `LATERAL` per routine, a scalar subquery per type name, `obj_description`, `originColumns`' extension subquery) listed pg_catalog's functions in **5 s** — estimate 1.3 M over `jit_above_cost`, 4 s of JIT compilation; rewritten as joins (`typeName`/`typeJoins` in `identity.go`, now also `routineIdentityColumns`'; `originJoin`/`originJoinColumns` in `system_objects.go`; `procedureJoin`; one grouped argument read per family, narrowed to `$2` by name): estimate 7.8 k, 0.2–0.35 s for ~3,200 functions, by-name ~20 ms (aggregate ~60 ms, planning). Rule added to pgmo `CLAUDE.md` § Conventions. Rendered text (`Result`, `IdentityArguments`, `Default`, the definition) follows the session's `search_path`; structured names do not. Offline `routine_test.go`; `TestLiveRoutines` (overloads with DEFAULT/VARIADIC/OUT/TABLE over an enum array and an odd-named composite, every attribute, SQL-standard bodies, SUPPORT, grants, case-only name, citext's C function, `row_number` as window, PL/pgSQL and BEGIN ATOMIC procedures, moving/SORTOP/ordered-set aggregates and pg_catalog's hypothetical `rank`, family refusals, path-independence, a replayed `Signature`, **every routine of the database** matching `routineIdentityColumns`, plain-role listings + bodies identical) and `TestLiveRoutineIdentity` green on pg15–pg18. Sweep: `Function`/`Procedure`/`Aggregate` swept types, `sweepRoutineFamilies` (79 calls per role, 0 failed, pg15–pg18). 24 mutations: 23 caught (6 live only), 1 survivor (`proleakproof` ↔ `proisstrict`) caught after a pinned fragment and a LEAKPROOF-not-STRICT fixture. pgmo `ARCHITECTURE.md` § Routines; left: pgmo `OPEN-THREADS.md` § Routines.
- [x] P4.7 Sequences (`pg_sequences`), owned-by column. Done 2026-11-26: pgmo `sequence.go` — `Database.Sequences(ctx, ObjectFilter)` (kind `S` + `pg_sequence`; `relationFilterColumns`; identity sequences and every session's temporary ones listed, the latter `IsSystem`), `SequenceByName` (exact; empty schema `ErrSchemaRequired`; a table/view `ErrNotFound`), `SequenceRef` (lookup-free), `Sequence.Database()`/`QualifiedName()`/`IsOwned()`. Fields: `Origin`, `OID`, `Schema`, `Name`, `Owner`, `Persistence`, `DataType` (`format_type(seqtypid)`), `Start`, `Increment`, `MinValue`, `MaxValue`, `Cache`, `Cycle` (all `int64`: no decimal sequences), `OwnedBy`/`OwnedByColumn`/`Identity` (the one `pg_depend` row on a column, deptype `'a'` or `'i'`), `Privileges`/`PrivilegesDefault` (`acldefault('s')`), `Comment` — joins, not a subquery per row (estimate ~1.2 k, 0.15 s over 3,000 sequences). Found on the lab first: `pg_sequence_last_value` without SELECT/USAGE raises 42501 on pg15 but answers NULL on pg18, answers NULL for another session's temporary sequence on both, and NULL also means "not called" — so the last value is not a listing field (it would differ by role and could not tell the cases apart) but `Sequence.LastValue(ctx) (value, called, err)` on demand (`docs/decisions.md`): guards read first, the function called only past them; no privilege → `ErrDefinitionHidden` (+`ErrUnsupported`), another session's temporary / unlogged on a standby → `ErrUnsupported`, dropped → `ErrNotFound`, Ref → `ErrHandleNotLoaded`. The value is the stored one, which `CACHE` runs ahead of. Offline `sequence_test.go`; `TestLiveSequences` (defaults, descending smallint CYCLE with bounds/CACHE, serial/identity/OWNED BY against `pg_get_serial_sequence`, unlogged, case-only name, extension member, another session's temp, grants and a never-set ACL, every sequence equal to `pg_sequences`, last value through `nextval`/`setval` both ways/`RESTART`, each refusal, listing identical as a plain role with privilege-following last values) green on pg15–pg18. Sweep: `Sequence` swept type, `sweepSequences` (85 calls per role, 0 failed, pg15–pg18). 14 mutations, all caught offline; live 11, the other three: a default-ACL survivor caught after an added assertion, the standby guard (no lab standby), the SQL other-temp guard equivalent on 15–18. pgmo `ARCHITECTURE.md` § Sequences; left: pgmo `OPEN-THREADS.md` § Sequences.
- [x] P4.8 Types: domains (constraints), enums (labels in order), composite, range/multirange, base types (read-only). Done 2026-11-26: pgmo `type.go`, `domain.go` — two types, as two statements and two OE folders (Types, Domains), both from `pg_type` through the database's pool with one filter (`typeFilterColumns`). `Database.Types`/`TypeByName`/`TypeRef`: every kind but a domain (`TypeKind` base/composite/enum/pseudo/range/multirange); left out, as psql's `\dT`, the implicit arrays (`_name`) and relations' row types; a multirange is listed. Fields: `Origin`, `OID`, `Schema`, `Name`, `Owner`, `Kind`, `Category` (`TypeCategory`), `Preferred`, `Shell` (`CREATE TYPE name;`, stored as a pseudo-type), the eight support functions as `ObjectName`s, `InternalLength`, `PassedByValue`, `Alignment` (`TypeAlignment`), `Storage`, `Delimiter`, `Element`, `Default`/`HasDefault`, `Collatable`, `Labels` (by `enumsortorder`), `Attributes []TypeAttribute{Name, TypeOID, Type, Collation}`, the range's `Subtype`/`SubtypeOperatorClass`/`Collation`/`Canonical`/`SubtypeDiff`/`Multirange`, a multirange's `Range`, ACL (`acldefault('T')`), `Comment`. `Database.Domains`/`DomainByName`/`DomainRef`: `BaseTypeOID`/`BaseType` (with its modifier, qualified whatever the path: `typeNameWithModifier`, now also `columnTypeName`'s), `NotNull`, `Default` (`pg_get_expr(typdefaultbin)`, as pg_dump), `Collation` (only when not the base's), `Constraints []DomainConstraint{Name, Kind, Definition, Validated}`, ACL, `Comment`. Enum labels, composite attributes and domain constraints are grouped reads joined by OID, not a subquery per row: pg_catalog's 107 types estimate ~1.3 k, ~40 ms + ~65 ms planning. Checked on the lab first: `pg_type`/`pg_range`/`pg_enum` identical on 15–18 (no gate). **Found on the lab: from 17 a domain's NOT NULL is also a named `pg_constraint` row** (contype `n`, `d_not_null` or the name given; on 15–16 the name is lost), so `Constraints` holds it there while `NotNull` reads alike everywhere; a domain over a domain copies the base's default but not its NOT NULL or constraints. Offline `type_test.go`, `domain_test.go`; `TestLiveTypes` (enum sort order ≠ creation, empty enum/composite, dropped attribute, attribute collation/modifiers/array/domain types, ranges with a diff function, a collation and a named multirange, citext, a shell type, pg_catalog's int4range/point/box/varchar/text/anyelement, what is no Type refused, **every `pg_type` row accounted for**, identical under a `search_path` holding app and as a plain role) and `TestLiveDomains` (collation, default, NOT NULL both ways, NOT VALID CHECK, over a domain, over an enum array with a function default rendered per path, information_schema's as system, case-only name, grants, plain role) green on pg15–pg18. Sweep: `Type`/`Domain` swept types, `sweepTypes` (103 calls per role, 0 failed, pg15–pg18). 26 mutations: 25 caught (3 live only until offline fragments pinned them; a default-ACL survivor caught after an added assertion), 1 equivalent (`NOT attisdropped`: the inner join to `pg_type` already drops a dropped attribute). pgmo `ARCHITECTURE.md` § Types and domains; left: pgmo `OPEN-THREADS.md` § Types and domains.
- [x] P4.9 Triggers and event triggers. Done 2026-11-26: pgmo `trigger.go`, `event_trigger.go` — two families, gosmo's `Trigger` and `DatabaseTrigger`. **Triggers**, a table's part since P4.4, became a database family: `Database.Triggers(ctx, ObjectFilter)` (tables, partitioned tables, views, foreign tables; partitions' inherited ones; never `tgisinternal`), `TriggerByName(ctx, schema, table, name)` (a trigger has no schema: unique on its relation, DDL names it `name ON schema.relation`; `ErrSchemaRequired`, exact names), `TriggerRef`, `View.Triggers` and `Table.Triggers` on one select narrowed by `tgrelid` (`relationTriggers`). `Trigger` gained `Database()`, `QualifiedTable()`, `Origin` (the relation's: a trigger cannot be an extension member; the filter's Schema/System/ExtensionMember are the relation's, Name the trigger's), `Schema`/`Table`/`TableKind`, `Arguments` (TG_ARGV), `OldTable`/`NewTable` (REFERENCING), `HasCondition`. **Event triggers**: `Database.EventTriggers`/`EventTriggerByName`/`EventTriggerRef` from `pg_event_trigger`: `Origin` (`IsSystem` = `oid < 16384`, none exists; extension membership on the new `catalogEventTrigger`), `OID`, `Name`, `Owner`, `Event` (`EventTriggerEvent`, `login` 17+ — a value, no gate), `Function`, `Enabled` (`TriggerEnabled`, shared), `Tags` (stored upper case, nil = every command), `Comment`; no schema, readable by every role. Checked on the lab first: `pg_trigger`/`pg_event_trigger` identical on 15–18. Found on the lab: `tgargs` is NUL-terminated bytes `convert_from` refuses whole, so it is split server-side as escape-encoded text (every `\\` rewritten `\134`, so only a real NUL reads `\000`), each piece converted from the database's encoding — verified against a Go split of the raw bytes, a LATIN1 database and `standard_conforming_strings` off; the first form (`generate_series` over the bytes) cost 15 per trigger, ~52 k over 3,000 (6,000 would cross `jit_above_cost`), the `unnest` form ~5–6 k over 6,000, a relation's read ~100 with `tgrelid` pushed into both grouped joins; `pg_get_expr(tgqual)` refuses a WHEN over OLD and NEW, so the condition stays in `Definition` (`HasCondition` flags it); `pg_get_triggerdef` renders argument literals by `standard_conforming_strings` (off doubles a backslash). Offline `trigger_test.go`, `event_trigger_test.go`; `TestLiveTriggers` (UPDATE OF out of table order with WHEN and REPLICA, tricky arguments, transition tables, DISABLE, comment, case-only name, foreign-key triggers left out by name too, constraint trigger, view INSTEAD OF and statement triggers, inherited, foreign table, extension member table, every non-internal `pg_trigger` row once, filters, again under `standard_conforming_strings` off and as a plain role, a LATIN1 database) and `TestLiveEventTriggers` (every event, login on 17+, tags, ENABLE ALWAYS/DISABLE, extension member, case-only name, matched to `pg_event_trigger`, plain role identical, none from another database) green on pg15–pg18; `TestLiveTables`/`TestLiveViews` green with the new fields. Sweep: `Trigger`/`EventTrigger` swept types, `sweepTriggers` (111 calls per role, 0 failed, pg15–pg18). 25 mutations, all caught (4 live only; UPDATE OF's order after the fixture put its columns out of table order). pgmo `ARCHITECTURE.md` § Triggers and event triggers; left: pgmo `OPEN-THREADS.md` § Triggers and event triggers.
- [x] P4.10 Extensions: installed (version, schema, relocatable), available (`pg_available_extensions`, `pg_available_extension_versions`), objects owned. Done 2026-11-26: pgmo `extension.go` — three reads through the database's own pool, identical for every role (`pg_extension` readable by all; both availability functions executable by PUBLIC, checked on pg15/pg18). **Installed**: `Database.Extensions(ctx, ObjectFilter)` (Name; Schema = where its objects are; System = `oid < 16384`, plpgsql alone; ExtensionMember true keeps none — an extension is no other's member), `ExtensionByName` (exact; available-but-not-installed is `ErrNotFound`), `ExtensionRef`; `Extension.Database()`/`QualifiedName()` (no schema). Fields: `Origin`, `OID`, `Name`, `Owner`, `Schema`, `Version`, `Relocatable`, `DefaultVersion` (`pg_available_extensions()` joined by name; empty when the control file is gone), `Requires` (`pg_depend` deptype `'n'` between extensions), `ConfigTables []ExtensionConfigTable{Table, Condition}` (`extconfig` × `extcondition` by `ROWS FROM (unnest, unnest) WITH ORDINALITY` — multi-argument `unnest` is grammar that exists only unqualified), `Comment`; cost ~51. **Members**: `Extension.Members(ctx)` → `[]ExtensionMember{Catalog, OID, Type, Identity}` from `pg_depend` deptype `'e'` + `pg_identify_object`, by type then identity; a Ref → `ErrHandleNotLoaded`; a dropped extension has none. Members are named, not read (`docs/decisions.md`). Found on the lab: `pg_identify_object`'s `schema`/`name` come back quoted (`"E s"`), so only its path-independent `identity` is read; **from 17 an extension type's implicit array is a member** (`"E s".earth[]`; 15–16 record none). **Available**: `Database.AvailableExtensions(ctx, ObjectFilter)` (Name only) / `AvailableExtensionByName` → `AvailableExtension{Name, DefaultVersion, InstalledVersion, Comment, Versions []AvailableExtensionVersion{Version, Installed, Superuser, Trusted, Relocatable, Schema, Requires, Comment}}`, both views joined and grouped in Go; a Database method because `Installed` is the database's. Versions are opaque to PostgreSQL and come in directory order (pg18: citext 1.8, 1.4, 1.6, 1.7, 1.5), so they are sorted by `compareExtensionVersions` (digit runs as numbers, a prefix first; total). Offline `extension_test.go`; `TestLiveExtensions` (plpgsql, cube + earthdistance requiring it in `"E s"`, citext 1.5 below the default with a comment and an ADDed table and function; listing matched to `pg_extension` and the defaults to `pg_available_extensions`; filters; members matched to `pg_depend` + `pg_identify_object` and identical under a `search_path` holding `"E s"`; the array-type finding pinned by version; the available listing matched to both views; plain role identical; another database with plpgsql alone; a dropped extension's members; `ConfigTables` against the connected database's `pg_cron` — no fixture can call `pg_extension_config_dump`) green on pg15–pg18. Sweep: `Extension` swept type, `sweepExtensions` (119 calls per role, 0 failed, pg15–pg18). 30 mutations: 29 caught, all offline (grouping by name after the fixture gave two neighbours one comment), 1 equivalent (an empty `Requires` set to nil — `array_agg` never yields one; removed). pgmo `ARCHITECTURE.md` § Extensions; left: pgmo `OPEN-THREADS.md` § Extensions.
- [x] P4.11 Tablespaces (location, size, options), collations, text search configurations/dictionaries/parsers/templates, procedural languages, casts, operators (read + script only). Done 2026-11-27 (reads; scripting is P5's, tablespace writes P4.13.3): six families, nine types, each a listing pushing its `ObjectFilter` down, an exact by-name read and a lookup-free Ref, the same for every role. pgmo `tablespace.go` — `Server.Tablespaces`/`TablespaceByName`/`TablespaceRef` (shared catalog, the Server's connection; `IsSystem` = `oid < 16384`; never a member) with `Location` (`pg_tablespace_location`; `pg_tblspc/<oid>` for an in-place one), `Options` (`spcoptions`), ACL, comment (`pg_shdescription`), and `Tablespace.Size(ctx)` on demand (42501 unless CREATE, `pg_read_all_stats` or the session database's default). `collation.go` — `Database.Collations`/`CollationByName`/`CollationRef`: provider (new `LocaleProviderDefault`), deterministic, encoding (empty for any), libc `Collate`/`CType`, `Locale` (`colliculocale` → `colllocale` 17), `ICURules` (16+), `Version`; gated, golden `collation.sql`; the by-name read picks the database-encoding row before the any-encoding one, as the server does. `text_search.go` — `TextSearchParsers`, `TextSearchTemplates`, `TextSearchDictionaries`, `TextSearchConfigurations` with `…ByName(ctx, schema, name)`/`…Ref`; a configuration's `Mappings` (token alias → dictionaries in order) in the same statement, `ts_token_type` called once per parser. `language.go` — `Languages`/`LanguageByName`/`LanguageRef` (procedural, trusted, handler/inline/validator, USAGE ACL; internal, c, sql, plpgsql are `IsSystem`). `cast.go` — `Casts`/`CastByTypes(ctx, source, target OID)`/`CastRef(source, target string)`, `Signature()` `(s AS t)`; no name or schema, so only System and ExtensionMember filter. `operator.go` — `Operators`/`OperatorByName(ctx, schema, name, left, right OID)`/`OperatorRef(schema, name, left, right string)`, `Signature()` `schema.op (left, right)` with NONE; shell operators read with no function. Found on the lab: `CREATE TYPE … AS RANGE` adds a user cast of its own (range → multirange, deptype `'i'`); `regoperator` omits `pg_catalog.` even under an empty `search_path`. Costliest listing (operators, ~800) planned at ~890. Offline one test file per source; live `TestLiveTablespaces` (in-place tablespace via `allow_in_place_tablespaces`, size refusals by role) and `live_catalog_objects_test.go` (`TestLiveCollations`, `TestLiveTextSearch` — every mapping matched to `pg_ts_config_map` × `ts_token_type`, `TestLiveLanguages`, `TestLiveCasts`, `TestLiveOperators` — every `Signature` matched to `regoperator`; each listing matched to its catalog, identical as a plain role and under a `search_path` holding the fixture schema) green on pg15–pg18. Sweep: nine swept types, `sweepTablespaces`/`sweepCatalogObjects`/`sweepTextSearch` (149 calls connected, 148 plain, 0 failed, pg15–pg18); `-short` live suite green on pg15 and pg18. 32 mutations, all caught offline. pgmo `ARCHITECTURE.md` § Tablespaces, collations, text search, languages, casts, operators; left: pgmo `OPEN-THREADS.md` § the same.
- [x] P4.12 FDW: wrappers, foreign servers, user mappings (options without secrets for non-owners), foreign tables. Done 2026-11-27 (reads; writes not yet in P4.13's list — pgmo `OPEN-THREADS.md`): four families, each a listing pushing its `ObjectFilter` down, an exact by-name read and a lookup-free Ref, read through the database's own pool. Checked on the lab first: `pg_foreign_data_wrapper`, `pg_foreign_server`, `pg_user_mapping`, `pg_foreign_table` and the `pg_user_mappings` view identical on 15 and 18 — no gate. pgmo `foreign_data.go` — `Database.ForeignDataWrappers`/`ForeignDataWrapperByName`/`ForeignDataWrapperRef` (`Origin`: `IsSystem` = `oid < 16384`, none; postgres_fdw's an extension member, new `catalogForeignDataWrapper`; `Handler`, `Validator` as `ObjectName`s, `Options`, ACL USAGE `acldefault('F', …)`, comment) and `ForeignDataWrapper.Servers(ctx)` (keyed by name, works on a Ref); `ForeignServers`/`ForeignServerByName`/`ForeignServerRef` (`Wrapper`, `Type`, `Version`, `Options`, ACL `acldefault('S', …)`, comment, extension membership on new `catalogForeignServer`) and `ForeignServer.UserMappings(ctx)`; `UserMappings`/`UserMappingByName(ctx, server, user)`/`UserMappingRef` (`""` = PUBLIC; `IsPublic`, `Signature()` → `FOR role SERVER srv`; never system or a member: System/ExtensionMember true keep none). **User mappings come from the `pg_user_mappings` view** — `pg_user_mapping` is superuser-only — which shows options only to the mapped role with USAGE on the server (or owner membership), to the owner's members for PUBLIC's, and to a superuser; `OptionsHidden` restates that condition over `pg_roles` so "withheld" is told from "none" (`docs/decisions.md`). `foreign_table.go` — `ForeignTables`/`ForeignTableByName`/`ForeignTableRef` (`pg_class` kind `f` + `pg_foreign_table` + server: `Server`, `Options`, `IsPartition`, `PartitionBound`, `Parents`, ACL, comment; relation filter columns) with `Columns`, `Constraints` (CHECK; NOT NULL rows and NOT ENFORCED from 18), `Triggers` on a table's queries; a Ref's parts refused. `Column.FDWOptions` (`attfdwoptions`) on every relation's columns. Listings planned under 460. Offline `foreign_data_test.go`, `foreign_table_test.go`; `TestLiveForeignData` (wrapper with an `=` in an option, servers with case-only twin names, one an extension member owned by a non-superuser, five mappings read as superuser, plain role, mapped role and server owner — each option matched to `pg_user_mappings` as that role and `OptionsHidden` exactly where it withholds held options; foreign table with table/column options, CHECK, NOT NULL, trigger, grant, a partition and an inheriting one; identical as a plain role) green on pg15–pg18. Sweep: four swept types, `sweepForeignData` (fixture gained a server comment, PUBLIC's mapping, table/column options and a CHECK; 171 calls connected, 170 plain, 0 failed, pg15–pg18); `-short` live suite green on pg15 and pg18. 20 mutations: 19 caught offline, 1 (the version handed to the constraint read) survived until an offline 17/18 check and the live NOT ENFORCED constraint were added. pgmo `ARCHITECTURE.md` § Foreign data; left: pgmo `OPEN-THREADS.md` § Foreign data.
- [ ] P4.13 Writes (each with an offline exact-statement test in `script_*_write_test.go` and a live create→exercise→drop test)
  - [x] P4.13.1 Database create/drop (`WITH (FORCE)` opt-in)/rename/owner/settings. Done 2026-11-27: pgmo `database_write.go` — `Server.CreateDatabase(ctx, CreateDatabaseRequest)` (every CREATE DATABASE option as its own field, written only when set: `Owner`, `Template`, `Encoding`, `Strategy` (`DatabaseStrategyWALLog`/`FileCopy`), `LocaleProvider`, `Locale`, `Collate`, `CType`, `ICULocale`, `ICURules` 16+, `BuiltinLocale` and the builtin provider 17+ — `ErrUnsupportedVersion` before sending, new statement gate "ICU tailoring rules" probed through `CREATE COLLATION` since `CREATE DATABASE` cannot run in the probe's transaction — `Tablespace`, `AllowConnections`/`ConnectionLimit`/`IsTemplate`; read back by `DatabaseByName`), `Database.Drop(ctx, DropDatabaseOptions{Force})`, `Rename`, `SetOwner`, `SetTablespace`, `Alter(ctx, DatabaseChanges)` (connection options in one `WITH`, empty sends nothing), `SetParameter(ctx, name, values...)` (each value a literal, several = a list's elements), `ResetParameter`, `ResetAllParameters`; renames, owner, tablespace, options mirrored through `setIfApplied`, settings not (the server canonicalises). Checked on the lab first: CREATE/DROP/SET TABLESPACE refuse a transaction block (25001), RENAME/OWNER/WITH/SET/RESET do not; the Server's own database cannot be dropped, renamed or moved (55006/0A000) — refused here with `ErrInvalidRequest`. `releaseDatabase` (`database_pools.go`) closes pgmo's own idle pool on the database before DROP/RENAME/SET TABLESPACE, which otherwise fail with 55006 after any read through `DatabaseQuerier` (caught live with the release removed); a pool in use is left. `ParameterSetting.Values()` splits a `GUC_LIST_QUOTE` parameter's stored text as pg_dump's `SplitGUCList` (the flag is not in SQL: pg_dump's list of built-ins), so a stored setting writes back identically. Offline `script_database_write_test.go` (the first `script_*_write_test.go`: every statement whole, quote-hostile names and literals), `database_write_test.go` (refusals sending and capturing nothing, gates, InTransaction, mirroring, read-back, pool release, `Values`); 32 mutations, all caught. `TestLiveDatabaseWrites` (ICU database with every option read back; the captured statement run by hand makes the same database, builtin on 17+; rename/tablespace right after a pooled read; five parameters round-tripped through `Values`; drop refused with a session connected, forced past it) green on pg15–pg18; gate, sweep and `-short` live suite green on pg15 and pg18. pgmo `ARCHITECTURE.md` § Database writes; left: pgmo `OPEN-THREADS.md` § Databases.
  - [x] P4.13.2 Role create/alter/drop, grant/revoke membership, passwords (P2.3.3). Done 2026-11-27: pgmo `role_write.go` — `Server.CreateRole(ctx, CreateRoleRequest)` (embedded `RoleAttributes` — a `*bool` per attribute written `X`/`NOX` only when set, `ConnectionLimit`, `ValidUntil` — plus `Password`, `InRole`/`Members`/`AdminMembers` as IN ROLE/ROLE/ADMIN; pg_dumpall's order; read back by `RoleByName`), `Role.Drop`, `Rename`, `Alter(ctx, RoleAttributes)` (empty sends nothing), `SetPassword` (`alterRolePassword`: SCRAM verifier, `execSecret`), `ClearPassword` (`PASSWORD NULL`), `SetParameter`/`ResetParameter`/`ResetAllParameters` and the `IN DATABASE` forms `SetDatabaseParameter`/`ResetDatabaseParameter`/`ResetAllDatabaseParameters` (values through `parameterAssignment`, now shared with `Database.SetParameter`), `AddMember(ctx, member, MembershipOptions{Admin, Inherit, Set, GrantedBy})`, `RemoveMember(ctx, member, RevokeMembershipOptions{Option, GrantedBy, Cascade})`; attributes, name and reset settings mirrored, memberships not (the server picks the grantor). `ValidUntil`: zero `Time` → `'infinity'`, `ValidUntilNegativeInfinity` → `'-infinity'`, else UTC to the microsecond, years 1–9999. Checked on the lab first (15, 16, 18): 15's GRANT has only `WITH ADMIN OPTION` and a re-grant keeps an admin option; 16+ takes `ADMIN|INHERIT|SET TRUE|FALSE` and a re-grant updates only the options named — so on 15 `Admin` false, `Inherit`, `Set` and revoking INHERIT/SET are `ErrUnsupportedVersion` before sending (existing inventory gate "GRANT role WITH INHERIT/SET"); `GRANTED BY` and `CASCADE` exist on 15; from 16 a `GRANTED BY` role needs ADMIN itself. Everything else the server refuses is left to it (`docs/decisions.md`): predefined role 42939/2BP01, `pg_` name 42939, role holding a privilege 2BP01, cycle 0LP01, session/current user rename 0A000 and drop 55006. Found: **15 lets the bootstrap superuser lose SUPERUSER**, 16+ refuses (0A000) — `role.go`'s `IsBootstrapSuperuser` doc corrected. Offline `script_role_write_test.go` (every statement whole, quote-hostile names/values, 15's forms), `role_write_test.go` (refusals sending and capturing nothing, 16–18 forms, every write on an `InTransaction` transaction, mirroring, read-back), `secretWrites` + `SetPassword` and `CreateRole` with a password; 42 mutations, all caught. `TestLiveRoleWrites` (every attribute + nanosecond expiry + password + three membership lists read back, verifier checked in `pg_authid`; the `WithScriptSecrets` capture run by hand makes the same role and password; three alters read back equal to the mirror; rename keeps the SCRAM password; set/clear password; parameters in every database and one, round-tripped through `Values`; each membership option by release; the server refusals; drop refused while a privilege is held; a rolled-back transaction leaves nothing) green on pg15–pg18; sweep, gates and `-short` live suite green on pg15 and pg18. pgmo `ARCHITECTURE.md` § Role writes; left: pgmo `OPEN-THREADS.md` § Roles (`REASSIGN OWNED`/`DROP OWNED` with P4.14, `COMMENT ON ROLE` with P4.13.3, a SASLprep-vs-pgx warning helper for P8).
  - [ ] P4.13.3 Schema, table (create from request, add/drop/alter column, rename), index (incl. `CONCURRENTLY`, which cannot run in a transaction — refuse under `InTransaction`), constraint, view/matview, function/procedure (`CREATE OR REPLACE`), sequence, type, trigger, extension (create/update/drop), tablespace, comment.
  - [ ] P4.13.4 Privileges: `ApplyPermission` equivalent over every securable kind, default privileges, RLS enable/force and policies.
- [ ] P4.14 Dependencies: `Dependencies`/`Dependents` over `pg_depend`/`pg_shdepend`; search over names and definitions.

**Exit:** every family readable live on pg15–pg18; every write has an offline exact-statement test (mutation-checked) and a live test; `pgmotest` fixtures exist for each read.

### P5 [pgmo] Scripting

- [ ] P5.1 `Scripter`: CREATE / DROP / DROP+CREATE / ALTER per family; `ScriptOptions` (include comments, privileges, owner, `IF EXISTS`/`IF NOT EXISTS`, schema-qualify).
- [ ] P5.2 Prefer server-rendered definitions (`pg_get_viewdef`, `pg_get_functiondef`, `pg_get_indexdef`, `pg_get_constraintdef`, `pg_get_triggerdef`, `pg_get_ruledef`, `pg_get_statisticsobjdef`, `pg_get_partkeydef`, `pg_get_expr`); build only what PostgreSQL has no function for (tables, types, roles, grants).
- [ ] P5.3 `ScriptDatabaseObjects`: dependency-ordered whole-database script; foreign keys after tables; cycles broken as `pg_dump` does.
- [ ] P5.4 **Fidelity oracle**: for a fixture database, compare pgmo's script against `pg_dump --schema-only` after normalising both (restore each into a scratch database and diff `pg_dump` of the results). Record known gaps in `OPEN-THREADS.md`.
- [ ] P5.5 Comment safety (`CommentSafe`/`BlockCommentSafe`) for every name written into a comment; `comment_safe_test.go`.
- [ ] P5.6 `WithScript` everywhere a pgms dialog offers "Script Changes".

**Exit:** round-trip test (script → apply to an empty database → script again → identical) on the fixture database, on pg15 and pg18.

### P6 [pgmo] Monitoring, EXPLAIN, maintenance, COPY

- [ ] P6.1 Activity: sessions (`pg_stat_activity`), locks (`pg_locks` joined to relations), blocking tree (`pg_blocking_pids`), cancel/terminate.
- [ ] P6.2 Statistics views: `pg_stat_database`, `pg_stat_user_tables`/`_indexes`, `pg_statio_*`, `pg_stat_io` (16+), `pg_stat_bgwriter` / `pg_stat_checkpointer` (17+), `pg_stat_wal`, `pg_stat_archiver`, `pg_stat_progress_*`; counters differenced by the caller (pgms `internal/activity`).
- [ ] P6.3 `pg_stat_statements`: detect (installed in *this* database and preloaded), top queries by total/mean time, calls, rows, shared/temp blocks, reset (`pg_stat_statements_reset`).
- [ ] P6.4 Server log: `pg_ls_logdir()`, `pg_read_file` with offset/length, `pg_current_logfile()`; parse `stderr`/`csvlog`/`jsonlog` formats.
- [ ] P6.5 EXPLAIN: `Explain(ctx, sql, ExplainOptions{Analyze, Buffers, Verbose, Settings, WAL, Timing, Summary, GenericPlan (16+), Memory (17+), Serialize (17+)})` returning the parsed JSON plan; ANALYZE of a writing statement runs inside a rolled-back transaction unless the caller opts out.
- [ ] P6.6 Maintenance: `VACUUM` (FULL, FREEZE, ANALYZE, `INDEX_CLEANUP`, `PARALLEL`), `ANALYZE`, `REINDEX` (`CONCURRENTLY`), `CLUSTER`, `REFRESH MATERIALIZED VIEW [CONCURRENTLY]`; progress through `pg_stat_progress_*`; `amcheck`/`pgstattuple` reads when installed.
- [ ] P6.7 Bulk: `CopyFrom` (rows / `io.Reader` CSV), `CopyTo` (export), with value converters.
- [ ] P6.8 Settings: `pg_settings` with source/pending-restart, `ALTER SYSTEM SET/RESET`, `pg_reload_conf()`.

**Exit:** each read live on pg15–pg18 (with `pg_stat_statements` preloaded on at least one cluster — [Lab gaps](#lab-gaps)); EXPLAIN JSON parsed for the plan corpus in `testdata`.

### P7 [pgms] Application shell, configuration, Connect dialog

- [ ] P7.1 Module: `github.com/radix29/pgms`, `go 1.27.4`, require pgmo, tuikit, gotuipic, tcell v3; active `replace => ../pgmo`, `=> ../tuikit`.
- [ ] P7.2 Shared helpers (D11)
  - [ ] P7.2.1 Create `~/go/gokit` (`github.com/radix29/gokit`, MIT, stdlib only): extract `fileutil`, `textenc`, `textutil`, `export`, and `format`'s JSON/XML formatters from gossms at the then-current commit (cite the sha), with their tests.
  - [ ] P7.2.2 pgms requires gokit with an active `replace => ../gokit`, like pgmo and tuikit.
  - [ ] P7.2.3 Propose gossms's switch to gokit (author's approval; a gossms change, not done from pgms).
- [ ] P7.2.4 Copy-and-adapt app-specific code from gossms (cite the sha): `internal/version`, `internal/config` (incl. AES-GCM `pgms.key`), `emergency_save`, `safego`/`postAndWake`/`latest` usage.
- [ ] P7.3 `cmd/pgms/main.go`: `selectMode` (no argument → TUI; `--version`; anything else → "command line not available yet" until P16).
- [ ] P7.4 App frame: menu bar, toolbars, panel manager, status bar, dialog stack, F1 help (keyboard reference — the same bindings as goSSMS wherever the action exists), Tools > Options, themes.
- [ ] P7.5 Connect dialog: History (30 entries + named profiles), Connection Properties tab (Host, Port, Database, User, Password, Remember Password, SSL mode, root certificate, Service), Connection String tab (URI / keyword-value), Custom Properties (`key=value`, runtime parameters), libpq file fallback (D7).
- [ ] P7.6 `internal/db`: `config.Connection` → `pgmo.ConnectionOptions`, per-role `application_name`, capability probe (P2.4) cached on the connection, keyed single-flight (`flight.go`).

**Exit:** pgms starts, connects to all four lab clusters (service name and typed fields), shows an empty explorer root per connection; tmux-driven checks in `docs/verification.md` pass.

### P8 [pgms] Object Explorer, Details, Properties

- [ ] P8.1 Tree layout (D13: one server node, lazy per-database pools): Server → Databases → *db* → Schemas → *schema* → Tables / Views / Materialized Views / Foreign Tables / Functions / Procedures / Aggregates / Sequences / Types / Domains; *db* → Extensions, Event Triggers, Publications, Subscriptions, Foreign Data Wrappers; Server → Roles (Login Roles / Group Roles), Tablespaces, Replication, pg_cron (when installed), Settings.
- [ ] P8.2 Table children: Columns, Constraints, Indexes, Triggers, Policies, Partitions, Rules, Statistics.
- [ ] P8.3 Group by Schema toggle (Alt+G) kept — off means flat `schema.name` lists like goSSMS's default.
- [ ] P8.4 Folder filter, drag-name-into-editor (`"quoted"` only when needed — D14), Details pane with drill-down and charts.
- [ ] P8.5 Properties sheets: Database, Role, Schema, Table (General, Columns, Constraints, Storage, Privileges, Comment), Index, View, Function, Sequence, Extension, Tablespace, Server settings (`pg_settings` grid with source/context/pending restart).
- [ ] P8.6 Permission gate (`internal/tui/gate`): rights are PostgreSQL privileges and role attributes; fail-open on unprobed connections (goSSMS's rule); `docs/db-rules.md`.
- [ ] P8.7 New/Rename/Delete dialogs for every family with writes in P4.13; Delete offers `CASCADE` explicitly, never by default.

**Exit:** every P4 family browsable and its Properties readable; writes exercised live through the built binary in tmux; gate tests green.

### P9 [pgms] Query editor, execution, results

- [ ] P9.1 `internal/sqltext`: PostgreSQL lexer (shares token rules with `pgmo/pgsql.Spans`; a `FuzzLexersAgree` target keeps them equal), statement splitter on `;` (dollar-quote and nested-comment aware), `StatementAt` for Ctrl+Enter.
- [ ] P9.2 `internal/tui/sqledit`: highlighter (PostgreSQL keywords, types, dollar-quoted bodies), smart indent, word rules — through tuikit's editor hooks only.
- [ ] P9.3 `internal/tui/sqlparse`: completion scope (CTEs, aliases, `search_path`), `internal/tui/completion_*` provider over pgmo reads.
- [ ] P9.4 `internal/query` executor: one session per query tab; each statement sent separately (extended protocol) so every result set, command tag (`INSERT 0 5`), notice and error lands in order; transaction state shown in the status bar (`idle`, `in transaction`, `in failed transaction` — `ROLLBACK` hint); cancel (goSSMS's Cancel binding and toolbar button) through pgconn cancel.
- [ ] P9.5 Results: grid / text / file, max fetch rows (cursor-free: stop reading and cancel), cell rendering per type OID (`numeric` exact, `timestamptz` in session zone, `interval`, arrays, `json`/`jsonb` (pretty in Show Value), ranges, `bytea` hex with picture viewer, `uuid`, `inet`, geometric), NULL convention as goSSMS.
- [ ] P9.6 Messages tab: notices with severity, errors with SQLSTATE, `DETAIL`, `HINT`, `CONTEXT`; the error `position` moves the editor cursor to the offending character.
- [ ] P9.7 Export (CSV/TSV/JSON/XML), Format Document (PostgreSQL style), File > Open/Save, recovered tabs.
- [ ] P9.8 Session settings toolbar: database picker (reconnects the tab — no `USE`), `search_path`, `statement_timeout`, autocommit toggle.

**Exit:** a corpus of PostgreSQL scripts (dollar-quoted functions, `DO` blocks, `COPY … FROM STDIN` refused with a message, notices, errors with position) runs identically in pgms and `psql`; lexer fuzzers clean.

### P10 [pgms] Script As, Generate Scripts, maintenance actions

- [ ] P10.1 `internal/scripting`: per family, the verbs offered and their generator over `pgmo.Scripter` (headless, shared later with the CLI).
- [ ] P10.2 Script As ▸ New Query Window / File / Clipboard.
- [ ] P10.3 Generate Scripts… wizard (objects picker, options), with a "use `pg_dump --schema-only`" engine option when the client tool is found.
- [ ] P10.4 Maintenance menu: VACUUM / ANALYZE / REINDEX / CLUSTER / REFRESH with progress (`pg_stat_progress_*`) through `dialogs.Progress`.

**Exit:** every family's Script As output applies cleanly to an empty database on pg15 and pg18.

### P11 [pgms] Activity Monitor, `pg_stat_statements`, log viewer

- [ ] P11.1 `internal/activity`: collectors over P6 reads, differencing, 30-minute store, wait-event categories (`wait_event_type`).
- [ ] P11.2 Dashboards (`internal/tui/dashboard`): Overview (sessions by state, TPS, cache hit, tuples, temp bytes), I/O (`pg_stat_io` on 16+; `pg_statio_*` on 15), Waits, Checkpoints/WAL.
- [ ] P11.3 Processes tab: `pg_stat_activity` grid, blocking tree, cancel / terminate (gated on `pg_signal_backend` or superuser).
- [ ] P11.4 Locks tab; Progress tab (`pg_stat_progress_*`).
- [ ] P11.5 Top queries panel (`pg_stat_statements`), "Show plan" → EXPLAIN of the normalised text (generic plan on 16+).
- [ ] P11.6 Log viewer: server log files, filter, follow mode.

**Exit:** the panel runs 30 minutes against a `pgbench` load on pg18 with stable memory; `-race` clean on `internal/activity`.

### P12 [pgms] EXPLAIN plan viewer

- [ ] P12.1 `internal/explain` (gossms's `showplan`): parse `EXPLAIN (FORMAT JSON)` into an operator tree; derived figures (exclusive time, row-estimate error, loops × rows, buffers).
- [ ] P12.2 `internal/tui/planview`: graphical tab, tree tab, raw JSON tab, text tab (`FORMAT TEXT` re-rendered); highlights (worst estimate, most time, sequential scans on large relations, sorts spilling to disk).
- [ ] P12.3 Query menu and toolbar: Estimated plan, Include Actual Plan — placed as goSSMS places them (its F1 help is the reference; Ctrl+L there is Delete Line, not a plan key); actual on a writing statement prompts and runs in a rolled-back transaction.
- [ ] P12.4 Compare two plans; save/open `.json` plans; `cmd/plandemo` harness.

**Exit:** the plan corpus (`testdata`) renders; plans from pg15 and pg18 (whose JSON keys differ) both parse.

### P13 [pgms] Backup and restore through `pg_dump` / `pg_restore`

- [ ] P13.1 `internal/dump`: locate `pg_dump`/`pg_restore`/`pg_dumpall` (PATH, config override; D12); **refuse a client older than the server** (`pg_dump` cannot dump a newer server); version check before every run.
- [ ] P13.2 Credentials handed through a temporary `PGPASSFILE` (0600, deleted after) or the service file — never on the command line or in the environment of a logged process.
- [ ] P13.3 Backup dialog: format (custom, directory, tar, plain), jobs (directory format), schema/data only, include/exclude schemas and tables, compression; progress from `--verbose` stderr.
- [ ] P13.4 Restore dialog: list (`pg_restore --list`), target database (create / clean / if-exists), jobs, single-transaction, no-owner/no-privileges.
- [ ] P13.5 Globals: `pg_dumpall --globals-only` for roles and tablespaces.
- [ ] P13.6 No server-side history exists; pgms keeps a local history of the dumps it ran (beside `config.json`).

**Exit:** dump → restore round trip of a fixture database on every lab cluster, client v18 against server 15–18.

### P14 [both] Replication (read-only) and pg_cron jobs

- [ ] P14.1 [pgmo] Physical replication: `pg_stat_replication`, `pg_replication_slots`, `pg_stat_wal_receiver`, `pg_is_in_recovery`, lag.
- [ ] P14.2 [pgmo] Logical replication: publications (tables, row filters and column lists — 15+), subscriptions, `pg_stat_subscription`, `pg_stat_subscription_stats`.
- [ ] P14.3 [pgms] Replication node and dashboard (read-only), drill into slots and lag.
- [ ] P14.4 [pgmo] pg_cron: detect (`cron` schema, `cron.database_name`), jobs (`cron.job`), runs (`cron.job_run_details`), schedule/unschedule/alter (`cron.schedule`, `cron.alter_job`).
- [ ] P14.5 [pgms] Jobs node (only where pg_cron is installed — it lives in one database per cluster), job properties, run history grid.

**Exit:** depends on lab changes in [Lab gaps](#lab-gaps); without them, P14 ships tested against `pgmotest` fakes only and the gap is recorded in `docs/open-threads.md`.

### P15 [both] Testing infrastructure, packaging and release

Testing is continuous from P1, not a final phase.

- [ ] P15.1 Testing strategy (sources: pgms `docs/testing.md` for the servers, `docs/verification.md` for the rules)
  - [ ] P15.1.1 pgmo fake-backed suite (`pgmotest`: a scripted fake of pgmo's `Querier`; rows by query match); no server needed for `go test ./...`.
  - [ ] P15.1.2 pgmo live suite behind `-tags livedb`, flag `-livedb 'service=pg18'` (a libpq service name — no password in any file or argument); `skipSlowInShort`; `t.Cleanup` drops.
  - [ ] P15.1.3 Each live test creates its own throwaway database or schema (`pgmo_test_<random>`) and drops it; never touches `radu`'s existing objects.
  - [ ] P15.1.4 Version matrix: run the touched tests on pg15 and pg18 for every change, all four before a tag; the sweep (P3.8) on pg15.
  - [ ] P15.1.5 pgms: tmux-driven binary checks (goSSMS's harness), `-race` on goroutine-crossing packages, fuzzers for lexer/formatter, sandboxed config dir in `TestMain`.
  - [ ] P15.1.6 Windows: `scripts/wintest.sh` against `win10cli` (as gossms) once P7 exists.
  - [ ] P15.1.7 staticcheck clean in both; `deadcode -test` clean in pgms only.
- [ ] P15.2 Packaging
  - [ ] P15.2.1 `.github/workflows/release.yml` from gossms's: tests (incl. `-race`), cross-builds (linux/darwin/windows × amd64/arm64, `CGO_ENABLED=0`), Windows resources (go-winres), checksums + cosign keyless.
  - [ ] P15.2.2 Homebrew: `Formula/pgms.rb` in `radix29/homebrew-tap`, bumped by the workflow.
  - [ ] P15.2.3 APT: `pgms` package in `radix29/apt` (`radix29.github.io/apt`), signed with the existing repository key.
  - [ ] P15.2.4 Linux desktop entry `packaging/linux/pgms.desktop` and hicolor icons (`docs/ico/`) — text placeholder until a logo exists (D16).
- [ ] P15.3 Release
  - [ ] P15.3.1 pgmo `v0.1.0` first (tagged and pushed), then tuikit if it changed, then pgms `v0.1.0` with `replace` commented out.
  - [ ] P15.3.2 `RELEASE.md` / `CHANGELOG.md` written at release only.
  - [ ] P15.3.3 [Upstream check](#checking-upstream-for-changes-to-port) done and logged before the tag.

**Exit (v1):** pgms v0.1.0 installable through Homebrew, APT and the release page, built on tagged pgmo and tuikit.

### P16 [both] Post-v1

- [ ] P16.1 Command line (`pgms <group> <command>`) on goSSMS's contract (`docs/cli.md`): profiles, safety classifier over `internal/sqltext`, output formats, exit codes, audit log, agent guide/schema.
- [ ] P16.2 Managed PostgreSQL: Entra (Azure Flexible Server) and AWS IAM tokens as passwords; non-superuser layouts.
- [ ] P16.3 Deferred families: GSSAPI auth, `LISTEN/NOTIFY` viewer, deadlock reports from the log, `pgaudit`, writes for logical replication.

---

## tuikit changes (awaiting approval)

tuikit (`github.com/radix29/tuikit`, `~/go/tuikit`) is shared. **Nothing here
is applied without the author's approval**; this task changed nothing in
tuikit. The finding that frames the list: tuikit is already language- and
database-neutral (no T-SQL in it; the editor takes a host language through
`SetHighlighter`/`LineStateAt`/`SetIndentRule`/`SetWordStart`/
`SetCompletionTrigger`/`SetLineComment`), so pgms needs **no breaking change**.
What pgms adds is a *second consumer*, which changes the "one consumer = leave
it" verdicts gossms's reuse rounds reached.

gosmo does not import tuikit, so **no proposal affects gosmo**.

| ID | Change | Why | Breaking? | Impact on gossms | Impact on gosmo |
|---|---|---|---|---|---|
| T1 | `layout.NewStackSplitter(label)` + `layout.ResizeHint` (gossms round-13 item 1) | pgms's Query, Plan and viewer panels need the same stacked-pane preset as gossms's nine call sites | Non-breaking (additive) | None until adopted; gossms may replace `newHorizontalSplitter` (already drafted, **uncommitted in `~/go/tuikit`'s working tree at baseline**) | None |
| T2 | `charts.Pin`: the pinned-readout lifecycle (pin a sample, re-resolve per draw, drop when pruned) (round-13 item 2) | pgms's Activity Monitor and top-queries charts would otherwise be a second copy of `activity_monitor_tooltip.go` | Non-breaking (additive) | Optional migration of `activity_monitor_tooltip.go`; behaviour unchanged | None |
| T3 | `core.SortKey`: typed sort keys for formatted cells (round-13 item 3) | pgms grids sort sizes, durations and LSNs shown as formatted text | Non-breaking (additive) | Optional adoption in its Details/Activity grids | None |
| T4 | Fix the comment at `controls/editor/editor_input.go:230` ("a word starting with a letter or '['") — the code's default rule is letter or `_`, `[` is goSSMS's trigger | Doc accuracy for a second host language | Non-breaking (comment only) | None | None |
| T5 | Extract the SQL-agnostic dashboard canvas from gossms's `internal/tui/dashboard` (fixed-size canvas, History/Sample section layout, viewport scroll) into a tuikit package (e.g. `charts/dashboard`) | pgms's Activity Monitor uses the same layout engine with different series | Non-breaking for tuikit (new package) | gossms would import it and keep its SQL Server views (TempDB, Instance); an internal refactor, no user-visible change | None |
| T6 | Extract the operator-graph layout of gossms's `internal/tui/planview` (`graph_layout.go`: boxes, edges, scrolling canvas) into tuikit (e.g. `controls/graph`) | pgms's EXPLAIN viewer draws the same kind of tree | Non-breaking for tuikit (new package) | gossms's planview would call it; internal refactor | None |
| T7 | `controls.TreeModel`: the lazy tree model behind `TreeView` (gossms round-14 item 1, author's own work — in progress in both working trees at the end of P0) | pgms's Object Explorer (P8) is its second user | Non-breaking (additive) | gossms's Object Explorer moves onto it (its own round 14) | None |

**Status (2026-11-20):** T1–T4 **approved** by the author.

- **T1, T2 — landed** upstream in tuikit `7be0e96` (2026-11-20 22:32, by the
  author's own round-13 work, not this task).
- **T3 — reworked and applied, uncommitted.** Round-13's `core.SortKey`
  write-up was lost (an untracked file, since deleted), and tuikit already
  had `controls.TextCellKey`. Approved instead: extend `TextCellKey` with
  clock-style durations through a new `core.ParseClock` (FormatClock's
  inverse plus interval forms: fraction, day count, sign). LSNs stay pgms-side
  (domain-specific). **Visible in gossms:** `FormatClock` cells (Agent job
  history, Agent detail, Agent reports) now align right and sort as numbers —
  same order below 100 hours. Author accepted this. Verified: tuikit
  `go test ./...` + staticcheck clean, tests mutation-checked, and gossms
  HEAD's full suite passes against it.
- **T4 — applied, uncommitted** (comment only). **T5** is decided at P11 and **T6** at P12,
once pgms's own design shows how much is really shared. **T7** is
tracked only (author's decision in gossms round 14); if it has not landed by
P8, pgms copies gossms's Object Explorer pattern. Until approved, pgms copies the gossms code it needs and
notes the copy for later replacement.

Not tuikit: gossms's stdlib-only helpers (`fileutil`, `textenc`, `textutil`,
`export`, the JSON/XML parts of `format`) are not TUI code, so they do not
belong in tuikit even though its dependency rule would allow them. They go to the new `gokit` module (D11).

---

## Lab gaps

Found while checking the servers over ssh (2026-11-20). `docs/testing.md`
stays the source of truth for hosts and access; these are what it does not
cover and what the plan needs.

| Gap (as found) | Affects | Change (D10, done 2026-11-20) |
|---|---|---|
| `shared_preload_libraries` is empty on all four clusters, so `pg_stat_statements` cannot be used (it is *available*, not loaded) | P6.3, P11.5 | Add `pg_stat_statements` to `shared_preload_libraries` and restart, on at least pg15 and pg18 |
| `pg_cron` is not available (not in `pg_available_extensions`) | P14.4–P14.5 | Install `postgresql-NN-cron`, preload it, set `cron.database_name` |
| `wal_level = replica`, no standby, no replication slots | P14.1–P14.3 | `wal_level = logical` on two clusters for publication/subscription tests; optionally a streaming standby |
| `ssl = on` on every cluster (TLSv1.3 negotiated) though `docs/testing.md` assumes no TLS (`sslmode=disable` in its URL examples) | P2 TLS tests | Update `docs/testing.md`'s note; decide whether a CA-signed certificate exists for `verify-full` tests |
| `pgaudit`, `pg_hint_plan`, `pg_partman` not available | (deferred families only) | None for v1 |

**State after D10 (2026-11-20), verified on all four clusters:**

- `shared_preload_libraries = 'pg_stat_statements,pg_cron'`, `wal_level = logical`,
  `cron.database_name = 'radu'`, `cron.use_background_workers = on` (set with
  `ALTER SYSTEM`, so in each cluster's `postgresql.auto.conf`).
- Extensions created in database `radu`: `pg_stat_statements` (1.10 on
  15/16, 1.11 on 17, 1.12 on 18 — a version gate for P6.3) and `pg_cron` 1.6.
- pg_cron runs jobs as background workers. With the default (it connects to
  `localhost` over TCP) every job failed with "connection failed": `pg_hba.conf`
  asks for a SCRAM password the server process does not have. Tests that
  schedule jobs must unschedule them and delete their `cron.job_run_details`
  rows.
- A logical replication slot (`pgoutput`) can be created and dropped on each
  cluster. No publication, subscription, slot or standby exists yet; P14 tests
  create and drop their own.
- `ssl = on` everywhere, so the TLS gap remains (`verify-full` needs a CA the
  client trusts).

Available on every cluster and enough for v1: `amcheck`, `pgstattuple`,
`pg_buffercache`, `pg_visibility`, `pg_walinspect`, `postgres_fdw`, `dblink`,
`file_fdw`, `pgcrypto`, `pg_trgm`, `hstore`, `citext`, `ltree`, `btree_gin`,
`btree_gist`, `uuid-ossp` and the rest of contrib (pg15/pg16 also
`adminpack`, `old_snapshot`; pg18 `pg_logicalinspect`). Databases: `postgres`,
`radu`, templates.

---

## Open questions

All answered on 2026-11-20 — see D10–D16 in [Settled decisions](#settled-decisions)
and the T-table status. New questions go here, each with options and a
recommendation.

None open.

---

## Upstream sync log

One row per review of the sibling repos (procedure:
[Checking upstream](#checking-upstream-for-changes-to-port)).

| Date | Repo | Reviewed range | Ported | n/a | Notes |
|---|---|---|---|---|---|
| 2026-11-20 | gosmo, gossms, tuikit, gotuipic | baseline recorded | — | — | Initial baseline (P0) |
