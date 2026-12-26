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

## Phase 3: go to object and definition search (done 2026-12-26)

Settled choices are in `decisions.md` § Find Object.

## Phase 4: health report (done 2026-12-26)

Both sets of checks. Settled choices are in `decisions.md` § Health Report; what
the lab cannot show is in `open-threads.md` § Not driven live.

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
