# Suggestions: pgMS compared with other PostgreSQL tools

Ideas for features and changes, as of 2026-12-26. This is not a plan and
commits to nothing: planned work is in `open-threads.md`, settled questions in
`decisions.md`.

Compared with pgAdmin 4 (9.20), DataGrip, DBeaver, pganalyze and monitoring
TUIs. pgMS's side was read from `README.md`, the F1 help, `cli.md` and
`open-threads.md`. The other tools' side rests on release notes, web search
and general knowledge of them, not on hands-on testing; check a specific
claim before relying on it.

## Where pgMS already does well

Keep these; they are reasons to choose it.

- One static binary that works over SSH, with no web server or JVM.
- EXPLAIN viewer with graph, tree, node summary, plan comparison, and actual
  plans rolled back by default.
- Permission-aware menus that say why an action is unavailable.
- Script Changes on nearly every write.
- A CLI with safety classes, made for scripts and AI agents. The other tools
  compared here have nothing equivalent built in.
- Activity Monitor, blocking tree, progress views, server log and replication
  dashboard in the same program as the query editor.

## Biggest gaps

In the order I would value them.

### 1. Editing data in a grid

pgAdmin, DataGrip and DBeaver all let you change rows in the result grid. pgMS
has no data editor, which is probably the first thing a new user misses.

- Open a table's rows for editing, with a filter and sort.
- Edit, insert, duplicate and delete rows; set NULL or DEFAULT explicitly.
- Require a primary key or unique index; otherwise open read-only.
- Show the statements before they run, and apply them in one transaction.
- Detect a row changed by someone else (compare `xmin`).
- Follow a foreign key from a cell to the referenced row, and back.
- A record (one row, vertical) view for wide tables.

### 2. Query history and saved snippets

pgAdmin and DataGrip keep every statement run. pgMS keeps none.

- History per server and database: time, duration, row count, error.
- Search it, reopen an entry in a query window.
- Do not store statements that carry passwords; offer to turn history off.
- Named snippets (pgAdmin's macros), with parameter placeholders.

### 3. Finding objects

In a database with thousands of objects, walking the tree is slow.

- A "go to object" box with fuzzy matching across schemas.
- Search in routine and view definitions. pgmo already has
  `SearchDefinitions` and the CLI uses it; the TUI does not.
- Search column names.

### 4. Import and export from the TUI

The CLI has `data import`, `export`, `sample` and `profile`; Object Explorer
users cannot reach them.

- Import Data... on a table: file, column mapping, preview, truncate option.
- Export Data... on a table or view, streaming past the grid's row limit.
- Create a table from a CSV file, guessing the column types.
- Copy selected rows as `INSERT`, `IN (...)` list, Markdown.
- Copy a table to another server or database.

### 5. Health checks and tuning advice

pgAdmin now has dashboards and optional AI reports; pganalyze is built around
advice. pgMS collects much of the raw data already.

A single **Health Report** per database, each finding with its evidence and a
script to fix it:

- Unused, duplicate and invalid indexes; foreign keys without an index.
- Dead tuples and bloat estimates; tables autovacuum is not keeping up with.
- Transaction ID and multixact wraparound distance.
- Sequences near their limit; tables without a primary key.
- Long "idle in transaction" sessions, old prepared transactions, inactive
  replication slots holding WAL.
- Low cache hit ratio, checkpoints forced by `max_wal_size`, temp file spill.
- Security: `trust` lines (from `pg_hba_file_rules`), superuser logins, md5
  passwords, `public` with CREATE on a schema.

Also a per-table statistics page: scans by type, last vacuum and analyze, size
split between heap, indexes and TOAST.

**Index advice** would reopen the dropped "missing-index suggestions"
(`decisions.md`). The new fact to point at is the `hypopg` extension, which
lets the planner cost an index that does not exist. "What if this index
existed?" in the EXPLAIN viewer is a contained version of it.

### 6. Schema compare

pgAdmin (Schema Diff), DataGrip and DBeaver compare two databases and write
the migration script. pgMS already has a scripter checked against `pg_dump`,
which is the hard half.

- Compare two databases or schemas, possibly on different servers.
- Show differences per object, side by side.
- Produce a script, never apply it automatically.
- Data compare for small tables is a possible later addition.

### 7. Diagrams

pgAdmin, DataGrip and DBeaver draw ER diagrams. A terminal cannot match them,
so keep it modest.

- "Relations" view: one table with what it references and what references it,
  expandable one level at a time.
- Export a schema as Mermaid or DOT text for drawing elsewhere.

## Smaller improvements

### Query editor and results

- Variables and parameter prompts (`$1`, `:name`).
- Filter and search within a result grid.
- Freeze columns, hide columns, sum/average of a selection.
- Re-run a query on an interval (psql's `\watch`).
- Common psql meta-commands: `\d`, `\dt`, `\x`, `\timing`, `\copy`, `\i`.
- Charts from a result set.
- Pin a result so the next run does not replace it.
- Run one script against several servers.
- A production marker: a colour per connection, a read-only connection
  option, and a warning for `UPDATE` or `DELETE` without `WHERE`.

### Object management

Gaps already noted in `open-threads.md` that a pgAdmin user would hit:

- Properties for foreign tables, triggers, policies, types and domains.
- Editing columns and constraints in Table Properties, ideally a table
  designer that writes the `ALTER` statements.
- Server Properties: version, uptime, settings summary, extensions available.
- Nodes for casts, operators, collations, text search objects and languages.
- A partitioning view: bounds, sizes, create, attach and detach partitions.
- A grant wizard: one privilege set on many objects, plus default privileges.
- A `pg_hba.conf` viewer that shows parse errors.
- Extension management: available versions and updates.

### Maintenance and operations

- Maintenance on a schema or a multi-selection, with VERBOSE, PARALLEL,
  SKIP_LOCKED and INDEX_CLEANUP.
- A progress dialog that can be hidden, as backup's can.
- `amcheck` in the TUI (the CLI has `maint checkdb`).
- Selective restore from an archive's contents list.
- Scheduled backups. PostgreSQL keeps no schedule, so this would mean writing
  cron or Task Scheduler entries that run the CLI.
- Show WAL archiving state and the age of the last backup known to pgBackRest
  or Barman, where present.

### Monitoring

- Sort and filter on Processes and Blocking, with auto-refresh.
- Alerts while the Activity Monitor is open: blocking over N seconds, lag over
  a threshold, wraparound near.
- Keep Top Queries snapshots on disk so they can be compared across sessions.
- A wait event history per query, from sampling.
- Collect plans from `auto_explain` entries in the server log and open them in
  the plan viewer.
- Deadlock reports from the log (already P16.3).

## PostgreSQL 19

Released 2026-11-19, after pgMS's tested range of 15 to 18. Support for it
probably matters more than most items above.

- `REPACK` and `REPACK (CONCURRENTLY)` in the Maintenance menu.
- `pg_stat_autovacuum_scores` and `pg_stat_lock` in Activity Monitor.
- Highlighting, completion and the CLI classifier for new syntax, such as
  `ON CONFLICT DO SELECT`.
- A lab cluster and the version gates checked against it.

## Ecosystem

- Extensions worth their own views when installed: TimescaleDB, PostGIS
  (geometry preview), pgvector, pg_partman, pgaudit, pg_stat_kcache.
- Connection poolers: a PgBouncer admin console view.
- SSH tunnels and client certificates (`sslcert`, `sslkey`) in the Connect
  dialog; both are common needs for remote servers.
- Server groups and colours in the connection list.
- AI help, optional and off by default: explain a plan or an error, draft a
  query from the schema. Sending schema or data to a service is a privacy
  decision for the user. Exposing the CLI as an MCP server would get much of
  the value without pgMS calling any model.

## Probably not worth it

- A PL/pgSQL debugger: needs the server-side `pldbgapi` extension and is a
  large amount of UI for few users.
- Support for other database engines.
- A full graphical ER designer or a visual query builder.
- Managing pgAgent jobs, while pg_cron is supported.

## If only a few

1. Data editing in the grid.
2. PostgreSQL 19 support.
3. Query history.
4. Go to object and definition search.
5. Health report.

## Sources

- [pgAdmin news](https://www.pgadmin.org/news/)
- [pgAdmin 4 v9.19](https://www.postgresql.org/about/news/pgadmin-4-v919-released-3426/)
- [PostgreSQL 19 release announcement](https://www.postgresql.org/about/news/postgresql-19-released-3449/)
- [DataGrip 2026.1](https://www.jetbrains.com/datagrip/whatsnew/2026-1/)
- [DataGrip 2026.3](https://blog.jetbrains.com/datagrip/2026/11/05/datagrip-2026-3-agentic-development-with-jetbrains-air-cross-database-queries-duckdb-support-and-major-ux-improvements/)
