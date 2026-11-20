# Database and permission rules

Rules for the code between the UI and pgmo — permission gating, emitted SQL,
Object Explorer filters, query execution. Each entry should name the bug that
made it a rule. goSSMS's `docs/db-rules.md` is the model; its rules apply
where the mechanism is the same.

## Permission gating

Target design (P8.6), carried over from goSSMS:

- **The gate fails open.** An action is withheld only when the server
  answered "no" to every right that would permit it; an unprobed connection
  or a failed probe leaves it offered (the server still refuses).
- **One function decides**: the Properties banner and the menus use the same
  `gate.RightsAllow`, never a second copy.
- **Gate on Object Explorer's connection**, never a panel's own dial.
- **Rights are what the server checks.** In PostgreSQL that is: role
  attributes (`rolsuper`, `rolcreatedb`, `rolcreaterole`, `rolreplication`,
  `rolbypassrls`), membership in predefined roles (`pg_monitor`,
  `pg_read_all_stats`, `pg_signal_backend`, `pg_read_server_files`,
  `pg_maintain` on 17+), object ownership (most `ALTER`/`DROP` need it, or
  membership in the owning role) and privileges (`has_table_privilege`,
  `has_schema_privilege`, `has_database_privilege`, `has_function_privilege`,
  …). Ownership is a right of its own: a privilege never grants `ALTER`.
- **A superuser bypasses every check** except `pg_hba.conf` and RLS `FORCE`
  for table owners; the probe records it once.

## SQL and filters

- **Identifiers** go through `pgmo/pgsql.QuoteIdent`, literals through
  `pgsql.QuoteLiteral`; a name inside a literal (`'schema.table'::regclass`)
  needs both: `QuoteLiteral(QualifiedName(s, n))`.
- **Bind parameters** (`$1`) wherever PostgreSQL accepts them; utility
  statements (DDL, `SET`, `VACUUM`) cannot take parameters.
- **Schema-qualify every catalog read** (`pg_catalog.…`); never rely on the
  user's `search_path` for pgMS's own reads.
- **`regclass`/`regproc` casts fail on missing objects**: use `to_regclass`
  and friends where "not found" is an expected answer.
- **Functions are identified by signature**, never by name alone — overloads
  are ordinary.
- **Filters are pushed into the query**, as goSSMS's Object Explorer filters.
- **Writes that cannot run in a transaction** (`CREATE INDEX CONCURRENTLY`,
  `VACUUM`, `CREATE DATABASE`, `ALTER SYSTEM`) are refused inside
  `InTransaction` by pgmo, not discovered by the server's error.

## Query execution

- One dedicated connection per query tab; the session persists between runs.
- A statement's notices arrive in order with its results (pgmo's notice hook).
- After an error inside a transaction the session is in the *failed* state;
  pgMS shows it and does not auto-rollback.
- `COPY … FROM STDIN` / `TO STDOUT` in the editor is refused with a message
  until P9 decides a file mapping; psql meta-commands (`\d`, `\i`) are not
  SQL and are reported as such.
