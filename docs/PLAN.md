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
6. [tuikit changes](#tuikit-changes)
7. [gossms switch to gokit (deferred)](#gossms-switch-to-gokit-deferred)
8. [Lab gaps](#lab-gaps)
9. [Open questions](#open-questions)
10. [Upstream sync log](#upstream-sync-log)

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
| D11 | Shared non-TUI helpers (Q2) | **New module `github.com/radix29/gokit`** (`~/go/gokit`), created at P7 by extracting `fileutil`, `textenc`, `textutil`, `export` and `format`'s JSON/XML formatters from gossms at that commit | pgms imports it; gossms switches over later in its own change (deferred 2026-12-02, § gossms switch to gokit). gokit names neither app. |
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
| gossms | `github.com/radix29/gossms` | `~/go/gossms` | `1613e24866d77ea1f5eb13f20a355417f29fad70` | 2026-12-08 19:15:46 +01:00 | `v1.0.1-13-g1613e24` |
| tuikit | `github.com/radix29/tuikit` | `~/go/tuikit` | `54225788557f4bb439c0f8a5e72f4888e605d0f7` | 2026-11-20 21:59:37 +01:00 | `v0.0.3-35-g5422578` |
| gotuipic | `github.com/radix29/gotuipic` | `~/go/gotuipic` | `3408a60c547d48cf439943f4b78b048d2830ffe2` | 2026-11-10 20:32:04 +01:00 | (gossms requires v0.0.2) |

Toolchain at baseline: Go 1.27 (siblings' `go` directive 1.27.4; local
`go1.27.3`), tcell v3.6.0, displaywidth v0.11.0.

### Checking upstream for changes to port

Run periodically, and before each pgmo/pgms release:

```bash
cd ~/go
git -C gosmo  fetch -q && git -C gosmo  log --oneline --no-merges 23435669672e..origin/main
git -C gossms fetch -q && git -C gossms log --oneline --no-merges 1613e24866d7..origin/main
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
| T | tuikit | tuikit changes — announced to the author before each is made | — | — |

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

Finished phases are kept as one line per step: what landed and the facts later
work relies on. Per-step history (test lists, tmux runs, mutation counts) is in
git (`git log --grep 'P8.5'`); known leftovers are in `docs/open-threads.md`.

### P0 [both] Foundations — done

Baselines recorded; D1–D16 settled; both repos have docs and skeletons; lab
reconfigured (D10); tuikit T1–T4 approved, T5/T6 deferred to P11/P12.

### P1–P6 [pgmo] Library — done (2026-11-21 … 2026-12-02)

- [x] P1 Module scaffold, `pgsql` text layer (quoting, `FoldIdent`, `Spans`), errors, version gating. Fuzzers clean.
- [x] P2 `ConnectionOptions`, `Connect`/`NewServer`/pool over pgx v5, transactions and `WithScript` capture, role `Capabilities`.
- [x] P3 Catalog layer: `ServerInfo`, `pg_catalog` as source of truth, oid + identity-argument identity, row-iteration rules, exact name matching (no case fallback), `ObjectFilter`, system/extension flags, version sweep on pg15.
- [x] P4.1–P4.12, P4.14 Reads for every family (databases, roles, schemas, tables and parts, views, routines, sequences, types, triggers, extensions, tablespaces/collations/text search/languages/casts/operators, FDW), dependencies and search.
- [x] P4.13.1–P4.13.4 Writes: database, role, schema/table/index/constraint/view/…, privileges, default privileges, RLS.
- [ ] P4.13.5 Remaining families' writes (e.g. FDW — pgmo `OPEN-THREADS.md`).
- [x] P5 Scripter (server-rendered definitions, dependency-ordered `ScriptDatabaseObjects`), `pg_dump` fidelity oracle, comment safety, `WithScript`.
- [x] P6 Activity/locks/blocking, statistics views, `pg_stat_statements`, server log, `Explain` (every EXPLAIN in a rolled-back transaction; `KeepEffects` opts out; corpus in `testdata/explain/`), maintenance (`VACUUM`/`ANALYZE`/`REINDEX`/`CLUSTER`, amcheck/pgstattuple), COPY (text format, not pgx binary), settings (`ALTER SYSTEM`, reload).

### P7 [pgms] Application shell — done (2026-12-02)

- [x] P7.1–P7.2 Module, gokit extracted (`~/go/gokit`, D11; gossms switch deferred, § gossms switch to gokit), `internal/version`, `internal/config` (AES-GCM `pgms.key`, libpq-shaped `Connection`), emergency save.
- [x] P7.3 `cmd/pgms` (TUI mode, `--version`, signal watchdog; CLI is P16).
- [x] P7.4 App frame: menus, panels, dialog stack, F1 help, Options, four themes. What each later phase adds: `docs/open-threads.md` § P7.4 frame.
- [x] P7.5 Connect dialog (History, Properties, Connection String, Custom Properties, libpq files per D7).
- [x] P7.6 `internal/db`: conversion to `pgmo.ConnectionOptions`, per-role `application_name`, cached capability probe, keyed single-flight.

### P8 [pgms] Object Explorer, Details, Properties — mostly done (2026-12-02 … 12-05)

- [x] P8.1 Tree (goSSMS shape, `docs/decisions.md` § Object Explorer layout): lazy per-database pools, System folders, Template Databases, Login/Group Roles; Publications, Subscriptions, Replication, pg_cron deferred to P14.
- [x] P8.2 Relation children: Columns, Constraints, Indexes, Triggers, Policies, Partitions, Rules, Statistics.
- [x] P8.3 Group by Schema (Alt+G), session-only.
- [x] P8.4 Folder filter (server-side `ObjectFilter`), drag a name toward the editor (insert lands with P9), Details pane (per-loader rows, drill-down, sort, size backfill, DATABASE USAGE charts via pgmo `TableSizes`/`SpaceByKind`/`TupleCounts`).
- [x] P8.5 Properties sheets on the `PropDialog` framework (apply pipeline, Script Changes via `WithScript`, shared Privileges/Comment/Parameters pages): Schema, Sequence, Database, Role, Tablespace, Extension, Table, Index, View, Materialized View, Function, Procedure, Server Settings (`ReloadConfigurationAndWait`).
- [x] P8.6 Permission gate `internal/tui/gate` (rules verified live, `docs/db-rules.md` § Permission gating; fail-open when unprobed); every writable page gated.
- [x] P8.7 New/Rename/Delete for every family with writes; Delete offers `CASCADE`, unticked each showing.
  - [x] P8.7a Delete, Rename, Move to Schema (`objectOps`, tree and Details pane, pgmo drops/renames added).
  - [x] P8.7b `newObjectDialog` framework; New Schema, Sequence, Role, Database, Tablespace, Extension.
  - [x] P8.7c New Table, Index, View, Materialized View, Function, Procedure, Type, Domain, Trigger, Policy, Event Trigger (driven on pg18, Index/Policy on pg15, 2026-12-08; a refusal shows its page, trigger functions list the user's first).

**Exit:** every P4 family browsable and its Properties readable; writes exercised live through the built binary in tmux; gate tests green.

### P9 [pgms] Query editor, execution, results

- [x] P9.1 `internal/sqltext`: PostgreSQL lexer (shares token rules with `pgmo/pgsql.Spans`; a `FuzzLexersAgree` target keeps them equal), statement splitter on `;` (dollar-quote and nested-comment aware), `StatementAt` for Ctrl+Enter. psql's `;` rule (parentheses, `BEGIN ATOMIC`), diffed against `psql -e` on pg15/pg18; pgmo `pgsql.Spans` fixed to the server's token edges after numbers and a lone `$` (`docs/decisions.md` § PostgreSQL lexing).
- [x] P9.2 `internal/tui/sqledit`: highlighter (PostgreSQL keywords, types, dollar-quoted bodies), smart indent, word rules — through tuikit's editor hooks only. Keyword set from `pg_get_keywords()`, `pg_type` and the aggregates in `pg_proc` on pg15 and pg18, merged; wired into the object view, Definition pages and New View/Routine query editors; driven on pg18 (2026-12-08, `docs/decisions.md` § Highlighting).
- [x] P9.3 `internal/tui/sqlparse`: completion scope (CTEs, aliases, `search_path`), `internal/tui/completion_*` provider over pgmo reads. pgmo `Database.Catalog` (schemas, relations with columns, routines with result columns, types, `current_schemas(true)`; swept on pg15/pg18); `sqltext.StatementSpan`; the query tree (CTEs incl. recursive and data-modifying, derived tables, `LATERAL`, joins, set operations, INSERT/UPDATE/DELETE/MERGE targets, `RETURNING`, `ON CONFLICT … excluded`); installed on the New View/Materialized View query and New Function/Procedure body editors until the query panel lands (P9.4); driven on pg18 and pg15 (2026-12-10, `docs/decisions.md` § Completion).
- [x] P9.4 `internal/query` executor and the query panel: one `query.Session` per tab (pgmo `OpenSession` on the tab's own `RoleQuery` connection, whose pool serves IntelliSense); each statement sent separately (pgconn `ExecParams`, text results) so every result set, command tag (`INSERT 0 5`), notice and error lands in order; the first error stops the script; errors and notices worded as psql's (SQLSTATE, `LINE n` and caret, DETAIL/HINT/CONTEXT), the error's line reached from Messages; transaction state from pgconn's `TxStatus` in the panel's connection bar (`idle`, `in transaction`, `in failed transaction — ROLLBACK to continue`), the close/reconnect/quit prompt commits or rolls back; cancel (Query menu, toolbar ■, footer Stop) through pgmo's cancel request, the session surviving; COPY … STDIN/STDOUT and psql meta-commands refused. Panel: Ctrl+N, Query menu, toolbar, footer, Ctrl+Enter, Ctrl+R, Ctrl+Tab middle stop, New Query on every node, the node drop inserting, Reconnect, the Connect dialog for an unconnected tab. Driven on pg18 and pg15 (2026-12-10, `docs/decisions.md` § Query execution).
- [x] P9.5 Results: grid / text / file, max fetch rows (cursor-free: stop reading and cancel), cell rendering per type OID (`numeric` exact, `timestamptz` in session zone, `interval`, arrays, `json`/`jsonb` (pretty in Show Value), ranges, `bytea` hex with picture viewer, `uuid`, `inet`, geometric), NULL convention as goSSMS. Cells stay the server's text (swept on pg15/pg18: it is already psql's rendering of every type); the OID gives `query.ColumnKind` (alignment, Show Value, export typing). Max fetch rows cancels the statement on its own context and stops the script, a failed transaction reported; Results To Text in psql's aligned format; Results To File through `query.RowSink` and gokit's CSV writer; Show Value: json/jsonb pretty, xml highlighted, bytea pictures in gossms's picture viewer (`\x` hex). Driven on pg18 and pg15 (2026-12-10, `docs/decisions.md` § Results).
- [x] P9.6 Messages tab: notices with severity (and their SQLSTATE but 00000), errors with SQLSTATE, `DETAIL`, `HINT`, `QUERY`, `CONTEXT` in psql's order; an error inside a function's query quoted as psql does (`LINE n` and caret in the QUERY text, `InternalPosition`); the error `position` moves the editor caret to the offending character, an executed selection mapped through `query.Origin` (tuikit T9: a stream selection's start column, a block's left edge per line). Colours: gossms's red error lines, a WARNING's lines in the warning colour, a NOTICE/INFO/LOG/DEBUG label in the info colour, text plain. Driven on pg18 and pg15 (2026-12-10, `docs/decisions.md` § Query execution).
- [x] P9.7 Export (CSV/TSV/JSON/XML), Format Document (PostgreSQL style), File > Open/Save, recovered tabs. `internal/format`: gossms's Standard layout and guard over `sqltext` with PostgreSQL's keywords (`pg_get_keywords()` on pg15/pg18, case by category and position, pg_get_viewdef's casing), psql's `;` rule for statement starts (`sqltext.Splitter`), JSON/XML through gokit; `FuzzFormatSQL` clean. Format Document (Alt+Shift+F, selections guarded in the whole document, large texts off the UI goroutine); File > Open/Save/Save As with the file's BOM encoding and line ends kept, picture files by their bytes, `pgms file.sql`; close/quit save prompts; the grid's column sort by type OID; Export Results to CSV/TSV/JSON/XML in the order shown. Driven on pg18 (2026-12-10, `docs/decisions.md` § Format Document, files, export).
- [x] P9.8 Session settings toolbar: database picker (reconnects the tab — no `USE`), `search_path`, `statement_timeout`, autocommit toggle. A `ToolRow` under the connection bar (gossms's Plan Compare pickers): the database picker reads `pg_database` and opens a new connection and session there, the open-transaction prompt first, and Object Explorer's Use Database (gossms's, above New Query) does the same, the window's database drawn emphasised; `search_path`/`statement_timeout` through `set_config($1, $2, false)`, refused inside a transaction block, read back after every run (a script's own `SET` shows) and set again on the tab's next session; Autocommit off is psql's `AUTOCOMMIT off` (`command_no_begin`'s exemptions); IntelliSense resolves through the session's own `current_schemas(true)`. Query menu items reach each cell from the keyboard. Driven on pg18 and pg15 (2026-12-10, `docs/decisions.md` § Session settings).

**Exit:** a corpus of PostgreSQL scripts (dollar-quoted functions, `DO` blocks, `COPY … FROM STDIN` refused with a message, notices, errors with position) runs identically in pgms and `psql`; lexer fuzzers clean.

### P10 [pgms] Script As, Generate Scripts, maintenance actions

- [x] P10.1 `internal/scripting`: per family, the verbs offered and their generator over `pgmo.Scripter` (headless, shared later with the CLI). gossms's table ported: Object Explorer's 23 families; ALTER (CREATE OR REPLACE) where PostgreSQL has it; gosmo's DML templates added to pgmo (`ScriptSelect`/`Insert`/`Update`/`Delete`, `ScriptFunctionCall`, `ScriptExecute` = `CALL`), generated and identity-ALWAYS columns left out; VACUUM/ANALYZE/REINDEX/REFRESH/CLUSTER through pgmo's writes under `WithScript`; a system object offered its SELECT/CALL template alone; no database context (no USE); `DatabaseObjects` for Generate Scripts. Live on pg15–pg18: every database family's CREATE applies to an empty database, each leaf's ALTER/DROP/DROP and CREATE and each filled template run rolled back, each maintenance script run, the whole-database script replayed (2026-12-10, `docs/decisions.md` § Script As).
- [x] P10.2 Script As ▸ New Query Window / File / Clipboard. gossms's `internal/tui/scripting.go` ported: "Script <Noun> as ▸ verb ▸ New Query Editor Window / File... / Clipboard" on every scriptable node, above Rename/Delete; generated off the UI goroutine, the destination committed only after success. Routine nodes carry their argument type OIDs (`nodeData.ArgTypes`), so an overload is scripted exactly; the window opens on the object's database, a database's own on the connection's. Driven on pg15 (overloads, File, Clipboard, a database's CREATE) (2026-12-10).
- [x] P10.3 Generate Scripts… wizard (objects picker, options), with a "use `pg_dump --schema-only`" engine option when the client tool is found. gossms's script-only sheet ported (Generate Scripts... under Script Database as; a Background Task with progress and Cancel, no timeout), plus an Objects page of object types (`scripting.ObjectGroups` over pgmo's `ObjectScriptOptions.Kinds`, a subset's header saying so) and the Engine row: pgMS, or the PATH's `pg_dump --schema-only` when its major is at least the server's (`internal/dump`: version read before each run, the password in a 0600 PGPASSFILE of the run's own, `--encoding=UTF8`; the query window gets the dump without `\restrict`). Tools > Background Tasks and the status bar's "N tasks running" ported with it (gossms `tasks.go`, `tasks_dialog.go`). Live: the subset replays into an empty database on pg15–pg18, pg_dump 18.7 dumps pg15 and pg18; driven on pg15 (both engines, Objects' Clear All refusal, Background Tasks) (2026-12-10, `docs/decisions.md` § Generate Scripts).
- [x] P10.4 Maintenance menu: VACUUM / ANALYZE / REINDEX / CLUSTER / REFRESH with progress (`pg_stat_progress_*`) through `dialogs.Progress`. gossms's index maintenance mechanism (confirm, then `runWithProgress`; the confirmation's Script as Delete's) as a Maintenance cascade above Script <Noun> as on a database (Vacuum, Vacuum Analyze, Analyze, Reindex), a table (Vacuum, Vacuum Analyze/Freeze/Full, Analyze, Reindex [Concurrently]), a materialized view (Refresh Data [Concurrently] besides) and an index (Reindex [Concurrently], Cluster on This Index). Headless `internal/maintenance`: pgmo's writes on a session of the run's own (`OpenSession` + `NewServer`), whose PID picks its `pg_stat_progress_*` row, read once a second and worded as one sentence (phase, blocks/rows/indexes, a database-wide command's current relation, the lock waited for and its holders); its WARNING/NOTICE messages shown after (a VACUUM skips what the role may not touch). No timeout (`progressJob.noTimeout`). Gate (`gate.VacuumRights`/`MaintainRights`/`DatabaseMaintainRights`; `nodeData.Grants` for MAINTAIN), rules probed on pg15–pg18. Live on pg15–pg18 (every op, heap-scan progress, a lock wait with the blocker's PID, cancel, notices); driven on pg15 (database VACUUM, VACUUM FULL waiting then cancelled, REINDEX's notice, REINDEX CONCURRENTLY waiting for old snapshots, CLUSTER, REFRESH CONCURRENTLY with Script) (2026-12-10, `docs/decisions.md` § Maintenance).

**Exit:** every family's Script As output applies cleanly to an empty database on pg15 and pg18.

### P11 [pgms] Activity Monitor, `pg_stat_statements`, log viewer

- [x] P11.1 `internal/activity`: collectors over P6 reads, differencing, 30-minute store, wait-event categories (`wait_event_type`). gossms's collector (rate, pause, Trigger, coalesced controls, failure backoff) and store (30 minutes, Detail on the newest 60) ported; no permission prologue (every view is readable; withheld sessions are counted, `SessionStats.Hidden`). A tick reads pgmo's `Sessions(AllSessions)`, `DatabaseStats`, `IOStats` (16+), `BgWriterStats`, `CheckpointerStats`, `WALStats`, and `block_size` once. Sessions by state and the working ones by `wait_event_type` (CPU for none) are gauges; everything else per-second rates over the server's `SampledAt`, a counter gone backwards or a moved `stats_reset` reading as nothing. I/O from `pg_stat_io` on 16+ (WAL rows apart, 18), from `pg_stat_database` + `pg_stat_bgwriter` blocks on 15; checkpoints, background writer, backend writes (`pg_stat_io` from 16), WAL with 18's write/sync counts from `pg_stat_io`. Live on pg15–pg18 (a blocked advisory lock, a temporary file, WAL, the idle main loops never counted as work); a 40-second write load watched on pg18 and pg15; `-race` clean (2026-12-10, `docs/decisions.md` § Activity collection).
- [x] P11.2 Dashboards (`internal/tui/dashboard`): Overview (sessions by state, TPS, cache hit, tuples, temp bytes), I/O (`pg_stat_io` on 16+; `pg_statio_*` on 15), Waits, Checkpoints/WAL. gossms's History and Sample dashboards and its Activity Monitor panel ported (fixed canvas through a viewport, the canvas cache, section bars with KPIs, pinned History readouts, rate/Pause/Retry, the title's [⟳], its own `RoleActivityMonitor` connection): four sections on both tabs — Server Activity (sessions by state, transactions, cache hit, tuples, temp MB), Waits (working sessions by `wait_event_type`; Sample adds the top wait events), Data I/O (throughput, latency, block lookups; Sample the busiest databases), Checkpoints / WAL (buffers written by whom, WAL MB, writes/syncs; checkpoint counts over the store). I/O is P11.1's: `pg_stat_io` from 16, `pg_stat_database` + `pg_stat_bgwriter` blocks on 15 (no extends there); the per-relation `pg_statio_*` view is left (open-threads). Latency panels say "track_io_timing is off" rather than draw 0 ms (the collector reads it each tick). Tools > Activity Monitor, the toolbar's 📈, the server's context menu (below New Database) and the footer's Monitor open it, one panel per connection. `cmd/amdemo` (mock dashboards) and its `loadtest.sql` ported. Driven on pg18 and pg15 under three load sessions (TPS cross-checked against `pg_stat_database`, WAL against `pg_stat_wal`; Pause, R while paused, rate keys, reuse, Close releasing its connection) (2026-12-10, `docs/decisions.md` § Activity Monitor dashboards).
- [x] P11.3 Processes tab: `pg_stat_activity` grid, blocking tree, cancel / terminate (gated on `pg_signal_backend` or superuser). gossms's Sessions and Block tabs (`amProcTab`) ported as Processes and Blocking over pgmo's `Sessions` and `BlockingTree` on the panel's own connection: read when shown, on R and on the Idle Sessions / System Processes switches; ages on the server's clock. Cancel Query and Terminate Session (gossms's Kill Process) re-read the process and ask; `gate.Signal` — the role's privileges or `pg_signal_backend`, a superuser's or roleless process a superuser's (probed on pg15/pg18), pgmo's `RoleAccess.Superuser` added for it. Driven on pg18 and pg15 with a blocker and two waiters (the tree, a cancel, a terminate, the checkpointer refused) (2026-12-11, `docs/decisions.md` § Processes and Blocking tabs).
- [x] P11.4 Locks tab; Progress tab (`pg_stat_progress_*`). Two more `amProcTab` grids after Blocking, on the panel's own connection: Locks is pgmo's `Locks` (pg_locks' columns, `wait_age` on the server's clock, the monitor's own left out; Waiting Only, W), Progress pgmo's `Progress` — every command of the six views in PID order, the phase worded and counted by `internal/maintenance`'s `…Step` functions (P10.4's dialog wording, now shared; COPY and base backup added), a `done` percentage; Auto Refresh (A, on) re-reads with each dashboard sample while the tab shows, never under an open menu or value popup. Each row joined to a `pg_stat_activity` read for its role, query and waits, which gates Cancel Query / Terminate Session as on Processes. Relations (and a REINDEX's index) of databases other than the panel's, which the cluster-wide views leave unnamed, are named by pgmo's new `Database.RelationNames` in their own database (an unreadable database keeps the OID). Live on pg15–pg18 (`RelationNames` in the version sweep); driven on pg18 and pg15 with a lock holder, a waiter and a `CREATE INDEX CONCURRENTLY` waiting for writers (cancelled from the Progress tab), and a throttled VACUUM's heap scan (2026-12-11, `docs/decisions.md` § Locks and Progress tabs).
- [x] P11.5 Top queries panel (`pg_stat_statements`), "Show plan" → EXPLAIN of the normalised text (generic plan on 16+). gossms's Query Store panel ported as `TopQueriesPanel`: Order / Database / Top / Statements over a chart, the ranking and the selected statement's every counter; read through the database it was opened on (Tools and the server's menu: the connection's, every database's statements; a database's menu: its own), one panel per (connection, database). Show Plan EXPLAINs the text in the statement's database (`GENERIC_PLAN` when it has `$N`, refused for those on 15; refused for what EXPLAIN cannot take) and opens the JSON until P12; Open in Query Window; Reset Statement… / Reset All… gated on pgmo's new `StatStatements.CanReset` (with `DatabaseOID` for the filter; live on pg15–pg18, version sweep on pg15/pg18). Driven on pg18 and pg15 in a throwaway database: the not-installed message, the ranking and details, a generic plan (18), the refusal and a plain plan (15), Open, a statement reset (2026-12-11, `docs/decisions.md` § Top Queries).
- [x] P11.6 Log viewer: server log files, filter, follow mode. gossms's Log File Viewer ported as `LogViewer` (its `viewerPanel` shell, toolbar with More, Filter, merge checklist, details pane, Export) over pgmo's server log: a Format selector (stderr, csvlog, jsonlog; csvlog first) where gossms had families, each file's last 16 MB parsed by `LogParser`, optional PID/User/Database columns, every field and text in the details pane; no Search dialog (no server-side search). Follow (F) reads the current file's new bytes every 2 s, through truncation and rotation; Rotate... (`pg_rotate_logfile`, gated on `ServerLog.CanRotate`) replaces Recycle. Tools > Server Log and the server's context menu. Driven on pg18 and pg15: the current csvlog file, entries appearing while following, a server-side rotation followed into the new file, Rotate from the toolbar while following, the stderr format, Filter, Export (2026-12-11, `docs/decisions.md` § Server Log viewer).

**Exit:** the panel runs 30 minutes against a `pgbench` load on pg18 with stable memory; `-race` clean on `internal/activity`.

### P12 [pgms] EXPLAIN plan viewer

- [x] P12.1 `internal/explain` (gossms's `showplan`): parse `EXPLAIN (FORMAT JSON)` into an operator tree; derived figures (exclusive time, row-estimate error, loops × rows, buffers). gossms's `Plan`/`Statement`/`Node` and `Rank` ported over pgmo's parser (`Statement` embeds `pgmo.QueryPlan`, `Node` `pgmo.PlanNode`): preorder IDs, depth, parent; `Processes` below a Gather (its input's loops per Gather loop); inclusive and exclusive time on the processes' wall clock, exclusive buffers; each InitPlan charged to the node it ran in (a CTE to its CTE Scan, a scalar subquery to the node whose expressions reference it — `$N` on 15/16, `(InitPlan N)` from 17 — or to the Nested Loop that rescans an inner side using it in an Index Cond); `ActualRowsTotal`, `EstimateRatio`/`Factor`, `OwnCost`/`Cost`; `DisplayOp`/`Label` as FORMAT TEXT names a node; `RankByEstimate` added. pgmo's `ParseExplainJSON` now takes auto_explain's lone object and its `QueryText`. Corpus from pg15 and pg18 (+ a pg17 case) with FORMAT TEXT twins: every label matches the text, own times and buffers sum to the root's; live on pg15–pg18 through `Database.Explain` (2026-12-11, `docs/decisions.md` § EXPLAIN plan model).
- [x] P12.2 `internal/tui/planview`: gossms's planview over `internal/explain` — Plan, Tree, JSON and Text tabs (keys 1–4); the Text tab is `explain.Plan.Text`, FORMAT TEXT rebuilt from the JSON after explain.c (15–18), matched live line for line on pg15–pg18 (26 statements, figures masked); shares (tile and row %, badges) of time on a timed plan, of cost otherwise; `explain.Node.Warnings`: most time, worst row estimate (≥10×), Seq Scan of ≥100,000 rows, sort/hash/hash-aggregate spill; Node Summary sorts by estimate error (`e`); tiles 28 wide. `PlanPanel` (gossms's) hosts it; Top Queries' Show Plan opens one. Driven on pg18 (estimated generic plan: graph, tree, JSON, text, `w`, mouse). T6 not extracted (`docs/decisions.md` § EXPLAIN plan viewer, 2026-12-11).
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
  - [ ] P15.2.5 Help > Check for Updates knows how pgms was installed (gossms's `update_check.go` always points at GitHub releases; gossms `docs/release/windows_store.md` § 7. Known gotchas flags that a Store build doing so can fail Store policy 10.2). Homebrew and APT install the same archive as the release page, so a build-time flag cannot tell them apart: detect at runtime in `internal/version` (`InstallChannel()`): MSIX package (`GetCurrentPackageFullName` through `golang.org/x/sys/windows`, no CGO) → **hide** the menu item, the Store owns updates; executable under a Homebrew `Cellar` → the dialog shows `brew upgrade pgms` instead of a download link; executable listed in `/var/lib/dpkg/info/pgms.list` → `sudo apt install --only-upgrade pgms`; anything else → today's GitHub behaviour. The check itself still runs for brew/APT (it only reports). Port the gossms change with this if gossms does it first.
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

## tuikit changes

tuikit (`github.com/radix29/tuikit`, `~/go/tuikit`) is shared. Until
2026-12-05 nothing here was applied without the author's approval; since
then a change is **announced to the author before it is made** (what, why,
breaking or not, impact on gossms), then logged here. The finding that frames the list: tuikit is already language- and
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
| T8 | `controls.DataGrid`: a `SetSelectedRow`/`SetSelectedCell` made before the grid has room for a data row (before its first `SetBounds`) is scrolled into view by the first `SetBounds` that has room (`revealPending`); an explicit `SetScroll` drops it (2026-12-05, applied, uncommitted) | pgms's Server Settings opened on a parameter far down a ~350-row grid showed the top rows, the selection off-screen (P8.5d) | Non-breaking (no API change) | A grid selecting before layout now opens scrolled to the selection rather than at the top; `go build`/`go test ./...` green against it | None |
| T9 | `editor.(*Editor).SelectionStartCol(row) (col int, ok bool)`: the rune column where `SelectedText`'s part of row begins (stream: start column on the first row, 0 after; block: the left edge on each row's own runes) (2026-12-10, announced and approved, applied, uncommitted) | An executed selection's server error position must land on the editor's column: Ctrl+Enter on a line's second statement, a block selection (P9.6) | Non-breaking (additive) | None; gossms builds and `internal/tui` tests pass against it | None |
| T7 | `controls.TreeModel`: the lazy tree model behind `TreeView` (gossms round-14 item 1, author's own work — in progress in both working trees at the end of P0) | pgms's Object Explorer (P8) is its second user | Non-breaking (additive) | gossms's Object Explorer moves onto it (its own round 14) | None |

**Status:** T1–T4 approved (2026-11-20); T1, T2 landed in tuikit `7be0e96`;
T3, T4, T8, T9 applied in tuikit and uncommitted; T7 landed (the Object Explorer
uses `controls.TreeModel`). T5 was decided at P11.2: not extracted — what
is SQL-agnostic in gossms's dashboard canvas is already tuikit's `charts`
(section bars, panels, history and bar charts, `Pin`); what remains
(`DrawHeader`, `section`, `splitColumns`) is about a hundred lines, ported
into pgms's own `internal/tui/dashboard` (`docs/decisions.md` § Activity
Monitor dashboards). T6 was decided at P12.2: not extracted — gossms's
`graph_layout.go` is ninety lines, ported into pgms's `planview` with its
tile width changed (`docs/decisions.md` § EXPLAIN plan viewer).

Not tuikit: gossms's stdlib-only helpers (`fileutil`, `textenc`, `textutil`,
`export`, the JSON/XML parts of `format`) are not TUI code, so they do not
belong in tuikit even though its dependency rule would allow them. They go to the new `gokit` module (D11).

---

## gossms switch to gokit (deferred)

P7.2.3. A proposal for a **gossms** change: nothing here is applied from pgms
(gossms is read-only to pgms sessions), and nothing was changed in gossms. It
is done in a gossms session, with the author's approval.

**Starting point.** gokit was extracted from gossms `765e0891e2a3`, which is
still gossms `HEAD` (2026-12-02): no commit since touches the five packages,
so gossms's copies and gokit differ only by the changes in gokit
`README.md` § Origin. gokit has no commits or tags yet; both go `1.27.4`.

**What gossms changes.** Five packages, ~8.4k lines with tests, 42 importing
files. gossms adds `require github.com/radix29/gokit` (a tag, or an active
`replace => ../gokit` while developing, as it does for gosmo/tuikit).

| ID | gossms package | Change | Call sites to adapt |
|---|---|---|---|
| G1 | `internal/fileutil` | Delete; import `gokit/fileutil` | 16 files, import path only. Lock-contention error text changes from "locked by another gossms instance" to "another process" (user-visible, wording only); `lock_test.go`'s assertion moves with the package |
| G2 | `internal/textenc` | Delete; import `gokit/textenc` | 8 files, import path only |
| G3 | `internal/textutil` | Delete; import `gokit/textutil` | 12 files, import path only |
| G4 | `internal/export` | Delete; import `gokit/export`. gossms keeps its SQL Server type mapping as a local `kindOf(type) export.Kind` (`int`/`bigint`/`smallint`/`tinyint`/`real`/`float` → `KindNumber`, `decimal`/`numeric`/`money`/`smallmoney` → `KindDecimal`, `bit` → `KindBool`, `json` → `KindJSON`, else `KindString`) and passes `[]Kind` | `query_panel_export.go` (`SetColumnTypes` → `SetColumnKinds`, `WriteTable` takes kinds), `cli/output/records.go`, `cli/output/cells.go` (`export.KindOf` → the local mapping), `cli/output/jsonl.go`, `cli/cmd/data_import_file.go` |
| G5 | `internal/format` | Keep the package for the SQL formatter (`sql*.go`) and the `Language`/`Style` registry, `LanguageForExt`, `Format`/`Verify`; delete `json.go`, `xml.go` and their verify half; the registry's JSON/XML entries call `gokit/format.JSON`/`XML`/`VerifyJSON`/`VerifyXML`. `Options`, `SyntaxError`, `ErrGuard`, `Position`, `IndentLines` become aliases of (or uses of) gokit's | `internal/tui/format_document.go:271`: gokit's `SyntaxError.Lang` is a display string, so `se.Lang == format.LangSQL` becomes a string compare (or gossms wraps the error in its own type). Otherwise none outside `internal/format` if `Options`/`SyntaxError` are re-exported as aliases; the other importing `internal/tui` files keep `format.LangSQL`/`Styles`/`StyleByID` |

**Behaviour.** None intended. `KindBool` additionally accepting
`true`/`false`/`t`/`f` cannot fire for SQL Server `bit` (always `1`/`0`).
`KindDecimal` reproduces the old decimal/money special case exactly (numeric
in CSV/TSV, string in JSON). The only visible difference is G1's lock
message.

**Breaking?** For gossms's users, no (G1's wording aside). For gokit, none:
gossms uses gokit as is. **Impact on gosmo**: none (gosmo imports none of the
five). **Impact on tuikit**: none.

**Order.** gokit's first commit and a tag (`v0.1.0`) come first; then one
gossms commit per row (G1–G3 are mechanical, G4–G5 need the adaptation and
gossms's own test suite plus a tmux check of export and Format Document).
Until gossms switches, a fix to any of these packages must be made in both
places: gokit is the authority for pgms, gossms's copy for gossms.

**Status:** proposed 2026-12-02; **deferred** by the author the same day. gossms
keeps its own copies for now and switches later, in a gossms session; this
section is the plan for then. pgms uses gokit meanwhile.

---

## Lab gaps

`docs/testing.md` is the source of truth for hosts and access. State since D10
(2026-11-20), verified on all four clusters:

- `shared_preload_libraries = 'pg_stat_statements,pg_cron'`, `wal_level = logical`,
  `cron.database_name = 'radu'`, `cron.use_background_workers = on`; both
  extensions created in `radu` (`pg_stat_statements` 1.10 on 15/16, 1.11 on 17,
  1.12 on 18 — a P6.3 version gate; `pg_cron` 1.6).
- pg_cron jobs fail with "connection failed" (the worker has no SCRAM
  password): tests that schedule jobs must unschedule them and delete their
  `cron.job_run_details` rows.
- No publication, subscription, slot or standby exists; P14 tests create and
  drop their own (a `pgoutput` slot works on each cluster).
- `ssl = on` everywhere; `verify-full` needs a CA the client trusts (open).
- `logging_collector` was enabled with `log_destination = 'stderr,csvlog,jsonlog'`
  on 2026-11-29 but **a restart is still pending**: the `radu` sudo rule for
  `pg_ctlcluster` is refused by sudo-rs 0.2.13, so a restart needs the password.
- Not available (deferred families only): `pgaudit`, `pg_hint_plan`, `pg_partman`.
- Available and enough for v1: `amcheck`, `pgstattuple`, `pg_buffercache`,
  `pg_visibility`, `pg_walinspect`, `postgres_fdw`, `dblink`, `file_fdw`, the rest of contrib.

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
| 2026-12-08 | gossms | `1005995`, `242ab2b`, `23136a1`, `9c4c5a4` only (partial; baseline not moved) | `1005995` (Options in titled sections, dropdowns, one label column), `23136a1` (numeric `InputKind` on Options and number rows) | `242ab2b`/`23136a1` sites with no pgms counterpart (index bounding box, Resource Governor, search property list); `9c4c5a4` tree style (pgms draws no mc tree branches) | Number rows: sequence values `InputInteger`, routine cost/rows `InputDecimal`, tablespace options digits/decimal |
| 2026-12-08 | gossms | rest of `ffa8e8b..1613e24` (162 commits); baseline moved to `1613e24` | `a094375` (wrap with `%w`: `new_in_schema.go`, `filter_dialog.go`) | Fabric DW, Azure/MI/Store, CLR, Resource Governor, securables matrix, T-SQL cellparse, statistics `AUTO_DROP`; `cc66edf` (Azure/Fabric folder gating); `0234bba` (pgms always knows `server_version_num`, no unread case); `95aea14` (SQL Server `=` pads trailing spaces; pgms filters server-side); releases, articles, review plans, Windows-fixture test fixes | **Already:** `85ec1b6` (TreeModel, PressLatch, OverlayGuard, `dialogs.Lazy`), `1d2063c` (OE half), `48df861`, `a940e52`, `0974549`/`c79f77d`/`669b7a1` (hide OE), `865fadd`, `07a19f4`, `41a3f2c`, `ddbe9b5`, `deaca97` (PG-native Details columns), `a71a4d2` (`OnDiskPath`), `ec8a327` (Options/config half); fileutil/textenc/textutil/export fixes up to `765e089` are in gokit. **Pending ports** (pgms-built areas) and **later phases** (P9–P16 build from the new baseline): `docs/open-threads.md` § Upstream drift. `9c4c5a4` moves from n/a to pending with `30e0c2b` |
| 2026-12-08 | gossms | `d049b49`, `959fac1` (pending from the row above) | `d049b49` (definition-only object view: function, procedure, trigger, event trigger; pgmo `EventTrigger.Definition` added, PostgreSQL rendering none), `959fac1` (CR/CRLF error lines kept as comments) | `NodeServerTrigger`/`NodeDatabaseTrigger` families (event triggers are their counterpart), external/CLR functions | Composite pane (`7a4eea0`) not ported: only its definition-only half, in the same file names. Unhighlighted until P9.2; driven on pg18 and pg15 |
| 2026-12-10 | tuikit, gokit | tuikit `d840db7..6976ae3`, gokit `6d3d7d9..e9592e6` (`replace` is active: fixes are live) | tuikit `6e8c7d4`, `6624a47`, `cdfbb3c` as gossms `dbcbd7c`/`856b76f`/`8547c18` used them (one workspace frame, joined explorer/panels bar, frame edges on the Details grid, selector and definition, ┤ divider); `d079924`+`569d102` as gossms `d5a405d` (OE content padding 1, roots 0); `d5a405d`'s config half (a prefix-only stored password is unreadable, not empty) | `4ee8c3d` charts, `e65ba07`, `6976ae3` (propsheet, no pgms call); gokit `secret`/`OpenLog` already used, `Stream` heartbeat and XML `xml:space` have no pgms caller yet | Footer then ported (same day): tuikit `d064ae7`, `f0b67e0`, `dda4252`, `200fce8` as gossms `a048389`, `ae7c604`, `10f5be3`, `12a99d6`, `b8b09e4` used them (`status_menu.go`, Alt+1..9/Alt+0, `SetHideInactiveSelection`), with `8032d32`'s Details Enter (`OnRowEnter`); NewQuery/Monitor/query/report actions wait for P9/P11. **Pending** (open-threads § Upstream drift): `a048389`'s Tab entry and too-small gating, grid item foreground; connected branches, grid edge separators, MC Retro parent row stay pending with their gossms rows. gossms baseline not moved |
