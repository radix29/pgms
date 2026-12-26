# Plan: PostgreSQL 19, object search, health report, HypoPG

Written 2026-12-26. Follows from `suggestions.md`. Delete each item as it is
done; record settled choices in `decisions.md`.

Sources for PostgreSQL 19 and HypoPG are their published release notes and
docs. Every phase was checked live.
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

## Phase 5: HypoPG what-if indexes (done 2026-12-26)

Settled choices are in `decisions.md` § What-If Index.

## Phase 6: missing index suggestions (done 2026-12-26)

Settled choices are in `decisions.md` § Index suggestions.

## Every phase

- F1 help, README, `ARCHITECTURE.md` package map rows, `cli.md` for new verbs.
- Announce any tuikit change first and build gossms against it.
- `gofmt`, `go vet`, `staticcheck`, `deadcode`; live tests; drive the built
  binary in tmux (`verification.md`).

## Decided (the author, 2026-12-26)

- None of this goes into v0.1.0.
- The lab gets `pg19` (ubusql1, port 5419) and HypoPG on ubusql1 and ubusql2.
- `Ctrl+P` opens Find Object.
- Missing index suggestions may be built if phase 6 passes its go/no-go (it did).
