# Decisions

Settled decisions and deliberate exclusions — what stops a settled question
being reopened. Each entry names what was decided and why. Work knowingly
left undone is in `open-threads.md`; the plan is `PLAN.md`.

## Foundations (2026-11-20)

The table in `PLAN.md` § Settled decisions (D1–D9) is the record: pgx v5
native; PostgreSQL 15 floor; `replace => ../` module workflow; v1 includes the
EXPLAIN viewer, `pg_dump`/`pg_restore` backup, read-only replication and
pg_cron; command line after v1; names `pgms`/`pgMS`/`pgmo`/`pgsql`/
`pgmotest`; gotuipic and the Homebrew/APT channels reused; libpq
`.pgpass`/service files honoured beside pgMS's own encrypted store; docs
mirror goSSMS's; licences MIT (pgmo) and GPL-3.0-or-later (pgMS). D10–D16 (same day): lab clusters
reconfigured for `pg_stat_statements`, pg_cron and logical replication; a new
`gokit` module for the stdlib-only helpers; `pg_dump` in pgms; one server node
with lazy per-database pools; quote identifiers only when needed; goSSMS's
keybindings unchanged; placeholder logo until v0.1.0.

## Dropped goSSMS features

Not carried over because PostgreSQL has no counterpart. Do not re-raise
without a new PostgreSQL feature to point at (`PLAN.md` § Feature-parity
analysis has the full table):

- Windows/Kerberos auth in v1 (GSSAPI deferred to P16), named instances and
  SQL Browser.
- Trace flags, Database Mail, Resource Governor (replaced by per-role/per-
  database settings), endpoints, mirroring.
- Certificates, asymmetric/symmetric keys, master key, Always Encrypted, TDE.
- Audits in v1 (`pgaudit` not in the lab).
- Detach/attach, snapshots, change tracking, compatibility level, recovery
  model, files/filegroups (replaced by tablespaces).
- Synonyms, XML schema collections, CLR assemblies (replaced by languages and
  extensions), plan guides, Service Broker (v1).
- Extended Events and the XEvent viewer; deadlock graphs (v1); Live Query
  Statistics (replaced by `pg_stat_progress_*`).
- SQL Server Agent alerts, operators, categories.
- Azure SQL Managed Instance and Fabric DW layouts.
- The `GO` batch separator: PostgreSQL scripts are split on `;`.
