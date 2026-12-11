# pgms
PostgreSQL Management Studio

**pgMS** is a terminal-based PostgreSQL management application, the
PostgreSQL counterpart of [goSSMS](https://github.com/radix29/gossms). It will
be distributed as a single executable for Linux, macOS and Windows, with no
installer, client libraries or separate drivers.

> **Status: planning.** No release exists yet. The plan, covering pgMS and its
> library [pgmo](https://github.com/radix29/pgmo), is in
> [`docs/PLAN.md`](docs/PLAN.md).

## What it will do (v1)

- **Connect** to PostgreSQL 15 and later: saved connections with history and
  an encrypted password store, libpq service names, `~/.pgpass`, TLS modes
  (`sslmode`), connection strings and URIs.
- **Object Explorer** with Group by Schema, filters, a Details pane (with
  database and table sizes, and a database's space and row charts) and
  Properties dialogs for databases, roles, schemas, tables, views,
  materialized views, functions, procedures, sequences, types, extensions,
  tablespaces, foreign data wrappers, event triggers and server settings;
  New, Rename, Move to Schema and Delete on every family that has them
  (CASCADE only when ticked), each gated on what the connected role may do.
- **Query editor** with PostgreSQL highlighting (dollar quotes included),
  completion that follows `search_path`, a session toolbar (database,
  `search_path`, `statement_timeout`, Autocommit off), Format Document,
  results to grid,
  text or file, notices and errors with SQLSTATE, and Show Value for JSON,
  arrays and pictures in `bytea` cells.
- **Script As** and Generate Scripts for every object family.
- **Maintenance**: VACUUM (plain, ANALYZE, FREEZE, FULL), ANALYZE, REINDEX
  (and CONCURRENTLY), CLUSTER and REFRESH MATERIALIZED VIEW from Object
  Explorer, with live progress from `pg_stat_progress_*` and the lock a
  command waits for.
- **Activity Monitor** over `pg_stat_activity`, locks, blocking, I/O,
  waits and command progress (`pg_stat_progress_*`), with cancel and
  terminate; top queries from `pg_stat_statements`;
  the server log.
- **EXPLAIN viewer**: estimated and actual plans as a graph, a tree, JSON and
  text.
- **Backup and restore** through `pg_dump` and `pg_restore`.
- **Replication** (read-only) and **pg_cron** jobs where installed.

The footer is a status line and, like Midnight Commander's function-key bar,
ten numbered buttons whose actions follow the focused pane (**1Help** and
**10Quit** always; **Alt+1..9** and **Alt+0** press them).

Keybindings, menus and behaviour follow goSSMS wherever the feature exists in
both. A command-line mode like goSSMS's is planned after v1.

## Building from source

Not yet buildable: no Go code exists. During development pgMS builds against
sibling checkouts of `pgmo` and `tuikit` (`replace` directives in `go.mod`);
see [`CONTRIBUTING.md`](CONTRIBUTING.md).

## Documentation

| Document | |
| --- | --- |
| [`docs/PLAN.md`](docs/PLAN.md) | Plan for pgmo and pgMS: phases, feature parity with goSSMS, open questions |
| [`ARCHITECTURE.md`](ARCHITECTURE.md) | Package map, layering, data flow |
| [`docs/testing.md`](docs/testing.md) | The PostgreSQL lab clusters used for testing |
| [`docs/verification.md`](docs/verification.md) | How a change is verified |
| [`CONTRIBUTING.md`](CONTRIBUTING.md) | How to contribute |

## License

pgMS is © 2026 Radu Colceriu and licensed under
[GPL-3.0-or-later](LICENSE).
