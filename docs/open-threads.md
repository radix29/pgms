# Open threads

Open work only: bugs, planned work, and things that could be built. Close an
item by deleting it. A check that could not be run goes to `unverified.md`, an
accepted limitation to `decisions.md` § Accepted limitations.

## Open work

v0.1.0 is released (2026-12-29). Next, in order:

- [ ] W112 Entra Device Code on Azure and Fabric, T028; not a blocker without an
  approved configuration.
- [ ] W113 Drive the rest of `unverified.md` § Not driven live.
- [ ] W119 P16.3 [both]: GSSAPI and `pgaudit`. Neither is in the lab: GSSAPI
  needs a KDC, a keytab and a `gss` line in `pg_hba.conf`, `pgaudit` its package
  and `shared_preload_libraries`. GSSAPI also needs a Kerberos (Windows: SSPI)
  dependency (pgx takes a provider, `pgconn.RegisterGSSProvider`).
- [ ] W120 P16.2 [both]: managed PostgreSQL (AWS IAM, Cloud SQL, service
  detection, non-superuser layouts, Entra persistence).

## Known bugs

## Could be built

Not planned; each waits until wanted.

### Release

- Store packaging: Microsoft Store (its job is commented out in `release.yml`;
  `msstore.yml` and MSIX are not ported), macOS `.app`/Cask.
- `.sql` association on macOS and Windows.
- `.sql` association under Linuxbrew: brew's `share` is not on the desktop
  session's `XDG_DATA_DIRS`, and brew writes no `mimeinfo.cache`
  (`update-desktop-database`), without which pgMS is not offered for `.sql`.

### Connect dialog and status bar

- Fields for `sslcert`/`sslkey`, `target_session_attrs`, `connect_timeout` or
  per-host port; a connection string naming one is refused (a service may set
  them).

### Object Explorer and Details

- pg_cron: gated job menus, Script as, a Delete key.
- NOT NULL among the constraints; a primary-key glyph on columns; INHERITS
  children outside Tables.
- A filter on foreign servers, user mappings or a relation's folders (pgmo takes
  no `ObjectFilter`); an Extension Member filter row.
- pgmo writes these, pgMS does not offer them: foreign wrapper sheet/New, foreign
  table New, Import Foreign Schema.
- A dropped routine's name with its signature.
- An interval column in Details: it would need its own `GridData.Compare`.

### Import, export and copy

- East Asian multi-byte encodings; a format choice in the TUI, which picks by
  extension (`.csv`, `.tsv`, `.jsonl`).
- Completion in Export Data's WHERE/ORDER BY.
- Copy Table: several tables, views, indexes, other constraints, triggers, grants.

### Properties, Server Settings and the gate

- Properties on a Details row or key; server Properties; sheets for foreign
  tables, triggers, rules, policies, statistics, aggregates, types, domains.
- A filter on grantee and membership lists, which show every role.
- Database Properties: default tablespace, role-in-database parameters. Role
  password state.
- Editable columns and constraints; column privileges, `SET LOGGED/UNLOGGED` (not
  in pgmo), per-index size.
- Fragmentation past B-tree. Tablespace Options past 15–18's four.
- Server Settings: a pending-reload marker, typed values, RESET ALL, parameter
  privileges.
- Gate: Parameters pages by parameter; for owner changes, new-owner membership
  and CREATEDB for a database.

### Delete, Rename, Move and New dialogs

- Move to Schema for extensions or relation parts; dropping view columns.
- DROP INDEX CONCURRENTLY, REASSIGN/DROP OWNED (pgmo has OWNED); several objects
  at a time.
- New Sequence's gate and owner; a Parameters page on New Role/Database; narrowed
  Owner and Member Of pickers.
- Selection following a created object.

### Editor and completion

- Resolving `U&"…"`, parenthesised join aliases, temporary tables.
- Bodies: single-quoted or nested dollar quotes; `sql` parameters, `f.p_id`,
  record fields, `RAISE … USING`, `GET DIAGNOSTICS` items, `%ROWTYPE`.
- FROM sequences; DDL names of languages, policies, rules, publications, foreign
  servers, collations, attributes, domain constraints, extensions to create,
  access methods, columns before their table.
- Option lists for publications, subscriptions, FDW `OPTIONS`, `CHECKPOINT`,
  extension access methods, nested lists.
- System columns, unaliased outer columns, composite fields, words no catalog
  lists (`ONLY`, `CURRENT_DATE`).
- Parameters for routine `SET`, `GRANT SET ON PARAMETER`, string values,
  session-loaded extensions.
- `*` expansion of NATURAL, aliased parenthesised joins, `ROWS FROM`,
  `anyelement`, unnamed expressions.
- Pairing around `;` in parentheses; marks on `THEN`/`ELSE`/`EXCEPTION`.

### Query panel, results and formatting

- CLI `type` for user types and with modifiers.
- Picture sniffing under `bytea_output = escape`.
- Format: BEGIN ATOMIC, psql scripts, CTE SEARCH/CYCLE, MERGE RETURNING,
  TABLESAMPLE REPEATABLE.
- Reset to default; saving Autocommit off.

### Scripting and maintenance

- Tree nodes for casts, operators, collations, text search, languages. ALTER
  scripts for foreign tables, sequences, types, domains.
- Generate Scripts: closing a partial selection under dependencies.
- pg_dump 17's `--filter`: thousands of `--table` args may pass Windows' limit.
- Maintenance: schema scope, database CLUSTER, foreign ANALYZE, VERBOSE,
  PARALLEL, SKIP_LOCKED, INDEX_CLEANUP, TABLESPACE; progress that is not modal.

### Activity Monitor, Top Queries and Server Log

- A per-relation I/O view; `IOByProcess` is collected, not drawn.
- A tooltip for Sample names, cut at half the panel.
- Locks/Progress: sort and filter. Relation names for object locks, which show
  numeric `classid`: naming them opens a pool per database.
- Top Queries: footer/toolbar keys; re-pointing the panel on reopening.
- Server Log: a severity selector, tree nodes, a footer action.
- Notifications: remembered channels, reconnect, a footer action.

### EXPLAIN

- Opening psql's aligned output as a plan.
- Statement text for EXPLAIN of several.
- A generic plan in the query window.
- A side-by-side comparison graph; times in the comparison. Opening a `.json`
  plan as text.

### Backup, restore and replication

- Selective restore.
- Globals: restore.
- History: pruning.
- Replication: a WAL Senders or Subscriptions folder, history; New Replication
  Slot; ALTER SUBSCRIPTION … SKIP; a subscription through a foreign server and
  its dead-tuple retention (19); a publication's EXCEPT tables, and its change to
  all tables or sequences (19). pgmo writes all but the slot.
- Script Publication as (pgmo's `ScriptPublication`).

### Command line

- `script db --objects` with a subset of kinds.
