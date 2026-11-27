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

## Transactions do not nest (2026-11-21)

pgmo's `InTransaction` refuses a call whose context is already inside one —
on the same Server or another — with `ErrInvalidRequest`, where gosmo joins
the outer transaction. A joined inner call's "commit" commits nothing, which
hides where atomicity ends; a caller composes the steps in one `fn`, with a
savepoint (`Begin` on the `pgx.Tx`) for a step allowed to fail. PostgreSQL's
own nested `BEGIN` is only a warning, so the refusal is pgmo's, made before
anything is sent (P2.3.1).

## A scripted transaction is scripted as one (2026-11-21)

`InTransaction` under `WithScript` captures `BEGIN`, `fn`'s writes and
`COMMIT` (`ROLLBACK` when `fn` fails), where gosmo runs `fn` and scripts no
transaction. PostgreSQL's DDL is transactional, so the script keeps the
all-or-nothing the call promised. It refuses what a real transaction
refuses — nesting, another database, statements refused in a transaction
block — so a script never holds a statement the real call would not have
run (P2.3.2).

## Passwords: SCRAM verifiers, prepared as the server prepares them (2026-11-21)

pgmo never sends a password: a password write sends the SCRAM-SHA-256
verifier it computes (psql's `\password`), so the cleartext is in no server
log, `pg_stat_statements` entry or `pg_stat_activity` row. It is always SCRAM,
whatever `password_encryption` says — md5 is deprecated in PostgreSQL 18, and
a SCRAM verifier also serves an `md5` `pg_hba.conf` line. The password is
prepared with PostgreSQL's own SASLprep (NFKC), not pgx's login preparation
(NFC), so a password pgmo sets is exactly the one the server would have set
from the cleartext; where the two clients disagree, the server and psql win
(P2.3.3).

## The password placeholder is bare (2026-11-21)

A captured password write reads `ALTER ROLE app PASSWORD <insert password
here>`, unquoted, where gosmo writes `N'<insert password here>'`. SQL
Server's password policy rejects that literal; PostgreSQL would accept it
and set a password anyone can read in pgmo's source. Bare, the script fails
to parse until the placeholder is replaced (P2.3.3).

## Names match exactly; typed names are folded first (2026-11-21)

pgmo matches an object name exactly — SQL by `=`, Go by `matchName` — with no
case-insensitive fallback, where gosmo's `matchName` falls back to
`EqualFold`. SQL Server compares names under a usually case-insensitive
collation; PostgreSQL folds only unquoted *input* and stores the result, so
`orders`, `"Orders"` and `"ORDERS"` are three objects and a folded match
answers with the wrong one. A name a person types (a search box, "go to
object") is turned into the stored name first with `pgsql.FoldIdent`, the
server's own rule (`parse_ident`: quoted → unquoted, bare → ASCII lowered
only). A filter's text is folded the same way (below) (P3.5).

## Filters fold typed text, then match exactly (2026-11-21)

An Object Explorer filter (pgmo `ObjectFilter`) reads its text as PostgreSQL
reads an identifier — `pgsql.FoldIdent`, psql's `\d` pattern rule — and then
matches exactly: `cust` and `CUST` find `customers`; `"Cust"` finds
`Customers` alone. goSSMS's filter is case-insensitive (`LOWER()` on both
sides); here that would list objects the same text typed into a statement
does not name, need `lower()`/`ILIKE` that the catalog's `"C"` collation
folds for ASCII only, and break the exact-names rule above. Comparisons are
`strpos`/`=`, not `LIKE`, so `%`, `_` and `\` are literal. "System" is a
schema named `pg_*` (a reserved prefix) or `information_schema` (P3.6).

## Extension members are not system objects (2026-11-21)

pgmo flags an object two ways, independently (`Origin`): `IsSystem` — its
schema is `pg_*` or `information_schema`, the rule `ObjectFilter.System`
already applies (P3.6) — and `Extension` — the extension it is a member of,
`pg_depend` deptype `'e'` only (`'x'`, `DEPENDS ON EXTENSION`, is not
membership). A member is not counted as system: it lives where the user
installed the extension, usually a user schema (`pg_stat_statements` in
`public`, pg_cron's `cron`), and psql's `\d` lists it without `S`. What sets
it apart is that its DDL belongs to the extension — `pg_dump` writes `CREATE
EXTENSION`, and dropping a member alone is refused — so pgMS marks or hides
members through their own flag (`ObjectFilter.ExtensionMember`) rather than
folding them into "system". A member installed into `pg_catalog` (`plpgsql`)
has both flags set. The session's own `pg_temp_N` objects are system by the
schema rule (P3.7).

## Routines are three types; their bodies are read on demand (2026-11-25)

pgmo reads functions (plain and window), procedures and aggregates as three
types — `Function`, `Procedure`, `Aggregate` — as P4.5 split views from
materialized views: each is its own CREATE statement with its own clauses,
and pgMS shows them as three folders. Each by-name read takes the argument
type OIDs (`nil` → the name must be unique in that family, else
`ErrAmbiguous`); `Database.RoutineByName` finds any kind. A routine's body
(`prosrc`, `pg_get_functiondef`) is not a listing field but
`Function.Body`/`Procedure.Body`: one listing of pg_catalog's 3,100
functions would carry 577 KB of definitions, a PL/pgSQL-heavy database many
times that, and the Object Explorer needs none of it to draw the tree (P4.6).

## A sequence's last value is read on demand (2026-11-26)

`Database.Sequences` carries catalog state only; the last value is
`Sequence.LastValue(ctx)`, not a field. `pg_sequence_last_value` — what
`pg_sequences.last_value` calls — answers by role and version: without
SELECT or USAGE it raises 42501 on pg15 and returns NULL on pg18; for
another session's temporary sequence it returns NULL; and NULL is also
"never called". A listing carrying it would differ by role (where every
other listing is identical for every role) and could not say which NULL it
got. `LastValue` asks first and refuses the cases it cannot answer
(`ErrDefinitionHidden`, `ErrUnsupported`), returning `called = false` only
for a sequence that has given no value. It opens the sequence, so a tree
of thousands does not pay for it; a properties pane does (P4.7).

## A trigger is addressed by schema, relation and name (2026-11-26)

`Database.TriggerByName(ctx, schema, table, name)` and
`TriggerRef(schema, table, name)` take three names, where gosmo's take a
schema and a name. A PostgreSQL trigger has no schema of its own: its name
is unique on its relation only (two tables of one schema may each have a
`touch` trigger), and every statement names it `name ON schema.relation`.
Its `Origin` is its relation's — it is created, dumped and dropped with it,
and `ALTER EXTENSION … ADD` takes no trigger — so an ObjectFilter's Schema,
System and ExtensionMember apply to the relation, and Name to the trigger
(P4.9).

## An extension's members are named, not read (2026-11-26)

`Extension.Members` returns each member's catalog, OID, kind and
`pg_identify_object` identity — not a `Function`, `Type` or `Table`. An
extension can own any kind of object (casts, operator classes, languages,
schemas, foreign data wrappers), most with no pgmo family yet, and one
statement per kind would turn a properties pane into a dozen reads. The
identity is schema-qualified and quoted whatever the `search_path` and is
the text `ALTER EXTENSION … DROP` takes; the catalog and OID are what a
family's read is keyed by, and every family already flags its own members
(`Origin.Extension`, `ObjectFilter.ExtensionMember`), so a typed view of
one kind is that family's listing filtered. `pg_identify_object`'s `schema`
and `name` are not used: the server returns them quoted (P4.10).

## Casts and operators are read by type OIDs, handled by type names (2026-11-27)

`Database.CastByTypes(ctx, source, target OID)` and
`OperatorByName(ctx, schema, name, left, right OID)` take OIDs; their Refs,
`CastRef(source, target string)` and `OperatorRef(schema, name, left,
right string)`, take type names as DDL writes them. A cast has no name and
an operator is overloaded, so the operand types are the identity; the
catalog keys on their OIDs, which name a type exactly whatever the
`search_path`. A Ref exists to write through, and DDL names the types
(`DROP CAST (app.mood AS integer)`, `DROP OPERATOR app.!! (NONE,
integer)`), so it holds the text its `Signature` writes — as `FunctionRef`
holds argument type names while `FunctionByName` takes OIDs (P4.6). A
cast's listing ignores the filter's Name and Schema: it has neither, and
one column cannot hold both type names (P4.11).

## User mappings are read from `pg_user_mappings`, withheld options flagged (2026-11-27)

`Database.UserMappings` reads the `pg_user_mappings` view, not the
`pg_user_mapping` catalog: the catalog is readable by superusers alone
(its options hold passwords), and a read failing with 42501 for every
other role would leave pgMS's least-privileged user no mappings at all.
The view lists every mapping to every role and withholds the options as
the server decides; pgmo neither shows more nor redacts what the view
shows (a password the mapped role may read is its own). Because the view
returns the same NULL for "none" and "withheld", `UserMapping.OptionsHidden`
restates its condition over what any role can read, so pgMS can show
"hidden" rather than an empty list; the live test holds the restatement to
the view, role by role (P4.12). A mapping has no name: it is addressed by
server and role, `""` for PUBLIC (`UserMappingByName(ctx, server, user)`),
as `PrivilegeGrant.Grantee` names PUBLIC.

## Database writes refuse the Server's own database; FORCE is never a default (2026-11-27)

`Database.Drop` forces only when `DropDatabaseOptions.Force` says so —
`WITH (FORCE)` terminates other people's sessions, a choice the user makes
in the Delete dialog, not pgmo. `Drop`, `Rename` and `SetTablespace` of the
database the Server is connected to are refused with `ErrInvalidRequest`
before anything is sent, under `WithScript` too: the server would refuse
them from that session (55006/0A000), and a captured script recording that
database as where it runs could never run. Before those three, pgmo closes
its own idle pool on the target (`releaseDatabase`), since a read through
`DatabaseQuerier` is otherwise the session that blocks the statement; a pool
in use is left, as it is a session the caller holds. Parameter settings are
written as one literal per value and read back through
`ParameterSetting.Values()`, which splits list-quoted parameters as pg_dump
does, so a stored setting round-trips (P4.13.1).

## Role writes leave the server's refusals to it; release gaps are refused (2026-11-27)

pgmo refuses before sending only what no server takes (an empty name, a
connection limit below -1, an expiry outside years 1–9999) and what the
connected release cannot write: a membership's `INHERIT`/`SET` options and
`WITH ADMIN FALSE` are 16+, so on 15 they are `ErrUnsupportedVersion` —
emitting them would be a syntax error, and silently dropping them would
grant something other than what was asked (15's way to clear the admin
option is `RemoveMember` with `MembershipAdmin`). Everything the server
refuses with a clear SQLSTATE — predefined roles, `pg_` names, the session
user, a role still holding privileges — is left to the server, as pgMS
maps SQLSTATEs anyway and pgmo would only restate the server's rules
(and get 15's leniency on the bootstrap superuser wrong). Attributes share
one `RoleAttributes` between `CreateRole` and `Role.Alter`, a `*bool` per
attribute, so a create writes only what was chosen; `ValidUntil`'s zero
`Time` writes `'infinity'` and `ValidUntilNegativeInfinity` `'-infinity'`,
the values the read maps them from. Memberships are not mirrored onto the
handle: the server picks the grantor (P4.13.2).
