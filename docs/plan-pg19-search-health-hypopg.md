# Plan: PostgreSQL 19, object search, health report, HypoPG

Written 2026-12-26. Follows from `suggestions.md`. Delete each item as it is
done; record settled choices in `decisions.md`.

Sources for PostgreSQL 19 and HypoPG are their published release notes and
docs. Phase 1's facts were checked on `pg19`; the rest has not been run yet.
Verify each fact live before writing code that depends on it.

## Order

| Phase | Content | Depends on |
|---|---|---|
| 0 | Lab setup | the author |
| 1 | PostgreSQL 19: nothing breaks | 0 |
| 2 | PostgreSQL 19: new features | 1 |
| 3 | Go to object and definition search | none; can run first or in parallel |
| 4 | Health report | 1 (so it is built against 19 too) |
| 5 | HypoPG what-if indexes | 0 |
| 6 | Missing index suggestions (optional) | 5, and its go/no-go |

## Phase 0: lab setup (done 2026-12-26)

`pg19` (19.0, ubusql1:5419) is up and HypoPG 1.4.6 is in `radu` on all five
clusters (`testing.md`). PostgreSQL 19 client tools are in `~/.local/pg19/bin`,
copied from ubusql1; the system `pg_dump` is still 18, so point pgMS's client
tools directory there to back up a 19 server.

## Phase 1: PostgreSQL 19, nothing breaks (done 2026-12-26)

Settled choices are in `decisions.md` § PostgreSQL 19: compatibility.

## Phase 2: PostgreSQL 19, new features (done 2026-12-26)

Each is gated to 19 and hidden below it. Choices: `decisions.md` § PostgreSQL 19:
new features.

1. **Repack** in the Maintenance menu (database, table, materialized view):
   plain, `ANALYZE`, `USING INDEX`, `CONCURRENTLY`.
   - New `maintenance.Command`, pgmo write method, progress row, prompt that
     states the lock, and a CLI verb.
   - Grey `CONCURRENTLY` with the reason where the server refuses it: no
     primary key or index replica identity, unlogged, partitioned,
     materialized view.
   - Keep Vacuum Full and Cluster; word Repack as their replacement.
2. **Activity Monitor**: a lock statistics section (`pg_stat_lock`) and
   recovery status (`pg_stat_recovery`).
3. **Autovacuum priority**: `pg_stat_autovacuum_scores` in the table pane, and
   in the health report (phase 4).
4. **EXPLAIN**: the `IO` option for actual plans, shown in Node Properties.
5. **Completion and Properties**: the new settings, the storage parameter
   `autovacuum_parallel_workers`, `ALL SEQUENCES` on publications (read only).

## Phase 3: go to object and definition search

The TUI side of what pgmo (`Search`, `SearchColumns`, `SearchDefinitions`) and
the CLI's `object search` already do. goSSMS has no object search dialog to
port, so check once more at build time and otherwise design it here.

### Dialog

- Opened from Tools > Find Object... and from a database's context menu.
  Key: `Ctrl+P` (no existing binding found).
- Fields: text, database (defaults to the selected one), mode, kinds, "include
  system objects".
- Modes: **Names**, **Columns**, **Definitions**.
- Results grid: type, schema, name, table or column.
- Actions: Enter shows the object in Object Explorer; also Script As and
  Properties; for a definition hit, open the script with the first match
  selected.

### Behaviour

- Names mode searches as you type, debounced, with the previous query
  cancelled. Definitions mode searches on Enter only.
- Matching follows the existing rules (`decisions.md` § Filters fold typed
  text): names fold as identifiers, definition text is matched as written.
- Cap the result count and say when it is cut.
- One database at a time. "All databases" would open a pool per database;
  leave it out.

### Work

- **Reveal in Object Explorer** is the main new code: expand database, schema
  or folder and select, with Group by Schema on or off, filters active, system
  folders, triggers under their table. Reuse the follow logic used after a
  rename (`object_explorer.go`). A filtered-out object needs a message, not a
  silent failure.
- Fuzzy matching is **not** in this phase: pgmo matches substrings. Rank exact,
  then prefix, then substring on the client. Add fuzzy later only if this
  proves too weak.

**Done when** each result kind can be revealed in both tree layouts, on a
database with thousands of objects, without blocking the UI.

## Phase 4: health report

### Shape

- `internal/health`, headless like `internal/maintenance`: a list of checks,
  each with an ID, a minimum version, a required privilege and a run function.
- pgmo supplies the reads; add what is missing there. Existing ones to reuse:
  `TableStats`, `IndexStats`, `SequenceStats`, `ReplicationSlots`, `Sessions`,
  `DatabaseStats`, `CheckpointerStats`.
- A finding: severity, check ID, object, evidence (the numbers), explanation,
  optional fix script.
- TUI: a panel opened from a database's context menu, grouped by severity.
  Actions: go to object, open fix script in a query window, export.
- CLI: `maint health [--check …] [--min-severity …]`, class `read`, with the
  usual envelope.

### Rules

- Read only. A fix is a script the user runs; nothing runs from the panel.
- A check that could not run says **not checked** and why. It never counts as
  passed.
- Show when statistics were last reset next to every usage-based finding.
- Each check has its own statement timeout; one slow or failing check does not
  stop the rest.
- Write each query against `pg15` and `pg18` first, then `pg19`.

### First set of checks

| Check | Notes |
|---|---|
| Invalid indexes | From a failed `CONCURRENTLY` build. |
| Duplicate indexes | Same columns, operator classes, collations, order, predicate and expressions. |
| Unused indexes | Exclude primary key, unique, exclusion and replica identity. Warn that standbys keep their own counts. |
| Foreign keys without an index | |
| Tables without a primary key | |
| Dead tuples, overdue autovacuum or analyze | Use per-table thresholds, not only the global settings. |
| Transaction ID and multixact age | Database and table level. |
| Sequences near their limit | Against the column type too: `integer` fed by a `bigint` sequence. |
| Old transactions, idle in transaction, old prepared transactions | |
| Inactive or lagging replication slots | WAL retained. |
| Cache hit ratio, requested checkpoints, temp files | Server section. |
| Security | `pg_hba_file_rules` errors and `trust` lines (superuser; the view has fewer columns on 15), MD5 verifiers, superuser logins, `PUBLIC` CREATE on a schema. |

### Second set

- Bloat: `pgstattuple_approx` when installed, run on request because it reads
  the table. No catalog-only estimate at first: it is often wrong.
- Autovacuum scores (19).

**Done when** each check has a live test that creates the condition and one
that shows it quiet, and a non-superuser run shows "not checked" correctly.

## Phase 5: HypoPG what-if indexes

A hypothetical index exists only in one session's memory, so everything runs
on the query window's session.

### Features

- **What-If Index** in the Execution Plan tab and Query menu: enter one or more
  index definitions, or start from a plan node (table and filter columns
  filled in from it).
- Run estimated EXPLAIN without and with them, and open the two in the existing
  plan comparison. Show the cost change, whether each index was used and its
  estimated size (`hypopg_relation_size`).
- **Hide Index** (1.4.0+): what the plan would be without an existing index.
- The `CREATE INDEX [CONCURRENTLY]` script for one worth keeping.
- CLI: `plan estimated --hypothetical-index <ddl>` (repeatable) and
  `--hide-index <name>`, class `read`.

### Rules

- Extension absent: say so and offer the `CREATE EXTENSION hypopg` script.
  Never install it silently.
- Schema-qualify the functions from `pg_extension.extnamespace`.
- Pass the definition as a bound parameter. HypoPG ignores statements that are
  not `CREATE INDEX`; refuse them in pgMS with a message.
- Drop only the indexes pgMS created (`hypopg_drop_index`), not
  `hypopg_reset`, which would remove the user's own. Do it even after an error
  or cancel.
- Estimated plans only: `EXPLAIN ANALYZE` ignores hypothetical indexes. Say so
  in the UI.
- Supported access methods: B-tree, BRIN, hash, bloom. Not GIN or GiST.
- Verify live: behaviour inside an open transaction, with `$n` parameters
  (generic plans are undocumented), on partitioned tables, and which privileges
  the functions need.

**Done when** a comparison can be driven from the built binary and no
hypothetical or hidden index remains in the session afterwards.

## Phase 6: missing index suggestions (optional)

This reopens "missing-index suggestions" under `decisions.md` § Dropped goSSMS
features and the CLI's "No `missing_indexes`". PostgreSQL still records none;
pgMS would propose and HypoPG would test.

**Scope, if done:** one statement at a time, from a query window plan.

1. Candidates from the plan: sequential scans with a selective filter, join
   keys, sorts. Equality columns before range and sort columns. B-tree only.
2. Skip candidates an existing index already covers.
3. Test each with HypoPG, then the best in combination.
4. Report only an index the planner uses **and** that lowers estimated cost by
   a set margin, with cost before and after, size, and a note that write cost
   and real run time are not measured.

**Go/no-go** after phase 5: try the rules by hand on about ten realistic
queries. Build it only if most suggestions are ones a DBA would accept. A
workload-wide advisor over `pg_stat_statements` is out of scope.

## Every phase

- F1 help, README, `ARCHITECTURE.md` package map rows, `cli.md` for new verbs.
- Announce any tuikit change first and build gossms against it.
- `gofmt`, `go vet`, `staticcheck`, `deadcode`; live tests; drive the built
  binary in tmux (`verification.md`).

## Decided (the author, 2026-12-26)

- None of this goes into v0.1.0.
- The lab gets `pg19` (ubusql1, port 5419) and HypoPG on ubusql1 and ubusql2.
- `Ctrl+P` opens Find Object.
- Missing index suggestions may be built if phase 6 passes its go/no-go.
