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
| gossms | `github.com/radix29/gossms` | `~/go/gossms` | `ffa8e8b6afc7302fc8e82ca8596cf911392cfe96` | 2026-11-20 21:59:43 +01:00 | `v0.2.1-57-gffa8e8b` |
| tuikit | `github.com/radix29/tuikit` | `~/go/tuikit` | `54225788557f4bb439c0f8a5e72f4888e605d0f7` | 2026-11-20 21:59:37 +01:00 | `v0.0.3-35-g5422578` |
| gotuipic | `github.com/radix29/gotuipic` | `~/go/gotuipic` | `3408a60c547d48cf439943f4b78b048d2830ffe2` | 2026-11-10 20:32:04 +01:00 | (gossms requires v0.0.2) |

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

### P0 [both] Foundations

- [x] P0.1 Read gosmo, gossms, tuikit; record the baseline commits.
- [x] P0.2 Settle the open decisions (D1–D9).
- [x] P0.3 Directory skeletons mirroring gossms (pgms) and gosmo (pgmo), `.gitkeep` only.
- [x] P0.4 Docs, both repos: this plan, `CLAUDE.md`, `ARCHITECTURE.md`, `README.md`, `CONTRIBUTING.md`, `CHANGELOG.md`, `RELEASE.md`; the `dev-with-local-pgmo` skill.
- [x] P0.5 Answer the [open questions](#open-questions) (2026-11-20: D10–D16).
- [x] P0.5.1 Lab reconfiguration (D10)
- [x] P0.6 Approve, reject or defer each [tuikit change](#tuikit-changes): T1–T4 approved; T5/T6 deferred to P11/P12.
- [x] P0.7 Author commits the skeleton and docs in both repos.

**Exit:** both repos committed with docs and skeleton; open questions answered.

### P1 [pgmo] Module scaffold, text layer, errors, version gating

- [x] P1.1 Module
- [x] P1.2 `pgsql/` — the stdlib-only text layer (gosmo's `tsql/`)
- [x] P1.3 Errors
- [x] P1.4 Version gating

**Exit:** `go test ./...`, fuzzers 60 s clean, quoting live-tested on pg15–pg18; staticcheck clean.

### P2 [pgmo] Driver and connection layer

- [x] P2.1 `ConnectionOptions`
- [x] P2.2 `Connect`, `NewServer`, the pool
- [x] P2.3 Transactions and script capture
- [x] P2.4 Capabilities of the connected role

**Exit:** connect to all four clusters by service name, by `.pgpass`, by URI and by fields, under `sslmode` `require` and `verify-full` (see [Lab gaps](#lab-gaps)); cancel and notice tests green live; fake-backed suite green.

### P3 [pgmo] Catalog and metadata layer

- [x] P3.1 `ServerInfo`: version (`server_version_num`, `version()`), `in_recovery`, data directory (superuser only, else empty and documented), `max_connections`, start time (`pg_postmaster_start_time()`), managed-service hints. *(done 2026-11-21)*
- [x] P3.2 Source of truth: **`pg_catalog`** for everything pgmo reads; `information_schema` only where it is the documented portable view and no detail is lost (never for identity: it hides objects the role cannot use). *(done 2026-11-21)*
- [x] P3.3 Identity: every object carries its `oid` plus schema-qualified name; functions/procedures/aggregates carry their **identity arguments** (`pg_get_function_identity_arguments`) — a name alone is not unique. *(done 2026-11-21)*
- [x] P3.4 Row-iteration rules (gosmo's): `scanRows`, `readByName`, `foundRow`; the same message wraps query, scan and `rows.Err()`; never query inside a row loop (fetch children in one query, group in Go). *(done 2026-11-21)*
- [x] P3.5 Name matching: `matchName` exact first; PostgreSQL folds unquoted names to lower case, so the case-insensitive fallback **must not** apply (two names differing only by case are two objects). Decide and pin in `CLAUDE.md`. *(done 2026-11-21)*
- [x] P3.6 Filters: `ListOptions` (schema, name pattern, include system) pushed into the query, as gosmo's filtering. *(done 2026-11-21)*
- [x] P3.7 System objects: `pg_catalog`, `information_schema`, `pg_toast*`, `pg_temp_*` flagged `IsSystem`; extension-owned objects flagged (`pg_depend.deptype = 'e'`). *(done 2026-11-21)*
- [x] P3.8 `TestLiveVersionSweep` equivalent: every read called against pg15 (oldest) after any query change. *(done 2026-11-21)*

**Exit:** `Databases`, `Schemas`, `Relations` (tables/views/matviews/foreign/partitioned), `Functions` read live on pg15–pg18; sweep clean on pg15.

### P4 [pgmo] Object model

Reads first (P4.1–P4.12), writes after (P4.13). Every family: `XByName`
(catalog read) + `XRef` (lookup-free handle) + `CreateX(ctx, CreateXRequest)`
+ handle methods for writes + `XChanges` for partial alters (gosmo's
conventions, unchanged).

- [x] P4.1 Databases: list, by name, size, owner, encoding, locale/provider, connection limit, template, allow-conn, tablespace, settings (`pg_db_role_setting`), comment. *(done 2026-11-21)*
- [x] P4.2 Roles: attributes, membership (with `ADMIN`/`INHERIT`/`SET` options, 16+), settings, comment, password expiry; predefined roles flagged. *(done 2026-11-21)*
- [x] P4.3 Schemas: owner, privileges, default privileges (`pg_default_acl`). *(done 2026-11-25)*
- [x] P4.4 Tables: columns (type via `format_type`, default, identity, generated, collation, storage, statistics target, not-null), constraints (PK, unique, FK, check, exclusion; deferrable; validated), indexes (`pg_get_indexdef`, … *(done 2026-11-25)*
- [x] P4.5 Views and materialized views: definition (`pg_get_viewdef`), columns, `WITH CHECK OPTION`, security barrier/invoker, matview populated flag. *(done 2026-11-25)*
- [x] P4.6 Functions, procedures, aggregates: language, arguments, return type, volatility, strictness, `SECURITY DEFINER`, `search_path` setting, parallel safety, cost/rows, body (`pg_get_functiondef`); C functions show `AS … *(done 2026-11-25)*
- [x] P4.7 Sequences (`pg_sequences`), owned-by column. *(done 2026-11-26)*
- [x] P4.8 Types: domains (constraints), enums (labels in order), composite, range/multirange, base types (read-only). *(done 2026-11-26)*
- [x] P4.9 Triggers and event triggers. *(done 2026-11-26)*
- [x] P4.10 Extensions: installed (version, schema, relocatable), available (`pg_available_extensions`, `pg_available_extension_versions`), objects owned. *(done 2026-11-26)*
- [x] P4.11 Tablespaces (location, size, options), collations, text search configurations/dictionaries/parsers/templates, procedural languages, casts, operators (read + script only). *(done 2026-11-27)*
- [x] P4.12 FDW: wrappers, foreign servers, user mappings (options without secrets for non-owners), foreign tables. *(done 2026-11-27)*
- [ ] P4.13 Writes (each with an offline exact-statement test in `script_*_write_test.go` and a live create→exercise→drop test)
  - [x] P4.13.1 Database · P4.13.2 Role · P4.13.3 Schema/table/index/constraint/view/… · P4.13.4 Privileges, default privileges, RLS *(done 2026-11-27/28)*
  - [ ] P4.13.5 Remaining families' writes (e.g. FDW — see pgmo `OPEN-THREADS.md`)
- [x] P4.14 Dependencies: `Dependencies`/`Dependents` over `pg_depend`/`pg_shdepend`; search over names and definitions. *(done 2026-11-28)*

**Exit:** every family readable live on pg15–pg18; every write has an offline exact-statement test (mutation-checked) and a live test; `pgmotest` fixtures exist for each read.

### P5 [pgmo] Scripting

- [x] P5.1 `Scripter`: CREATE / DROP / DROP+CREATE / ALTER per family; `ScriptOptions` (include comments, privileges, owner, `IF EXISTS`/`IF NOT EXISTS`, schema-qualify). *(done 2026-11-28)*
- [x] P5.2 Prefer server-rendered definitions (`pg_get_viewdef`, `pg_get_functiondef`, `pg_get_indexdef`, `pg_get_constraintdef`, `pg_get_triggerdef`, `pg_get_ruledef`, `pg_get_statisticsobjdef`, `pg_get_partkeydef`, `pg_get_expr`); … *(done 2026-11-28)*
- [x] P5.3 `ScriptDatabaseObjects`: dependency-ordered whole-database script; foreign keys after tables; cycles broken as `pg_dump` does. *(done 2026-11-28)*
- [x] P5.4 **Fidelity oracle**: for a fixture database, compare pgmo's script against `pg_dump --schema-only` after normalising both (restore each into a scratch database and diff `pg_dump` of the results). Record known gaps in … *(done 2026-11-29)*
- [x] P5.5 Comment safety (`CommentSafe`/`BlockCommentSafe`) for every name written into a comment; `comment_safe_test.go`. *(done 2026-11-29)*
- [x] P5.6 `WithScript` everywhere a pgms dialog offers "Script Changes". *(done 2026-11-29)*

**Exit:** round-trip test (script → apply to an empty database → script again → identical) on the fixture database, on pg15 and pg18.

### P6 [pgmo] Monitoring, EXPLAIN, maintenance, COPY

- [x] P6.1 Activity: sessions (`pg_stat_activity`), locks (`pg_locks` joined to relations), blocking tree (`pg_blocking_pids`), cancel/terminate. *(done 2026-11-29)*
- [x] P6.2 Statistics views: `pg_stat_database`, `pg_stat_user_tables`/`_indexes`, `pg_statio_*`, `pg_stat_io` (16+), `pg_stat_bgwriter` / `pg_stat_checkpointer` (17+), `pg_stat_wal`, `pg_stat_archiver`, `pg_stat_progress_*`; … *(done 2026-11-29)*
- [x] P6.3 `pg_stat_statements`: detect (installed in *this* database and preloaded), top queries by total/mean time, calls, rows, shared/temp blocks, reset (`pg_stat_statements_reset`). *(done 2026-11-29)*
- [x] P6.4 Server log: `pg_ls_logdir()`, `pg_read_file` with offset/length, `pg_current_logfile()`; parse `stderr`/`csvlog`/`jsonlog` formats. *(done 2026-11-29)*
- [x] P6.5 EXPLAIN: `Explain(ctx, sql, ExplainOptions{Analyze, Buffers, Verbose, Settings, WAL, Timing, Summary, GenericPlan (16+), Memory (17+), Serialize (17+)})` returning the parsed JSON plan; ANALYZE of a writing statement runs inside a rolled-back transaction unless the caller opts out. *(done 2026-12-02: pgmo `Database.Explain` in `explain.go` → `ExplainResult` (raw `JSON`, `Plans` parsed by `ParseExplainJSON` in `explain_plan.go`: typed fields plus every key in order as `Properties`). Deviations: `Serialize` is `ExplainSerialize` (none/text/binary), not a bool; every EXPLAIN runs in a rolled-back transaction (savepoint inside `InTransaction`), not only a writing one, since a SELECT may call a writing function — `KeepEffects` is the opt-out. Text is sent unbound over the simple protocol (a bound `$1` is folded into a generic plan), so a second statement is refused before sending. Corpus: `testdata/explain/` (45 plans, pg15–pg18).)*
- [x] P6.6 Maintenance: `VACUUM` (FULL, FREEZE, ANALYZE, `INDEX_CLEANUP`, `PARALLEL`), `ANALYZE`, `REINDEX` (`CONCURRENTLY`), `CLUSTER`, `REFRESH MATERIALIZED VIEW [CONCURRENTLY]`; progress through `pg_stat_progress_*`; `amcheck`/`pgstattuple` reads when installed. *(done 2026-12-02: pgmo `maintenance.go` — `Database.Vacuum`/`Analyze` over `MaintenanceTarget`s (none = whole database), `Reindex`/`ReindexSystem`/`ReindexSchema`/`Cluster`, and `Vacuum`/`Analyze`/`Reindex`/`ReindexIndex`/`Cluster` on `Table` and `MaterializedView`; REFRESH was already `MaterializedView.Refresh` (P4.13.3), progress `Server.Progress` (P6.2). `maintenance_check.go` — `TupleStats`, `ApproxTupleStats`, `BTreeIndexStats` (pgstattuple), `CheckIndex`, `CheckHeap` (amcheck), the function called in the extension's own schema, corruption returned as `[]Corruption` rows, not an error; amcheck arguments gated on its installed version (`extensionGates` now holds function arguments as `"fn()"`). Also `DISABLE_PAGE_SKIPPING`, `SKIP_LOCKED`, `PROCESS_TOAST`, `TRUNCATE`, `TABLESPACE`. Not offered: `VERBOSE`, the 16+ VACUUM options, `gin_index_check` — pgmo `OPEN-THREADS.md`. `TestLiveMaintenance` incl. a real corrupt index, and the sweep, green on pg15–pg18.)*
- [x] P6.7 Bulk: `CopyFrom` (rows / `io.Reader` CSV), `CopyTo` (export), with value converters. *(done 2026-12-02: pgmo `copy.go` — `Database.CopyColumns` (the columns a load writes, domains unwrapped to their base type), `CopyFrom(ctx, CopyTarget, iter.Seq2[[]any, error])`, `CopyFromReader` (CSV/text/binary from an `io.Reader`), `CopyTo` (`COPY (SELECT …) TO STDOUT`, so views and partitioned tables export) and `CopyQueryTo` (one statement, no `$N`), `CopyOptions`; `copy_value.go` — the converter `CopyColumn.Text`, refusals as `*CopyValueError{Row, Column}`. Deviation: rows go as COPY **text**, not pgx's binary `CopyFrom`, which needs a pgx codec for every column type (an enum, a domain over one, citext fail); the server parses each value and names the line of one it refuses. Each COPY runs in a transaction of its own on one session (a savepoint inside `InTransaction`) and stores nothing on any failure; loads refused under `WithScript`. Not offered: the 16+ options (`DEFAULT`, `ON_ERROR`, `REJECT_LIMIT`, …), server files/programs — pgmo `OPEN-THREADS.md`. `TestLiveCopy` green on pg15–pg18; sweep green on pg15 and pg18.)*
- [x] P6.8 Settings: `pg_settings` with source/pending-restart, `ALTER SYSTEM SET/RESET`, `pg_reload_conf()`. *(done 2026-12-02: pgmo `setting.go` — `Server.Settings(ctx, ObjectFilter)`/`SettingByName`/`SettingRef` → `Setting` (every `pg_settings` column typed: `Context`, `Type`, `Source`, `Min`/`Max`, `EnumValues`, `BootValue`/`ResetValue`, `SourceFile`/`SourceLine`, `PendingRestart`, plus `CanAlterSystem` from `has_parameter_privilege`), `Server.FileSettings` (`pg_file_settings`: what a reload would apply, and why a line would not); `setting_write.go` — `Setting.AlterSystemSet(values...)`/`AlterSystemReset`, `Server.AlterSystemResetAll` (each refused under `InTransaction`), `Server.ReloadConfiguration` (`pg_reload_conf()`). Parameter names match the server's way, ASCII case-insensitive (`datestyle` finds `DateStyle`) — the one SQL case-folding exception, `sqlCaseFoldingAllowed`. Found: `ALTER SYSTEM RESET` does not clear a restart a reload made pending; writing the running value back and reloading does. Left: `pg_settings_get_flags`, the `SET` privilege, a derived pending-reload — pgmo `OPEN-THREADS.md`. `TestLiveSettings` green on pg15–pg18 (lab left as found); sweep green on pg15 and pg18.)*

**Exit:** each read live on pg15–pg18 (with `pg_stat_statements` preloaded on at least one cluster — [Lab gaps](#lab-gaps)); EXPLAIN JSON parsed for the plan corpus in `testdata`.

### P7 [pgms] Application shell, configuration, Connect dialog

- [x] P7.1 Module: `github.com/radix29/pgms`, `go 1.27.4`, require pgmo, tuikit, gotuipic, tcell v3; active `replace => ../pgmo`, `=> ../tuikit`. *(done 2026-12-02: `go.mod` requires tcell/v3 v3.6.0, gotuipic v0.0.4, tuikit v0.2.0 and pgmo at the zero pseudo-version (untagged; the `replace` supplies it); indirect requires and `go.sum` resolved by a throwaway import of all four, `go mod verify` clean. No Go code imports them yet, so `go mod tidy` would drop them — don't tidy until P7.2.4/P7.3 add code.)*
- [x] P7.2 Shared helpers (D11)
  - [x] P7.2.1 Create `~/go/gokit` (`github.com/radix29/gokit`, MIT, stdlib only): extract `fileutil`, `textenc`, `textutil`, `export`, and `format`'s JSON/XML formatters from gossms at the then-current commit (cite the sha), with their tests. *(done 2026-12-02 from gossms `765e0891e2a3`; `git init`, uncommitted. Made type-system-free: `export` takes `[]Kind` (new `KindDecimal`; `KindBool` also reads `true`/`false`, `t`/`f`) instead of SQL Server type names, so pgms maps PostgreSQL types itself; `format` exports `JSON`/`XML`/`VerifyJSON`/`VerifyXML` plus `Options`, `SyntaxError` (`Lang` a string), `ErrGuard`, `Position`, `IndentLines` for pgms's own SQL formatter — no `Language`/`Style` registry; lock errors say "another process". gokit `README.md` § Origin lists every change, for P7.2.3.)*
  - [x] P7.2.2 pgms requires gokit with an active `replace => ../gokit`, like pgmo and tuikit. *(done 2026-12-02: `require github.com/radix29/gokit` at the zero pseudo-version (gokit has no commits or tags yet); `go.sum` unchanged since gokit is stdlib-only; `go mod verify` clean and a throwaway import of all five gokit packages builds. As with P7.1, don't `go mod tidy` until code imports it. `dev-with-local-pgmo` skill and `CLAUDE.md` now cover gokit.)*
  - [x] P7.2.3 Propose gossms's switch to gokit (author's approval; a gossms change, not done from pgms). *(proposed 2026-12-02: § gossms switch to gokit, G1–G5. The author deferred it (2026-12-02): gossms keeps its own copies for now and switches later; pgms uses gokit. gokit carries no reference to pgms or pgmo — its README no longer names the apps that use it.)*
- [x] P7.2.4 Copy-and-adapt app-specific code from gossms (cite the sha): `internal/version`, `internal/config` (incl. AES-GCM `pgms.key`), `emergency_save`, `safego`/`postAndWake`/`latest` usage. *(done 2026-12-02 from gossms `765e0891e2a3`: `internal/version` (pgmo in place of gosmo; MSIX detection kept for P15); `internal/config` — `Connection` rewritten to libpq's fields (`Host`, `Port`, `Database`, `User`, `Password`, `Service`, `SSLMode`, `SSLRootCert`, `ExtraProperties`), no auth-method table, `pgms.key` with a fresh `v1:` AAD binding and no legacy formats, `MatchByHost`, PostgreSQL `InstanceKey`/`IsSocketDir`/`IdentityKey`; profiles, multi-instance merge, log rotation, recovered dir unchanged; `tracked.go` and the XEvent/format-style settings not ported (`docs/decisions.md` § Saved connections). `internal/tui`: a minimal `App` (wake queue, status, panels, `quit`), `safego.go`, `latest.go`, `emergency_save.go` over a `recoverablePanel` interface (no `QueryPanel` yet), and `package_map_test.go`. Tests ported and adapted; AAD binding mutation-checked. What waits on P7.3/P7.4/P9: `docs/open-threads.md` § P7.2.4 leftovers.)*
- [x] P7.3 `cmd/pgms/main.go`: `selectMode` (no argument → TUI; `--version`; anything else → "command line not available yet" until P16). *(done 2026-12-02 from gossms `a71a4d2` (`cmd/gossms/main.go` at the baseline): mode rule, no-terminal refusal (exit 1), SIGHUP/SIGTERM watchdog → `App.SaveOnSignal`, panic report + `App.EmergencySave`, `--version` block; any other argument prints "the command line is not available yet" and exits 2. `App.FlushSaves` not ported (no config saves until P7.4/P7.5). `internal/tui` gained `NewApp` and a placeholder `Run` (status line, Ctrl+Q) that P7.4 replaces. `golang.org/x/term` now a direct require. Driven in tmux: TUI draws, resize redraws, Ctrl+Q exits 0, SIGHUP logs the save and exits 0.)*
- [x] P7.4 App frame: menu bar, toolbars, panel manager, status bar, dialog stack, F1 help (keyboard reference — the same bindings as goSSMS wherever the action exists), Tools > Options, themes. *(done 2026-12-02 from gossms `765e0891e2a3` (`internal/tui` frame files): `App.Run` with gossms's event loop (frame coalescing, clipboard first, `modals.Sync`), `buildUI`/`layoutAll`/`draw`; `app_events.go` (key routing, gesture ownership, release to every latch); `app_focus.go`; `app_dialogs.go` (`dialogOf` slots: Help, Options, Key Diagnostics, About's properties); `clipboard.go` (dialog fields and `ClipboardHost` panels); `app_saves.go` (background `saveConfig`, `FlushSaves` now called by `cmd/pgms`); `app_panel_close.go` (Ctrl+W, `requestQuit`); `menu.go` (File/Edit/View/Tools/Help with the items whose action exists, About pgMS); `help_dialog.go`; `options_dialog.go` (gossms's minus SQL format style and XEvent capacity; the four themes); `status_history_dialog.go`; `object_explorer.go` (the titled, hideable pane; the tree is P8's). The toolbar row is laid out and routed but has no buttons (all of gossms's act on a query panel or the Activity Monitor). What each later phase adds to the frame: `docs/open-threads.md` § P7.4 frame. Tests ported and adapted (dialog stack, latches, saves, focus, Options, help ⊇ menu shortcuts), mutation-checked; driven in tmux: frame, F1, F10 menus, Options theme switch persisted, About, Ctrl+Left/Right, resize, Ctrl+Q and SIGHUP exit 0.)*
- [x] P7.5 Connect dialog: History (30 entries + named profiles), Connection Properties tab (Host, Port, Database, User, Password, Remember Password, SSL mode, root certificate, Service), Connection String tab (URI / keyword-value), Custom Properties (`key=value`, runtime parameters), libpq file fallback (D7). *(done 2026-12-02 from gossms `765e0891e2a3` (`connect_dialog*.go`, `profile_dialog.go`, `app_connections.go`): two panes by terminal width; Service and SSL Mode dropdowns (a saved value neither offers is shown as its own row); the Connection String tab is editable — leaving it parses keyword/value or URI back into the fields through pgmo's new `ParseConnectionString` (a parameter with no field is refused, the masked password keeps the typed one), and it is rebuilt from the fields by `ConnectionString(mask)`; Custom Properties are runtime parameters (`db.ParseExtraProperties`); D7: the Service list reads the service file pgx reads (`config.ServiceNames`), and a hint names where a password comes from when none is typed (`db.PasswordSource`: PGPASSWORD, the service file or `.pgpass`). Connect is never gated on empty fields (libpq's defaults are a connection). Opens at startup, F9 / Ctrl+Shift+O, File > Disconnect, Edit > Undo/Redo, one childless explorer root per connection. Pulled forward from P7.6: `internal/db`'s conversion, per-role `application_name` and `Connect`. Unit tests mutation-checked, a live `internal/db` test on pg15 and pg18; driven in tmux against all four clusters (service and typed fields), cancel mid-dial, auth failure, bad port, Delete, Profile..., one-pane layout, Ctrl+Q exit 0.)*
- [x] P7.6 `internal/db`: `config.Connection` → `pgmo.ConnectionOptions`, per-role `application_name`, capability probe (P2.4) cached on the connection, keyed single-flight (`flight.go`). *(the conversion, per-role `application_name` and `Connect` landed with P7.5. Probe and single-flight done 2026-12-02 from gossms `765e0891e2a3` (`capabilities.go`, `flight.go` less its unused `err`): an Object Explorer `Connect` probes `pgmo.Capabilities` under the dial's ctx (other roles don't); `Capabilities()` is nil until a probe succeeds (pgmo's nil-safe methods read "nothing known"), a failed re-probe keeps the earlier answer. `DatabasePrivileges(ctx, name)` reads every database in one `pgmo.Server.DatabasePrivileges` call on first use and caches the map, so the flight has one key rather than gossms's one per database; it returns `(p, known)`, `known` false — with every privilege granted, the fail-open answer — for a failed probe or a database the probe did not see. `CachedDatabasePrivileges` for the UI goroutine, `ClearCapabilityCache` with gossms's generation guard. Unit tests on pgmotest fakes (gossms's set: probed once, failures not cached, single round trip for concurrent callers, abandoned leader, waiter's own ctx, clear mid-probe), `-race`, mutation-checked; a live test on pg15–pg18; driven in tmux: connect by service to pg18, Ctrl+Q exit 0. What P8 wires up: `docs/open-threads.md` § P7.6 capability probe.)*

**Exit:** pgms starts, connects to all four lab clusters (service name and typed fields), shows an empty explorer root per connection; tmux-driven checks in `docs/verification.md` pass.

### P8 [pgms] Object Explorer, Details, Properties

- [x] P8.1 Tree layout (D13: one server node, lazy per-database pools): Server → Databases → *db* → Schemas → *schema* → Tables / Views / Materialized Views / Foreign Tables / Functions / Procedures / Aggregates / Sequences / Types / Domains; *db* → Extensions, Event Triggers, Publications, Subscriptions, Foreign Data Wrappers; Server → Roles (Login Roles / Group Roles), Tablespaces, Replication, pg_cron (when installed), Settings. *(done 2026-12-02 from gossms `765e0891e2a3` (`object_explorer.go`, `tree_node*.go`, `explorer_loaders.go`, `app_explorer_data.go`) onto tuikit's `controls.TreeModel` (T7 landed). Shape changed with the author (2026-12-02, `docs/decisions.md` § Object Explorer layout): goSSMS's, not pgAdmin's — *db* → Schemas (schemas as leaves), Tables, Views, Materialized Views, Foreign Tables, Functions, Procedures, Aggregates, Sequences, Types, Domains, Extensions, Event Triggers, Foreign Data Wrappers, each a flat `schema.name` list with a "System …" folder first where the family has system objects (Schemas, Tables, Views, Functions, Aggregates, Types, Domains; pgmo's `ObjectFilter.System`); Databases → Template Databases first; Roles → Login Roles / Group Roles (→ System Roles: the predefined ones). Every database folder reads through `DatabaseRef(name)` on that database's pool. Publications, Subscriptions, Replication and pg_cron deferred to P14.3/P14.5 with the author (pgmo has no listing yet). Routines labelled with their identity arguments and keyed by argument types; extension members marked `[ext]`; a database with `datallowconn` false (or invalid) dimmed, its expand a note instead of a dial; partitions left to P8.2. F5 / View > Refresh / context-menu Refresh (server Refresh clears and re-probes capabilities), Disconnect on the server's menu, selection primes `DatabasePrivileges`, Options' icon style rebuilds the tree. Tests: kinds/loader wiring, selection survival (overloads included), reload release/cancel, loaders over pgmotest fakes (databases, tables, roles, refusal text), mutation-checked; driven in tmux on pg18 and pg15 against a fixture database (every folder, template0 and a closed database, F5 picking up a new overload, icon switch, context-menu Disconnect, Ctrl+Q). What is left out: `docs/open-threads.md` § P8.1.)*
- [x] P8.2 Table children: Columns, Constraints, Indexes, Triggers, Policies, Partitions, Rules, Statistics. *(done 2026-12-02 from gossms `765e0891e2a3` (`loadTableChildren` and its folders) as `explorer_relations.go`: a table, view, materialized view and foreign table are expandable, each with the folders PostgreSQL allows on it (`relationFolders`: a table all eight, Partitions only when partitioned; a view Columns, Triggers, Rules; a materialized view Columns, Indexes, Statistics; a foreign table Columns, Constraints, Triggers). A folder carries its relation (`nodeData.Relation`) and reads it by name, then its parts (pgmo's part reads refuse a Ref); a part carries the relation's name in `nodeData.Table`, which is in `nodeKey`. Labels: column `name (type, null|not null)`, constraint `name (Primary Key|Unique|Foreign Key|Check|Exclusion[, Not Valid][, Not Enforced])`, index `name (method[, Unique][, Invalid])`, policy `name (command[, Restrictive])`, rule `name (event[, Instead])`, partition `schema.name (bound)` (a detaching one marked), a statistics object schema-qualified only when in another schema than its table; a disabled trigger or rule and an invalid index dimmed. A partition is a table node of its own, nested partitions under their parent's Partitions. Tests: folder shapes, the Partitions loader over pgmotest fakes, part keys, labels, a non-relation refused, mutation-checked; driven in tmux on pg15 and pg18 against a fixture database (every folder on a table, view and materialized view, two-level partitions, F5 on Columns picking up a new column, the disabled trigger dimmed, pg18's NOT NULL constraints left out, Ctrl+Q). What is left out: `docs/open-threads.md` § P8.1.)*
- [x] P8.3 Group by Schema toggle (Alt+G) kept — off means flat `schema.name` lists like goSSMS's default. *(done 2026-12-03 from gossms `765e0891e2a3` (`explorer_group_schema.go`, the `flat`/`groups` state, Reload's group redirect): View > Group by Schema (✓), Alt+G whatever has focus (Alt+Shift+G too, not Ctrl+Alt+G), and the `[⋮]`/`[Σ]` title button; session only, off at startup. Grouped (`groupedFolderTypes`): Tables, Views, Materialized Views, Foreign Tables, Functions, Procedures, Aggregates, Sequences, Types, Domains and their System folders — Schemas, Extensions, Event Triggers, FDWs and a relation's folders stay flat. A pure in-place regroup, no query: subtrees, ids and the selection survive (ON opens the group above the selection); groups sort case-insensitively, server order breaking ties (`Sales` and `sales` are two groups); a group's Refresh/F5 reloads its folder; a rebuilt group keeps its expanded state. Tests: gossms's set less filter/drag/Details/follow (shapes, lossless toggle, reload, other families flat, listing parent, group refresh, selection, nested System folder, Alt+G, title button click, glyph), mutation-checked; driven in tmux on pg18 and pg15 against a fixture database (toggle with an expanded table selected, F5 on a group picking up a new table, nested System Tables, a fresh load under ON, the View ✓, Ctrl+Q). Left for P8.4/P8.7: `docs/open-threads.md` § P8.3.)*
- [ ] P8.4 Folder filter, drag-name-into-editor (`"quoted"` only when needed — D14), Details pane with drill-down and charts. Split with the author (2026-12-03) into three stages, each driven before the next: (a) the folder filter, (b) the drag — built now, its drop a status message until P9's editor inserts it — (c) the Details pane.
  - [x] P8.4a Folder filter. *(done 2026-12-03 from gossms `765e0891e2a3` (`explorer_filter.go`, `filter_dialog.go`, the context menu's Filter pair and `insertBeforeRefresh`): Filter Settings… / Remove Filter above Refresh on every folder whose listing takes a `pgmo.ObjectFilter` — Name and Schema on the schema-scoped families and Extensions, Name alone on Schemas, Event Triggers, FDWs, Databases, the role folders, Tablespaces and Settings; a relation's folders and a group get none. Server-side only (`nodeFilter.objectFilter` narrows the loader's own System half; pgMS filters no rows), typed text folded by pgmo, so `CUST` finds `customers` and `"Cust"` `Customers` alone; a value folding to nothing refused on its row; the message line a hint (Settings': any case, as pgmo matches parameter names). The folder labelled "(filtered)", remembered for the session by `IdentityKey`/database/type and restored by `fetchChildren` (a Refresh above it or a reconnect comes back filtered). Tests: pushdown per server-scope listing and a database family (folded value in the args, Schema on `nspname`), merge without aliasing, operators, props per type, remember/restore by identity, `fetchChildren` restore, label/status/reload, grouped filtered folder, menus, the dialog (geometry, rows per folder, refusal, removal, trim, seed, Tab, dropdown, hint), mutation-checked; driven in tmux on pg18 and pg15 against a fixture database (folded and quoted Name, `""` refused, quoted Schema, Group by Schema under a filter, F5 on the database, Remove Filter dimmed then applied, Settings bare vs quoted, Databases and Functions filters, Disconnect + reconnect, Ctrl+Q). What is left out: `docs/open-threads.md` § P8.4.)*
  - [x] P8.4b Drag a node's name into the editor (D14 quoting); the drop inserts at P9. *(done 2026-12-03 from gossms `765e0891e2a3` (`explorer_drag.go`, the arming in `handleMouse`, the drop in `routeRelease`, `NodeAt`, the ghost, `hideExplorer`'s cancel) onto tuikit's `core.Drag`: a fresh Button1 press on an object's row (or a Group by Schema group's) arms it, the drag starts past the threshold with the name drawn beside the pointer, a release back over Object Explorer cancels silently, one under a dialog opened mid-drag drops nothing, and anywhere else says "Drop target must be a query window to insert …" until P9's editor inserts it. `explorerDragText`: `pgsql.QualifiedName` for tables, views, materialized and foreign tables, routines (name only), sequences, types, domains, and — unlike gossms — indexes and statistics objects (PostgreSQL addresses them by schema); `pgsql.QuoteIdent` alone for a relation's other parts and schemaless objects; a setting's name as is; a group its schema. Tests: drop text per type (case, keyword, embedded quote), draggable over every NodeType, arming (scrollbar, blank space, right-click, folder, group), threshold, ghost position, drop message, dialog and hide cancels, mutation-checked through a restore-in-finally script; driven in tmux on pg15 and pg18 (ghost, `"Sales"."Order"`, `app."order"`, `"Qty"`, `app."Big_Idx"`, a folder not dragging, a cancel back on the tree, both group kinds, settings, `app."Total"`, a database, Ctrl+Q).)*
  - [x] P8.4c Details pane with drill-down and charts. Split with the author (2026-12-03) into two stages, each driven before the next: (c1) the pane on catalog fields alone, (c2) the size columns and the charts. Charts chosen: SPACE BY KIND (Tables / Indexes / TOAST / Other, Other being `pg_database_size` less the rest) and ROWS (live vs dead tuples summed from `pg_stat_all_tables`), each one pgmo read.
    - [x] P8.4c1 The pane. *(done 2026-12-03 from gossms `765e0891e2a3` (`detail_browser.go`, `_runs`, `_sort`, `_drill`, `_group_schema`; no charts, sizes, Delete or Query Store): Object Explorer Details is panel 0 (Ctrl+0, View > Object Explorer Details), following the tree's selection, with the `[⟳]` title button, a per-node cache invalidated by Refresh/F5, the Group by Schema toggle, the node's release and Disconnect, latest-only fetches cancelled on supersede, header sort (`▲`/`▼`, Shift+F10 menu) and double-click drill-down that expands and lands on the row's node. Unlike gossms there are no per-family Details queries: each tree loader attaches the row it built from pgmo's listing (`nodeDetail`, `detail_browser_rows.go`), and the pane re-runs the loader — a folder its own, an object its listing parent's narrowed by Name (quoted; a setting's bare) and Schema to that one object, so a record is as fresh as its fetch; an object gone says "… no longer exists — refresh <folder>". Folders list one row per child in per-family columns (System sub-folders as label rows); records lead with the object's folders ("Folder", as SSMS), then Name, Schema or Table, Type, the columns and the family's extra fields; the server's record is `Server.Info`. A grouped folder lists Name/Objects per schema (a row drills into its group); a group its folder's rows in its schema. Permission refusals show the server's sentence (`displayError`, now also the tree's error node). Tests: cache/refresh/invalidate/forget/purge, supersede and cancellation over `pgmotest.Hold`, narrowed listing args, dropped object, cells per column set with no repeated property, record order, sort and drill (ported), grouped rows and drill, app wiring (selection, F5, Disconnect, Alt+G), mutation-checked; driven in tmux on pg18 and pg15 against a fixture database (server, Databases, a database's folders, Tables flat and grouped, a group, a partitioned table and its partition, every part folder of a table, column and statistics records, overloaded functions, procedures, sequences, types, domains, extensions, roles, Settings and DateStyle, an extension member, header sort both ways, `[⟳]` after an outside CREATE, F5, a dropped object, Disconnect, View menu focus, Ctrl+Q). Live fixes: a setting's value type is "Value Type" and a constraint's "Kind", not a second "Type". What is left out: `docs/open-threads.md` § P8.4c.)*
    - [x] P8.4c2 Size columns (Databases, Tables; backfilled as gossms's `backfillRows`) and the chart strip, on new pgmo aggregate reads. *(done 2026-12-03 from gossms `765e0891e2a3` (`detail_browser_backfill.go`, `detail_browser_charts.go`, the progressive stages in `detail_browser_runs.go`). pgmo: `Database.TableSizes(ctx, f)` (one read of every table's `pg_table_size`/`pg_indexes_size`/`pg_total_relation_size`, under the listing's `ObjectFilter`), `Database.SpaceByKind` → `DatabaseSpace` (`pg_database_size` and the `main`/`fsm`/`vm`/`init` forks summed by relkind, shared catalogs left out — counted, Other went negative on the lab; `Other()` clamped at 0), `Database.TupleCounts` (`n_live_tup`/`n_dead_tup` summed, TOAST left out); offline tests mutation-checked (8/8), the version sweep green on pg15 and pg18. pgms: a folder with size columns shows its rows at once with "…" and fills them (`detailFill`): Databases and Template Databases a Size per database (`Database.Size`, fanned out over `fanOut`), Tables and System Tables Data/Index/Total Size from one `TableSizes` read narrowed as the listing is (a schema group's too); a failed read is N/A, a label row blank; cached only once every cell landed, re-sorted if sorted. A database's record adds Size and the DATABASE USAGE strip — SPACE BY KIND (Tables / Indexes / TOAST / Other, MiB) and ROWS (Live / Dead) — with gossms's click-pinned readout, Escape, the grid/strip split and its minimums; a database its pool cannot reach (template0) takes Size from `Database.Size` and shows no strip. Sizes are `core.FormatBytes`, which the sort reads by bytes. Tests: backfillRows (ported), the Databases fill held mid-way, one Tables read with the listing's WHERE and args, refused reads, resort after the fill, a superseded fill not cached, the record's three cases, the strip (ported) and the strip going with its node; 21 mutations caught; driven in tmux on pg18 and pg15 against a fixture database (Databases and Template Databases sizes, template0's record, the strip and both readouts against psql, Tables sizes, header sort before and after an outside TRUNCATE/INSERT and `[⟳]`, Group by Schema groups, System Tables, F5 on the record, narrow and short terminals, Disconnect, Ctrl+Q). What is left out: `docs/open-threads.md` § P8.4c.)*
- [x] P8.5 Properties sheets: Database, Role, Schema, Table (General, Columns, Constraints, Storage, Privileges, Comment), Index, View, Function, Sequence, Extension, Tablespace, Server settings (`pg_settings` grid with source/context/pending restart). Split with the author (2026-12-04) into four stages, each driven before the next; no page is gated until P8.6 (every page editable, the server refuses what the role may not do):
  - [x] P8.5a The framework — `PropDialog`, the apply pipeline and Script Changes (pgmo `WithScript`), Properties on the context menu, Details staleness — with the Schema and Sequence sheets. *(done 2026-12-04 from gossms `765e0891e2a3` (`prop_dialog.go`, `prop_apply.go`, `server_permissions_matrix.go`/`perm_state.go`, `schema_props.go`, `sequence_props.go`). pgmo: `WithStatementObserver` (the chokepoints `exec`, `execIn`, `execSecret` and the signal functions report each statement the server accepted, passwords as the placeholder; inside `InTransaction` held until COMMIT, none on a rollback) and `SecurableKind.Privileges`; offline tests mutation-checked (6/6), a live test on pg15 and pg18. pgms: `PropDialog` (page loads latest per page with repair, the connection guard), the pipeline (dirty pages in order; a failure reloads the pages the observer saw write and keeps the rest; cancel; OK/Apply; Details staleness), Script Changes to the clipboard and a read-only `ScriptDialog` until P9; the shared Privileges page (PUBLIC and every role, a grantee's privileges summarised as `USAGE*, CREATE`, cells cycling Grant / Grant With Grant / (none), the Grantor column, at most four statements per grantee, never CASCADE) and Comment page; Schema Properties (General: owner, static on a system schema; Privileges; Default Privileges read-only; Comment) and Sequence Properties (General: owner — static on a sequence a column owns, 55000 — AS, START, INCREMENT, MINVALUE, MAXVALUE, CACHE, CYCLE, Restart with, Last value; bounds sitting on the old type's limit follow an AS change; Privileges; Comment); Properties... last on a schema's and a sequence's context menu; F1's Properties Dialogs section. Tests: apply order and reload, partial failure (a failing page that wrote reloads, one that did not keeps its edits), Script Changes sends nothing, no-op script, closed connection, `runApplySteps` over the observer, cancel wording, privilege cycle/merge/order/transitions, the form's toggle/apply/revert, sequence changes/bounds/validation, comment, the menu item opening each sheet; 15 mutations caught. Driven in tmux on pg18 and pg15 against a fixture database (schema privileges grant and revoke-grant-option scripted then applied, a grant to PUBLIC, comment edit, owner change through OK with Details refreshed, default privileges, sequence AS/increment/cycle/restart scripted and applied — `nextval` 100 after —, CACHE through OK, a grantee dropped behind the dialog failing Privileges while General landed and reloaded, a smallint bound refused, an owned sequence's static Owner, Ctrl+Q). What is left out: `docs/open-threads.md` § P8.5a.)*
  - [x] P8.5b Database, Role, Tablespace, Extension. *(done 2026-12-04 from gossms `ffa8e8b6afc7` (`database_props*.go`, `login_props.go`/`role_props.go`/`role_general_page.go`, `resource_governor_props.go`'s list editor, `object_explorer.go`'s `ReloadFolders`). pgmo: `Database.Privileges`/`PrivilegesDefault` (datacl through `aclLateral`, golden regenerated, live on pg15 and pg18) and `Extension.UpdateTargets` (`pg_extension_update_paths` through `pg_available_extensions`, swept). pgms: `showReloading` (the tree's folders reload after a write — LOGIN moves a role, IS_TEMPLATE a database, never after Script Changes) and `ReloadFolders`/`folderOf`; the shared Parameters page (`prop_parameters.go`: ALTER … SET defaults in a list editor, a role's per-database ones under a Database column, removals before sets); Database Properties (General: owner, size, encoding/locale; Options: ALLOW_CONNECTIONS — confirmed before closing —, CONNECTION LIMIT, IS_TEMPLATE; Parameters; Privileges CREATE/CONNECT/TEMPORARY through the Server's session; Default Privileges read-only with In Schema; Comment); Role Properties (General: the seven attributes, connection limit, password as a SCRAM verifier with confirmation or removal, expiry in local time or ±infinity, static on a predefined role; Member Of and Members: toggle grids of Granted/Admin and Inherit/Set on 16+, defaults filled on a grant, held rows first, no pg_database_owner, 15's REVOKE ADMIN OPTION FOR; Parameters; Comment); Tablespace Properties (General: owner, location, size; Options: the four planner/I/O parameters, blank resets; Privileges; Comment); Extension Properties (General: SET SCHEMA when relocatable, UPDATE TO a reachable version; Members read-only; Comment). Tests: the menu opening every sheet with its pages and database, parameter writes and the form's edit/revert and role scope, valid-until parsing and round trip, role attributes and password checks, membership rows/writes (15 and 16)/toggle following, database options and default-privilege rows, tablespace option changes and validation, extension version items, showReloading after Apply only, ReloadFolders; 13 of 14 mutations caught (the 14th equivalent). Driven in tmux on pg18 and pg15 against fixture objects (database parameters set/added, IS_TEMPLATE + ALLOW_CONNECTIONS false through the confirmation with the node moving to Template Databases, GRANT CONNECT/TEMPORARY WITH GRANT OPTION on a database; a role losing LOGIN moving to Group Roles, CREATEDB, password and VALID UNTIL; membership revoke and GRANT … WITH ADMIN TRUE on 18, REVOKE ADMIN OPTION FOR on 15; a role setting added IN DATABASE with a list value; tablespace option set, refused out of range, reset; hstore 1.4 moved to another schema and updated to 1.8, its targets on 15). What is left out: `docs/open-threads.md` § P8.5b.)*
  - [x] P8.5c Table (General, Columns, Constraints, Storage, Privileges, Comment), Index, View, Function. *(done 2026-12-04 from gossms `ffa8e8b6afc7` (`table_props.go`, `index_props.go`). pgmo: `Table.SetOptions`/`ResetOptions`/`SetTablespace`, `SetIndexOptions`/`ResetIndexOptions`/`SetIndexTablespace` on tables and materialized views, `MaterializedView.SetOptions`/`ResetOptions`/`SetTablespace`, `View.Alter(ViewChanges)` (SET, then RESET (check_option)), `Function.Alter(FunctionChanges)`, `Procedure.Alter(ProcedureChanges)` and both routines' `SetParameter`/`ResetParameter`; statements pinned offline, `scriptChanges` cases, refusals (`alter_refusal_test.go`), 7/7 mutations caught, `TestLivePropertyAlters` on pg15 and pg18. pgms: Table Properties (General: owner, row-level security enable/force, kind, partition key/bound, parents, counts; Columns and Constraints: read-only grid with the selected item's detail; Storage: size, tablespace — asked before a move, not for a partitioned table — and the storage parameters in the shared list editor; Privileges, MAINTAIN on 17+ only; Comment); Index Properties for a table's or materialized view's index (General with its CREATE INDEX read-only; Storage; Comment); View Properties (General: owner, check option, security_barrier, security_invoker; Definition; Columns; Privileges; Comment) and Materialized View Properties (General, Definition, Columns, Storage, Privileges, Comment); Function Properties (General; Options: volatility, STRICT, SECURITY DEFINER, LEAKPROOF, PARALLEL, COST, ROWS on a set-returning one; Parameters: SET clauses; Definition; Privileges; Comment) and Procedure Properties (General with SECURITY DEFINER; Parameters; Definition; Privileges; Comment), the overload found by the node's argument types. Tests: the menu opening every new sheet with its pages, storage writes and the move confirmation, MAINTAIN by version, column/constraint texts and the detail following the grid, function changes and validation, overload picking, routine parameters, view changes; mutations caught. Driven in tmux on pg18 and pg15 against a fixture database (RLS + a new storage parameter scripted then applied; an index moved to an in-place tablespace through the confirmation; a view's check option removed and barrier set; a procedure made SECURITY DEFINER through OK; the text overload of an overloaded function altered, the other untouched; a set-returning function's ROWS on 15; a materialized view's index comment on 15; 7 table privileges on 15). What is left out: `docs/open-threads.md` § P8.5c.)*
  - [x] P8.5d Server settings grid (`pg_settings`, `ALTER SYSTEM`, source/context/pending restart). *(done 2026-12-05 from gossms `ffa8e8b6afc7` (`server_props_advanced.go`'s sp_configure grid and `configApply`'s RECONFIGURE). pgmo: `Server.ConfigLoadTime` (`pg_conf_load_time()`, swept) and `Server.ReloadConfigurationAndWait(ctx, timeout)` — reload, then poll until a session reports a later load time, since `pg_reload_conf()` returns before the sessions take it (a re-read right after Apply saw old values, found driving it); offline tests 6/6 mutations, `TestLiveSettings` and the sweep on pg15 and pg18. pgms: Server Settings (`server_settings_props.go`), Properties... on the Settings folder and on each setting (opened on it, scrolled to it): Settings — a filter over name, category and description, the grid (Name, Value, Change, Unit, Source, Context, Pending Restart), the selected parameter's New value and Reset (ALTER SYSTEM RESET, offered when postgresql.auto.conf has its line or the files are unreadable) above its details (description, context explained, type, allowed values, default, value at session start, source with file:line, its auto.conf line, ALTER SYSTEM allowed); an internal parameter read-only; a bool's word and a plain number's range checked before sending; Apply writes each change in name order then reloads, also after a later write failed, and waits for the reload to land (`ReloadConfigurationAndWait`) so the re-read page shows the new values and pending restarts; a parameter pending a restart starts New value at the files' value, so the running value typed back undoes it; the filter and selection survive the reload; the Settings folder reloads after a write. Configuration Files — pg_file_settings read-only, a note for a role that may not read it. F1 lists it. Tests: writes and order, list values split, trimming, reset, Revert, Change column live, failure still reloading, the reload wait and Script Changes reading nothing, editability (internal, auto.conf line, files unreadable), focus and scroll, filter commit and the empty filter, the place kept across a reload, validation, the pending-restart baseline, both pages without pg_file_settings, the menu on folder and setting; 24 mutations caught (a 25th, the Value column's width, is cosmetic and survives). Driven in tmux on pg18 (log_min_duration_statement set by Script Changes then Apply, reset; max_prepared_transactions to 5 — pending restart in the grid, the note and the tree — then 0 back clearing it, then reset; Configuration Files) and pg15 (statement_timeout 90s and reset; Configuration Files); both clusters' auto.conf left as found. What is left out: `docs/open-threads.md` § P8.5d.)*
- [x] P8.6 Permission gate (`internal/tui/gate`): rights are PostgreSQL privileges and role attributes; fail-open on unprobed connections (goSSMS's rule); `docs/db-rules.md`. *(done 2026-12-05 from gossms `ffa8e8b6afc7` (`internal/tui/gate`, `prop_dialog.go`'s `pageReadOnlyReason`). pgmo: `Capabilities.Roles` (`RoleAccess{Privileges, Admin}` per role: `pg_has_role` USAGE and MEMBER WITH ADMIN OPTION, three arrays aggregated in one LATERAL scan of `pg_roles`, misaligned arrays refused), `HoldsPrivilegesOf`/`AdminOf` reporting a role created since as unknown; offline tests, mutations caught, `TestLiveCapabilities` (an ADMIN member, a NOINHERIT member) green on pg15–pg18, the version sweep on pg15 and pg18. pgms: `gate` — `Right` (Superuser, the four attributes, Ownership, GrantOption, Self, RoleManage, RoleAlter, RoleGrantor), `Facts` (the cached probe and the version), `Target` (owner, ACL, role and its SUPERUSER/REPLICATION); `RightsAllow` the one rule (unprobed, superuser, empty set: offered; an unknown role: offered), `AllowsAll`, `AllowsAny`; `RequiresText`/`ReadOnlyReason`/`ReadOnlyReasonAny`; the named sets (`OwnerRights`, `PrivilegeRights`, the role sets, `RoleAttributeRights` by version, `LeakproofRights`); `Item` for P8.7's menus. Every rule checked live on pg15 and pg18 first (`docs/db-rules.md` § Permission gating: ownership by inheriting membership, NOINHERIT refused; 15's CREATEROLE vs 16's CREATEROLE + ADMIN OPTION; 15's replication-role ALTER; 16's attribute-holder rule for CREATEDB/REPLICATION/BYPASSRLS; a superuser role a superuser's; self password and SET, not comment; LEAKPROOF set by a superuser, cleared by the owner; database options by the owner). Properties: every writable page gated inside its load (`gated`/`ownerGated`/`privilegesGated`): read-only under the banner with no apply — Schema, Sequence, Database, Tablespace, Extension, Table, Index (its relation's owner), View, Materialized View, Function, Procedure pages on ownership, their Privileges pages on ownership or a grant option; Role General (RoleAlter or self, each attribute row by `RoleAttributeRights`), Parameters (RoleManage or self), Comment (RoleManage), Members (RoleGrantor), Member Of (any role grantable); Function Options' Leakproof row; Server Settings rows the role may not ALTER SYSTEM (`CanAlterSystem`), with a note when it may alter none. F1 says so. Tests: the gate's rules by version, sets, attributes, any/all, wording, `Item` over a probed fake; the pages' gating (owner, member, unknown, unprobed, grant option), role rows, Leakproof, settings rows; 30 mutations caught (two equivalent survivors simplified away). Driven in tmux on pg18 and pg15 as a CREATEROLE role through the `role=` custom property against a fixture database: database owned by it editable and CONNECTION LIMIT applied, another's read-only with the banner; a schema owned through an inheriting group editable, another's read-only; a table's Privileges editable on a grant option and SELECT granted (recorded as by the role); roles — on 18 an ADMIN-held role's General with CREATEDB/REPLICATION/BYPASSRLS/SUPERUSER read-only and NOINHERIT applied, an unmanaged role's pages read-only, its own sheet with only the password and Parameters editable; on 15 CREATEROLE alone managing another role and CREATEDB applied; Leakproof read-only; Server Settings read-only with the note. Fixtures dropped. What is left out: `docs/open-threads.md` § P8.6.)*
- [ ] P8.7 New/Rename/Delete dialogs for every family with writes in P4.13; Delete offers `CASCADE` explicitly, never by default. Split with the author (2026-12-05) into three stages, each driven before the next:
  - [x] P8.7a Delete, Rename and Move to Schema: gossms's `objectOp` table (tree and Details pane, a multi-row Delete from the pane), the CASCADE checkbox unticked on every showing, Script, the items gated (`gate.Item`); pgmo's missing drops/renames/moves (aggregates, foreign tables, statistics objects, rules, FDWs) added. *(done 2026-12-05 from gossms `ffa8e8b6afc7` (`explorer_object_ops.go`, `explorer_object_menu.go`, `explorer_object_actions.go`, `detail_browser_ops.go`, the rename follow). pgmo: `Aggregate` Drop/Rename/SetSchema (`name(*)` for no arguments), `StatisticsObject` and `ForeignTable` Drop/Rename/SetSchema, `Rule` and `ForeignDataWrapper` Drop/Rename, `ChildTable.Owner`; exact-statement, refusal and Script cases, live drops green on pg15–pg18, 5 mutations caught. pgms: `objectOps` for every family with writes (Delete, Rename, Move to Schema where the family has it; a part named on its relation, a routine by the overload read); `objectWithheld` (system, predefined role, extension member, template, connected database or role) before the gate; the gate's new `RelationOwnership` (DROP STATISTICS by the table's owner) and `DatabaseCreate` (schema rename) with `DatabaseRenameRights` (ownership and CREATEDB) and the role sets; loaders fill Owner/System/Template/Superuser/Replication/RelationOwner; confirmation with the CASCADE checkbox unticked each showing, Script through `WithScript`, a database's typed confirmation; Rename folds the typed name (`FoldIdent`), the prompt starting at the quoted old name; Move to Schema's schema list at the selection; the selection follows a rename or move (`Follow`, Redirect, the schema group opened); the Details pane's multi-row Delete gated per row; `runWithProgress`. F1 says so. Tests: menus per type and position, withholds, gating, CASCADE, decline, statements per family, Script, typed delete, rename fold and warning, move, follow (parked by a rebuild, ended by its load), refusal, the pane's batch; 43 of 46 mutations caught, the 3 survivors equivalent and simplified away. Driven in tmux on pg18 (database rename/typed delete, template and connected withholds, a 3-table batch by Script then Yes, a CASCADE refusal then cascade, Move to Schema into a collapsed group, column rename, statistics delete, overload delete, aggregate rename/move, FDW cascade, role rename with the MD5 warning) and pg15 as a CREATEROLE non-superuser (ownership notes, schema rename needing database CREATE, a statistics object on its own table deletable but not renamable). Fixtures dropped. What is left out: `docs/open-threads.md` § P8.7a.)*
  - [x] P8.7b The New framework (gossms `new_object_dialog.go`) and the simple New dialogs: Schema, Sequence, Role, Database, Tablespace, Extension. *(done 2026-12-05 from gossms `ffa8e8b6afc7` (`new_object_dialog.go`, `new_schema_dialog.go`, `new_sequence_dialog.go`, `new_database_dialog.go`, `new_login_dialog.go`/`new_role_dialog.go`, the folder menus). pgmo: `SecurableKind.PublicDefaults` (acldefault's PUBLIC part, checked on pg15 and pg18, now also the scripter's) and `Role.IsDatabaseOwnerRole` (OID 6171; the server refuses it members, 0A000). pgms: `newObjectDialog[P]` (one prefetch building every page, the latch and its panic repair, OK/Apply/Script Changes in page order, `created` against a second CREATE, `createFailed` naming the page after a landed CREATE) and `dbFolderDialog` (a database's folder or a schema group, reloaded after); shared pages (`new_object_pages.go`): the typed name folded (`FoldIdent`), refused empty, over 63 bytes or taken, the Owner picker, Privileges starting PUBLIC at its kind's defaults, Comment. Dialogs: Schema (AUTHORIZATION), Sequence (schema picker at the group's schema, UNLOGGED, every option, defaults left out, bounds checked as the server works them out, CREATE on the schema from its ACL), Role (attributes from CREATE ROLE's defaults, each gated read-only, password as a verifier, IN ROLE gated per role, ROLE/ADMIN linked toggles, `pg_database_owner` not offered), Database (owner, template, tablespace, strategy, encoding and locale by version, connections, Is template), Tablespace (owner, location, the four options), Extension (not-installed ones, version, schema unless fixed, CASCADE, the control file's facts, an untrusted one refused to a non-superuser). Menus (`explorer_new_menu.go`): New <object>... leading each folder's menu and on the server node, gated — the gate's new `SchemaCreate` right and the create sets, every rule checked live on pg15 and pg18 first (`docs/db-rules.md` § Permission gating). Tests: the shell (OK order, Apply once, Script sends nothing, preflight refusals on page 0, a refused CREATE vs a failed later page), every dialog's statement and refusals by version and probe, the menus and their gating, the gate's rules; 41 of 42 mutations caught (the survivor, `SchemaCreate`'s explicit PUBLIC test, equivalent: PUBLIC's empty grantee reads as held), the empty-script guard found unreachable and removed; `-race` found the folder dialogs' fetch reading `dbName` off the UI goroutine (a reopen rewrites it), fixed by passing the showing's database to `fetch`. Driven in tmux on pg15 (New Database with a connection limit, PUBLIC's TEMPORARY revoked and a comment, by Script then OK; New Schema `"Sales"`, a second Apply refused; New Sequence from a schema group, a duplicate and a bad start refused, a descending one created; as a CREATEROLE role New Role with CREATEDB and IN ROLE) and pg18 (New Database into an expanded folder; New Extension earthdistance with CASCADE; New Role from Login Roles with password, IN ROLE, ADMIN member and comment; New Tablespace's options validated and the server's refusal shown; as a CREATEROLE role: New Database/Tablespace/Schema/Extension greyed with their notes, New Sequence refused in a schema without CREATE and created in one with it, New Role's CREATEDB/REPLICATION/BYPASSRLS/SUPERUSER read-only and joining a role without ADMIN refused). Fixtures dropped. What is left out: `docs/open-threads.md` § P8.7b.)*
  - [ ] P8.7c New Table, Index, View, Materialized View, Function, Procedure, Type, Domain, Trigger, Policy, Event Trigger.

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
| T7 | `controls.TreeModel`: the lazy tree model behind `TreeView` (gossms round-14 item 1, author's own work — in progress in both working trees at the end of P0) | pgms's Object Explorer (P8) is its second user | Non-breaking (additive) | gossms's Object Explorer moves onto it (its own round 14) | None |

**Status:** T1–T4 approved (2026-11-20). T1, T2 landed in tuikit `7be0e96`.
T3 (`core.ParseClock` behind `controls.TextCellKey`; LSNs stay pgms-side) and
T4 (comment fix) are applied in tuikit, uncommitted. T5 is decided at P11, T6
at P12; T7 is tracked only — if it has not landed by P8, pgms copies gossms's
Object Explorer pattern. Until approved, pgms copies the gossms code it needs
and notes the copy for later replacement.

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
| `logging_collector = off` on every cluster: no log files for SQL to read (found 2026-11-29) | P6.4, P11.6 | `ALTER SYSTEM SET logging_collector = on`, `log_destination = 'stderr,csvlog,jsonlog'` applied on all four 2026-11-29; **restart pending**. The `radu` NOPASSWD rule for `pg_ctlcluster 1[5-8] main restart` is listed by `sudo -l` but refused when run (the hosts use sudo-rs 0.2.13), so a restart needs the password |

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
