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
  user's `search_path` for pgMS's own reads. That includes function calls and
  cast types (`::pg_catalog.text`; keyword types like `integer` stay bare) —
  pgmo `ARCHITECTURE.md` § Name resolution.
- **`pg_catalog`, not `information_schema`.** `information_schema` hides
  objects the role cannot use, has no OIDs, omits materialized views,
  indexes and extensions, and merges constraints that share a name. pgMS
  reads object metadata through pgmo. Its own catalog reads, if any, use
  `pg_catalog` (pgmo `ARCHITECTURE.md` § Source of truth).
- **`regclass`/`regproc` casts fail on missing objects**: use `to_regclass`
  and friends where "not found" is an expected answer.
- **Functions are identified by signature**, never by name alone — overloads
  are ordinary. DDL names a routine by pgmo's `RoutineIdentity.Signature()`,
  never by `pg_get_function_identity_arguments` or `::regprocedure` text:
  both leave a type unqualified when the session's `search_path` finds it,
  so a script run under another path names another type (pgmo
  `ARCHITECTURE.md` § Identity).
- **Names match exactly.** Two names differing only by case are two
  objects; never `EqualFold`/`ToLower`/`lower()`/`ILIKE` to find an object
  by name. A name the user typed goes through `pgsql.FoldIdent` first
  (`Orders` → `orders`, `"Orders"` → `Orders`, ASCII only); a name read from
  the catalog or a tree node is used as is (pgmo `ARCHITECTURE.md` § Name
  matching).
- **Filters are pushed into the query**, as goSSMS's Object Explorer filters:
  pgMS hands the folder filter to pgmo as an `ObjectFilter`, never filters
  rows itself. Its text is typed input — folded like an identifier, then
  matched exactly (`cust` finds `customers`, `"Cust"` only `Customers`), not
  goSSMS's case-insensitive match; a stored name pre-filled into a filter
  goes in as `pgsql.QuoteIdent(name)` (pgmo `ARCHITECTURE.md` § Object
  filters).
- **System and extension objects are two flags** on every pgmo object
  (`Origin`): `IsSystem` (schema `pg_*` or `information_schema`) and
  `Extension` (the owning extension, `pg_depend` deptype `'e'`). An extension
  member is **not** system — show it, marked, and offer the extension's
  `CREATE EXTENSION`, not the member's DDL, in Script As (its own `DROP` is
  refused, 2BP01). Hiding either is an `ObjectFilter` (`System`,
  `ExtensionMember`), never a pgMS-side test (pgmo `ARCHITECTURE.md` §
  System objects).
- **Writes that cannot run in a transaction** (`CREATE INDEX CONCURRENTLY`,
  `VACUUM`, `CREATE DATABASE`, `ALTER SYSTEM`) are refused inside
  `InTransaction` by pgmo (`refuseInTx`), not discovered by the server's
  error.
- **Passwords only through pgmo**, which sends a SCRAM verifier, never the
  cleartext; pgMS never builds a `PASSWORD` clause. A script shown to the
  user carries the bare `PasswordPlaceholder`; "run" paths that hand a
  script to the server use `WithScriptSecrets` (still a verifier). pgmo
  `ARCHITECTURE.md` § Secrets and passwords.
- **Script Changes is the apply path under `pgmo.WithScript`** — the same
  code the dialog's OK runs, never a second SQL builder, so what the user
  reads is what OK would execute (gossms `prop_apply.go`). Every pgmo write
  captures from handles alone, sends nothing and mirrors nothing there
  (P5.6, held by pgmo's `script_changes_test.go`). Reads still reach the
  server: a later page writes through the handle an earlier page's create
  returned, never an `XByName` of an object only scripted.
- **A multi-step change is one `InTransaction`**, every pgmo call inside it
  taking `fn`'s context. Calls do not nest (`ErrInvalidRequest`): a dialog
  composes its steps in one `fn`. A transaction reaches only its Server's
  current database; another database's step runs after it. A failure `fn`
  swallowed still rolls everything back (`pgx.ErrTxCommitRollback`) — the
  server aborted the transaction. pgmo `ARCHITECTURE.md` § Transactions.

## Query execution

- One dedicated connection per query tab; the session persists between runs.
- A statement's notices arrive in order with its results: the tab's session
  comes from pgmo's `Server.OpenSession(ctx, database, onNotice)`, never
  from a pool (a pool's connections cannot route notices to one tab).
- Cancel is the statement's context ending: on a session pgmo opened the
  server gets a cancel request, the statement fails with 57014
  (`pgmo.IsQueryCanceled`) and the session survives with its state (inside a
  transaction: *failed*). Never close or reopen the tab's session to cancel.
  pgmo's own reads also carry `context.Canceled`; a raw session's error is
  the 57014 alone. pgmo `ARCHITECTURE.md` § Cancel.
- After an error inside a transaction the session is in the *failed* state;
  pgMS shows it and does not auto-rollback.
- `COPY … FROM STDIN` / `TO STDOUT` in the editor is refused with a message
  until P9 decides a file mapping; psql meta-commands (`\d`, `\i`) are not
  SQL and are reported as such.
