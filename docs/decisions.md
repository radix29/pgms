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

## Object writes: CASCADE opt-in, caller SQL as given, silent server leniency refused (2026-11-28)

Every database-scoped drop takes `DropOptions{Cascade}` and writes CASCADE
only when it is set, so P8.7's Delete dialog offers it explicitly. A
request's names are quoted by pgmo; the fields that are SQL by nature — a
type, a default, a check, a generation or partition clause, a view's query,
a WHEN, an index expression — are written as given and documented as SQL,
since no quoting could make them anything else, and a routine body is
dollar-quoted (`pgsql.QuoteDollar`) so it reads exactly as typed. pgmo
refuses before sending what no server takes, what this release cannot
write (`ErrUnsupportedVersion`), and what a server would accept but not do:
a table-level `NOT VALID` in CREATE TABLE is taken and the constraint
stored validated, so `CreateTable` refuses it rather than return success
for something it did not do. The rest is left to the server's SQLSTATEs,
as for roles. `CreateFunction`/`CreateProcedure` return the handle when
overloads share the name: the request's type text cannot be matched to the
catalog's names without asking the server, and the handle's `Signature()`
addresses the right overload (P4.13.3).


## Privilege writes: one statement per call, an allowlist for privileges, no GRANTED BY (2026-11-28)

pgmo's `ApplyPermission` equivalent is `ApplyPrivileges(ctx, Securable,
PrivilegeChange)`, on `Database` for everything inside a database and on
`Server` for the shared objects (database, tablespace, parameter), as
gosmo splits server-scoped from database-scoped. One call is one GRANT or
REVOKE of a set of privileges to a set of grantees on one securable (or
ALL … IN SCHEMA); PostgreSQL has no DENY. A privilege is a keyword that
cannot be quoted, so each securable kind accepts only its own privileges
from an allowlist — the one thing pgmo must check, since it keeps a
caller's text out of the SQL. A routine is always named by its argument
types (never by bare name, which resolves only while unoverloaded), and
every family handle gives its own `Securable()`, so pgMS never builds one by
hand. `GRANTED BY` is not offered: PostgreSQL 15–18 accept only the current
user there (0A000). Everything else the server refuses — an unknown role,
a grant option to PUBLIC, a used grant option revoked without CASCADE, a
policy on a view — is left to its SQLSTATE, as for roles and objects.
Grants are not mirrored onto the handle: the server merges them into its
ACL, and a revoke back to the default leaves an explicit ACL where there
was NULL — so "changed from default" compares privileges, not
`PrivilegesDefault` (P4.13.4).


## Dependencies: folded to the objects a person names, parts kept; definition search as written (2026-11-28)

`Dependencies`/`Dependents` answer SSMS's Object Dependencies about the
objects pgMS shows, not about `pg_depend`'s rows: a view's edges are its
`_RETURN` rule's, a foreign key its constraint's, so read raw a view would
depend on nothing and a table's dependents would be its own constraints.
Both ends are folded into their object along internal edges (but from a
sequence) and automatic edges from a default, constraint, rule, trigger,
policy or index, and each `Dependency` keeps the piece the edge is recorded
on (`Part`, `OwnPart`), so nothing is lost. A sequence — identity or OWNED
BY — is never folded: it has its own folder and can be named by a function.
An object is addressed as `pg_depend` addresses it (`ObjectAddress`, every
handle's `Address()`), and the reads split as the catalogs do: a database's
own edges and its edges to roles and tablespaces on `Database`, the shared
objects' edges among themselves on `Server`, which also names the databases
holding a role's dependents — no read can resolve another database's
objects. `SearchDefinitions` matches text as written, case and all: SQL
case folding is refused by pgmo's guard and would fold ASCII alone in the
catalog's collation; a case-insensitive option is an open thread (P4.14).



## Scripter: fixed rendering, OR REPLACE as ALTER, no guard blocks, secrets never scripted (2026-11-28)

Every `Script…` reads its object in a rolled-back transaction of its own that
pins `search_path` (`pg_catalog, pg_temp`), `standard_conforming_strings`,
`DateStyle`, `IntervalStyle` and `extra_float_digits`, as `pg_dump` sets them,
so the server's `pg_get_*` text — taken wherever PostgreSQL renders a part
(P5.2) — means the same in any session; with `SchemaQualify` off the object's
schema goes first on that path. `ScriptAlter` is `CREATE OR REPLACE` for the
kinds PostgreSQL restates whole that way (views, functions, procedures,
aggregates, triggers, languages) and CREATE for the rest, as gosmo falls back
for non-module objects. `IfNotExists` uses PostgreSQL's own `IF NOT EXISTS`
only: a `DO` block guard would hide what the script does and is not what
`pg_dump` writes. A role's password cannot be read and a user mapping's is a
secret: the first is a note, the second `PasswordPlaceholder`, unquoted, so the
script fails to parse until it is replaced. An extension's member is never
scripted on its own — a note names its extension — as `pg_dump` leaves it to
`CREATE EXTENSION` (P5.1).

## Fidelity oracle: pg_dump of both restores, gaps enumerated; materialized views stay WITH DATA (2026-11-29)

pgmo's whole-database script is held against `pg_dump --schema-only` by
restoring each into a database of its own and diffing `pg_dump` of the two
restores: `pg_dump` then normalises both texts, and only real catalog
differences remain. Every known difference is an entry in the test
(`fidelityGaps`), version-gated, so a new difference and a closed gap both
fail it. The test shells out to `pg_dump`; pgmo's code never does (D12). A
populated materialized view is scripted `WITH DATA`: in the whole-database
script its tables are still empty, so the query is cheap and the view is
left scannable as in the source — `pg_dump --schema-only` writes `WITH NO
DATA` because its data section's `REFRESH` populates it later (P5.4).

## EXPLAIN: always rolled back, unbound, one statement (2026-12-02)

pgmo's `Database.Explain` runs every EXPLAIN in a transaction of its own (a
savepoint inside `InTransaction`) and rolls it back unless the caller sets
`KeepEffects` with `Analyze` — not only for a "writing" statement, because a
SELECT may call a function that writes and pgmo cannot tell. The text is
sent as written over the simple protocol, never bound: a generic plan
(`GENERIC_PLAN`) of `oid = $1` with `$1` bound to NULL is planned as a
constant-false `Result`, so a bound parameter falsifies the plan. Since the
simple protocol runs every statement in the text, a second statement is
refused before anything is sent. Every ungated option is sent explicitly
true or false, so release defaults (18's `BUFFERS` under `ANALYZE`) never
change a plan's shape (P6.5).

## gokit: pgms only for now, app-neutral (2026-12-02)

pgms uses gokit (D11); gossms keeps its own `fileutil`, `textenc`, `textutil`,
`export` and JSON/XML `format` and switches later, in its own change (the
P7.2.3 proposal, `PLAN.md` § gossms switch to gokit, is deferred). gokit
refers to neither pgms nor pgmo: it is a generic stdlib library, its README
names no consuming app, and pgms-specific mapping (PostgreSQL types to
`export.Kind`, the SQL formatter) stays in pgms.

## Saved connections: libpq fields, a fresh password binding (2026-12-02)

`config.Connection` is libpq's target, not gossms's: `Host` (name, address,
socket directory or comma list), `Port` (0 defers to the service/`PGPORT`/
5432 chain and is spelled 5432 in names and keys), `Database`, `User`,
`Password`, `Service`, `SSLMode` (`pgmo.SSLMode`, "" defers), `SSLRootCert`
and `ExtraProperties` (runtime parameters). No auth-method table: the server
picks the method, and a password is never "required" (peer, trust, `.pgpass`
all sign in without one), so gossms's `AuthMethod`, `NeedsPassword` and the
Entra fields have no counterpart. A connection string typed in the Connect
dialog is parsed into these fields, never stored whole, so a password in it
is sealed like any other (P7.5).

The generated name (dedup key) is `host,port,database,user`, plus
` (service NAME)` when a service is set — the service can supply every
field left empty. `InstanceKey` lowercases host names but not socket
directories; `IdentityKey` adds the user and the service.

Passwords are AES-256-GCM under `pgms.key` with the AAD
`pgms-connection-v1` binding host, port, user, service, sslmode, sslrootcert
and the extra properties (not the name, the database, Remember Password or
the profile), behind the prefix `v1:`. pgms has no earlier format, so
gossms's v2/v3/unprefixed fallbacks and `NeedsReseal` are not ported: an
unprefixed value never opens. A later binding takes `v2:` and keeps opening
`v1:` (P7.2.4).

## The Connection String tab is editable (2026-12-02)

goSSMS's Connection String tab is a read-only preview; pgMS's takes a libpq
string, keyword/value or URI, and parses it into the fields when it is left
(pgmo `ParseConnectionString`). PostgreSQL users carry connection strings
around (`psql "postgres://…"`), and the fields stay the one stored form
(`config.Connection`), so a password in a pasted string is sealed like a typed
one. A parameter no field holds is refused, never dropped, and the masked
password (`pgmo.MaskedPassword`) reads as "the password typed" (P7.5).

## Connect is not gated on empty fields (2026-12-02)

goSSMS greys Connect until a server is named. libpq needs nothing: an empty
host is the local socket, an empty user the operating-system user, and a
Service supplies the rest — a bare `psql` connects. pgMS's Connect is live
with every field empty, and the dial's error says what is missing (P7.5).

## Object Explorer layout: goSSMS's families, system objects in a folder (2026-12-02)

P8.1's text read pgAdmin's shape (*db* → Schemas → *schema* → Tables …), but
P8.3 keeps goSSMS's Group by Schema, whose "off" is flat `schema.name` lists.
The author chose goSSMS's shape: a database's folders are the object
families, each listing `schema.name`; Schemas lists the schemas themselves;
Alt+G (P8.3) regroups a family by schema as in goSSMS. A family's system
objects (pg_catalog, information_schema, pg_toast, every session's
pg_temp_N) are in a "System …" folder first, as SSMS's System Tables — the
split is pgmo's `ObjectFilter.System`, not a pgMS test (`db-rules.md`);
families with no system objects (Materialized Views, Foreign Tables,
Procedures, Sequences) list everything, temporary objects included. The
`datistemplate` databases go in Template Databases, SSMS's System Databases.
An extension's members stay in the user folders, marked `[extension]`.
Publications, Subscriptions, Replication and pg_cron wait for P14 (pgmo has
no listing for them yet).


## Object Explorer Details re-runs the tree's loaders (2026-12-03)

goSSMS's Details runs its own query per family. pgMS has none: pgmo's
listings already return every catalog field a Details row or record shows,
so each tree loader attaches the row it builds (`nodeDetail`) and the pane
re-runs that loader — a folder's own, an object's listing parent's narrowed
by Name and Schema to that object (P8.4c1). One read path per family keeps
the tree and the pane from disagreeing, and a record is as fresh as its
fetch rather than the tree's last expand. What a listing does not read
(sizes, tuple counts) comes from dedicated pgmo reads added with the columns
that show it (P8.4c2), not by widening the listings.


## Properties: privileges as grantee × privilege, Script Changes to the clipboard (2026-12-04)

gossms's Permissions page cycles Grant / Grant With Grant / Deny per
principal and permission. PostgreSQL has no DENY, and its ACL holds one item
per grantee *and grantor*: pgMS's Privileges page (P8.5a) shows one cell per
grantee and privilege — held if any grantor gave it, with the grant option if
any gave that — and its Grantor column names them. Each grantee's changes
become at most four statements (GRANT, GRANT … WITH GRANT OPTION, REVOKE
GRANT OPTION FOR, REVOKE), never CASCADE: a revoke the server refuses
(2BP01) says so rather than cascading by default (`db-rules.md`). The
privileges a kind offers are pgmo's (`SecurableKind.Privileges`), so the
page and the GRANT it sends cannot disagree.

Script Changes runs the apply closures under `pgmo.WithScript`, as gossms.
Until P9 brings a query window, the script goes to the clipboard and a
read-only dialog titled with the database it runs in (PostgreSQL has no USE).
Which pages reached the server before a failure comes from pgmo's
`WithStatementObserver`, added for this (after gosmo's; inside
`InTransaction` it reports only after COMMIT).

## Properties: one Role sheet, no renaming page, folders reload after a write (2026-12-04)

gossms has Login, Server Role, User and Database Role Properties. PostgreSQL
has one kind of principal, so pgMS has one Role Properties for Login Roles
and Group Roles alike (P8.5b), its memberships on two toggle-grid pages
(Member Of, Members) rather than gossms's per-kind pages. No sheet edits the
object's name: Rename stays the tree's (P8.7) for every family, so gossms's
renaming General page (`propPage.renames`) is not ported. A write that moves
or restyles the object in the tree — LOGIN, IS_TEMPLATE, ALLOW_CONNECTIONS —
reloads its folders after Apply (`showReloading`, gossms's), never after
Script Changes.

## Permission gate: PostgreSQL's rules, gated inside the load, no DENY (2026-12-05)

The gate (P8.6, `internal/tui/gate`) keeps goSSMS's shape — `Right`, one
`RightsAllow`, fail open, `Item` for menus, `RequiresText` for the banner —
but its rights are PostgreSQL's: ownership (the owner's privileges,
inherited), a grant option, CREATEROLE/ADMIN OPTION on a role (moved at 16),
the role's own attributes, SUPERUSER. Ownership needs to know which roles'
privileges the connected role holds, so pgmo's `Capabilities` gained
`Roles` (every role's `pg_has_role` USAGE and ADMIN answers, one read with
the existing probe) rather than a per-object probe. A page is gated inside its
load, where the owner is known, not before it as goSSMS's `requires`; the
gated page keeps its rows, read-only, under the banner. PostgreSQL has no
DENY, so goSSMS's `ObjectDenial`, `Site` and the per-scope DENY arms have no
counterpart. Every rule was checked live on pg15 and pg18
(`docs/db-rules.md` § Permission gating).

## Delete, Rename, Move to Schema: CASCADE asked each time, typed names folded, state withholds before rights (2026-12-05)

P8.7a ports goSSMS's `objectOp` table, flows and Details-pane batch Delete.
The CASCADE checkbox is offered only where the DROP takes one and is
unticked on every showing (pgmo's `DropOptions.Cascade` is never a
default); a database's Delete is the typed confirmation, a role and a
database are deleted one at a time. Rename's prompt takes a name as SQL
writes one — folded by `pgsql.FoldIdent`, starting at the old name quoted —
so accepting it unchanged is no change and `"Sales"` keeps its case.
Object state withholds before the gate (`objectWithheld`: system, extension
member, template, connected database or role), so a greyed item never sends
the user after a privilege that cannot help. The rights are PostgreSQL's
(`docs/db-rules.md` § Permission gating); two joined the gate for it:
`RelationOwnership` (DROP STATISTICS by the table's owner) and
`DatabaseCreate` (ALTER SCHEMA … RENAME TO). pgmo gained the drops, renames
and moves it lacked (aggregates, statistics objects, rules, foreign data
wrappers, foreign tables) and a partition's owner.

## New dialogs: one shell, typed names folded, PUBLIC's defaults shown, the CREATE first (2026-12-05)

P8.7b ports goSSMS's `newObjectDialog`: one prefetch builds every page, and
OK/Apply/Script Changes run each page's apply in order — the CREATE (with
every option it takes, so one statement where PostgreSQL allows: CREATE ROLE
… IN ROLE/ROLE/ADMIN, CREATE DATABASE … WITH, CREATE TABLESPACE … WITH),
then the grants and the comment on the created object. A failure after the
CREATE counts the object as created and names the page that did not land.
The name is typed as SQL writes one, folded by `pgsql.FoldIdent` as Rename's
is, and refused over 63 bytes rather than truncated by the server. A field
left at the server's or the template's default is left out of the statement,
so Script Changes shows what was chosen. The Privileges page starts PUBLIC
at its kind's defaults (pgmo's `SecurableKind.PublicDefaults`: CONNECT and
TEMPORARY on a database, EXECUTE on a routine, USAGE on a type), so
revoking PUBLIC's CONNECT is unticking it. The menus gate on the CREATE's
rights (`docs/db-rules.md` § Permission gating); what only the dialog can
know (a schema's ACL, an extension's trust, joining a role) it refuses at
OK. New Database is also on the server node, as goSSMS has it.

## PostgreSQL lexing: one lexer, psql's `;` rule, the server's token edges (2026-12-08)

P9.1's `internal/sqltext` keeps goSSMS's shape — `Next` is the one lexer, line
resumable through `State` (which here also carries a dollar quote's tag) — and
the executor's `SplitStatements`, Ctrl+Enter's `StatementAt`, the highlighter
and IntelliSense all walk text with it.

- **Statements end where psql ends them**: a `;` outside parentheses and
  outside a `CREATE [OR REPLACE] FUNCTION|PROCEDURE … BEGIN ATOMIC` body
  (psqlscan.l's heuristic: BEGIN, CASE inside one, END). No verb-based cut as
  goSSMS's: PostgreSQL needs the `;`. Checked on pg15 and pg18 by diffing
  `psql -e`'s echo against `SplitStatements` over a script with rules, atomic
  bodies, dollar quotes, nested comments and E/U& literals: identical, except
  that empty statements (`;;`) and comment-only ones are dropped rather than
  sent. A leading `--` comment is dropped and a leading block comment kept,
  as psql does (a `pg_hint_plan` hint lives there).
- **Ctrl+Enter right after a `;` picks the statement it ends** (`SELECT 1;|`),
  where goSSMS picks the next one; every PostgreSQL statement ends in `;`, so
  the goSSMS rule would select the wrong one after typing a statement. A
  cursor in white space between statements still picks the next.
- **Token edges are the server's, not the previous byte's.** A prefix (`E'`,
  `N'`, `B'`, `X'`, `U&'`, `U&"`), `$n` or dollar quote starts only where
  scan.l starts a token. Since PostgreSQL 15 a word glued to a number or `$n`
  is the "trailing junk" error token, so `1.E'x'` is junk then a plain
  literal, `1e--x` is the junk `1e-` and no comment, and `1$$x$$` is a number
  then a dollar quote (all checked live on 15 and 18). pgmo's `pgsql.Spans`
  read these by "is the previous byte an identifier byte" and was fixed to
  skip whole words and numbers by the same rule; `FuzzLexersAgree` pins the
  two. Where 15 and 16 differ (`1_000.5`), the newer reading wins.
- **Any non-ASCII rune is a word rune**, as any byte ≥ 0x80 is to the
  server: `a<NBSP>b` is one name (live), and only `' ' \t \r \n \f \v` are
  white space.

## Highlighting: the server's words, dollar quotes as strings (2026-12-08)

P9.2's `internal/tui/sqledit` is goSSMS's, colouring what `sqltext.Next`
lexes.

- **The keyword set is what the server reports**, not a list from memory
  (`keywords.go` holds the queries): every `pg_get_keywords()` category,
  unreserved included, since INSERT, UPDATE, BEGIN and most verbs are
  unreserved; built-in type names from `pg_type` (pseudo types such as
  `void`, `record`, `trigger` too, and the `serial` shorthands); aggregate
  and window functions from `pg_proc`. pg15's and pg18's lists are merged,
  so a word either knows is coloured. Common column names (`name`, `type`,
  `value`) are coloured with them, as goSSMS colours `PATH` or `KEY`.
- **A dollar-quoted body is one string run** (`docs/ui-rules.md` §
  pgMS-specific): the highlighter agrees with what the executor and
  Ctrl+Enter treat as code. A `plpgsql` body therefore reads in the
  string colour (`docs/open-threads.md`).
- **`"` is the only sigil that opens completion**: `#` and `@` are
  operators in PostgreSQL, and `$` starts a parameter, not a name.

## Completion: one catalog snapshot, the server's search_path, names exact (2026-12-10)

P9.3's IntelliSense is goSSMS's shape (`sqlparse` → provider → per-database
inventory) over one pgmo read, `Database.Catalog`.

- **One snapshot per identity and database**, system schemas included:
  `pg_catalog` is on every path, so `pg_class` and `now()` are the
  editor's names as much as the user's tables. Only the TOAST and other
  sessions' temporary schemas are left out. An editor opened after the
  snapshot was read reloads it once, so a just-created object is offered;
  the old snapshot answers meanwhile.
- **The search_path is the server's**: `current_schemas(true)` on the
  database's pool, `$user` expanded and the implicit `pg_catalog` placed
  where the server places it. A bare name offers what it resolves to
  (the first schema holding it); a shadowed or off-path user relation is
  offered schema-qualified; `information_schema` and other system schemas
  off the path only after their name. A query tab's own session path
  replaces the pool's (P9.8, § Session settings).
- **Names are exact** (`docs/db-rules.md`): a bare word is folded before it
  is looked up, a quoted one kept; matching the *typed prefix* is
  case-insensitive, as a convenience. Every insert goes through
  `pgsql.QuoteIdent`; keyword-named built-ins (`left`, `substring`,
  `current_user`) are written bare, and the SQL value functions without
  parentheses (`current_user()` is a syntax error on pg15 and pg18).
- **A CTE hides a relation of the same name**, as the server resolves it;
  a CTE body resolves against every visible CTE, itself included (WITH
  RECURSIVE), with a depth cap ending a self-reference.
- **Statements end at `;` only** (`sqltext.StatementSpan`, psql's rule):
  goSSMS's verb-based narrowing for statements stacked without one is not
  ported — PostgreSQL reads them as one statement too.
- **Keywords are positional and short**: a statement's first word, what
  follows a FROM item, an expression's operators (only once a prefix is
  typed); not the server's whole list. Functions in FROM are the
  set- or row-returning ones; routines returning `internal`, `trigger` and
  the other handler pseudo-types are never offered.

## Query execution: a session per tab, one statement at a time, stop at the first error (2026-12-10)

P9.4's executor is goSSMS's `query.Session` shape over PostgreSQL's
protocol.

- **A tab owns a connection and a session.** The connection
  (`db.RoleQuery`, `application_name` `pgMS - Query`) is a pgmo `Server`
  whose pool serves the tab's IntelliSense; the session is a connection of
  its own from `Server.OpenSession`, which routes notices to that tab only
  (`docs/db-rules.md` § Query execution). Two backends per tab, as
  goSSMS's tab holds a pool and a session; catalog reads never queue
  behind a running query.
- **Each statement is sent on its own** through the extended protocol
  (`ExecParams`, results in text format), as `sqltext.SplitStatements`
  cuts them by psql's `;` rule. The simple protocol would run
  `SELECT 1; SELECT 2` as one message, merging what pgx reports.
- **The first error stops the script.** Inside a transaction block
  PostgreSQL refuses every later statement (25P02) anyway; outside one,
  going on is how a half-applied script happens. psql's
  `ON_ERROR_STOP` habit; goSSMS ran every GO batch, but PostgreSQL has
  no batches.
- **Messages are psql's words**: `ERROR:  42P01: …` (VERBOSITY verbose's
  SQLSTATE), `LINE n:` with a caret under the position, `QUERY`,
  `DETAIL`, `HINT`, `CONTEXT`; command tags verbatim (`INSERT 0 5`,
  `SELECT 3`). A notice leaves out CONTEXT, as psql's default
  `SHOW_CONTEXT errors` does. Fields in libpq's order (LINE/caret,
  DETAIL, HINT, QUERY, CONTEXT); an error in a function's query gets its
  LINE/caret in the QUERY text from the internal position, and no editor
  line. LOCATION and the SCHEMA/TABLE/… NAME fields are left out.
- **A notice's SQLSTATE is shown unless it is 00000** (P9.6): psql's
  verbose `NOTICE:  00000: n1` on every plain `RAISE NOTICE` says
  nothing, a WARNING's `25P01` or a NOTICE's `42P07` does.
- **Messages colours extend gossms's, never replace them** (P9.6): error
  lines red as in gossms; a WARNING's lines in the theme's warning colour;
  NOTICE/INFO/LOG/DEBUG are the script's own output (SSMS's PRINT), kept
  plain but for the severity label in the info colour. Severity is matched
  untranslated (`SeverityUnlocalized`), so a localized server colours alike.
- **An error goes to its column, not only its line** (P9.6): gossms's
  Enter/double-click on an error line, plus the position's column. An
  executed selection is mapped back through `query.Origin` (its top row
  and each line's start column), so Ctrl+Enter on a line's second
  statement or a block selection lands on the offending character.
- **Transaction state is the server's**: pgconn's `TxStatus` after each
  statement, never inferred from the SQL. A failed block is shown as such
  and left to the user's `ROLLBACK`; closing, reconnecting or quitting
  offers commit or rollback (only rollback for a failed block, and a
  COMMIT the server answers with `ROLLBACK` is reported as the failure it
  is).
- **Cancel is a cancel request**, never closing the session: the
  statement fails with 57014, the session keeps its state.
- **Refused before sending**: `COPY … FROM STDIN`/`TO STDOUT` (the copy
  sub-protocol needs a file the editor does not have; psql's `\copy` or
  a server-side file instead) and psql meta-commands (`\d`, `\i`), which
  are not SQL.

## Results: the server's text, kinds by OID, psql's text layout (2026-12-10)

P9.5's result rendering.

- **Cells are the server's text output**, never re-formatted. Swept on
  pg15 and pg18, it already is psql's rendering of every type: `numeric`
  to its last digit (`NaN`, `1e30` in full), `timestamptz` in the
  session's `TimeZone`, `interval` per `IntervalStyle`, arrays, ranges,
  `json` as stored and `jsonb` normalised, `bytea` per `bytea_output`
  (`\x…` by default), `uuid`, `inet`/`cidr`, geometric types, `money` in
  the session's `lc_monetary`. Formatting a second time could only
  disagree with psql and the session's settings.
- **The type OID decides the rest** (`query.ColumnKind`): numbers
  (int2/4/8, float4/8, oid, xid, xid8, cid) and decimals (numeric, money)
  right-align, as psql's `column_type_alignment`; json/jsonb, xml and
  bytea pick Show Value's panel; the kind types an export (gokit
  `export.Kind`: decimals as JSON strings, bool `t`/`f` as true/false).
  RowDescription reports a domain's base type, so a domain over int4
  aligns as int4; an enum or other user type is text.
- **Max fetch rows stops reading and cancels the statement**, on a
  context of its own so the cancel is pgmo's cancel request (the session
  survives, 57014 swallowed as asked-for). No cursor and no row-limited
  portal: the statement runs as typed. The script stops there, as
  goSSMS's does (a cut set means the run was not seen whole); inside a
  transaction block the cancel fails it, and Messages says so.
- **Results To Text is psql's aligned format** (border 1): centred
  headers, numbers right, the last column unpadded, `+` where a cell's
  line break goes on, `(n rows)` — a golden test holds it to psql -X's
  bytes. goSSMS's SSMS look would be foreign to a PostgreSQL user, as
  Messages are psql's words for the same reason. Columns are cut at
  Options' max text column length, with no ellipsis, as goSSMS does.
- **NULL is goSSMS's convention**: the grid and text show `NULL` (psql's
  default shows nothing), a NULL is told from the string `'NULL'` by the
  set's null bitmap; in a CSV file a NULL is an empty field, an empty
  string `""` (gokit `export.RecordWriter`, PostgreSQL COPY CSV's rule).
- **Show Value by type, then by shape**: json/jsonb open pretty-printed
  (gokit `format.JSON`, half a second at most on the UI goroutine), xml
  highlighted, a bytea whose first bytes are a picture in gossms's
  picture viewer. A text column is sniffed only for shapes PostgreSQL's
  own output cannot take: `{"key":` (an array is `{a,b}`), `[` … `]`
  starting like a JSON element, `<` opening a tag (a circle is
  `<(0,0),2>`).

## Format Document, files, export: goSSMS's, PostgreSQL's words (2026-12-10)

P9.7.

- **One SQL style, goSSMS's Standard layout** (`internal/format`): clause
  per line, leading commas, a subquery indented as a statement of its own,
  a CREATE TABLE column per line; statements without rules (CREATE
  FUNCTION, ALTER, GRANT, COPY, …) keep their own line breaks and only get
  their indent and spacing fixed. No Lowercase style and no
  `SQLFormatStyle` setting (§ P7.2.4 leftovers). T-SQL's control flow and
  GO are gone: PL/pgSQL lives in dollar quotes, one token, never touched.
  Statement starts are psql's `;` rule (`sqltext.Splitter`), so a BEGIN
  ATOMIC body stays one statement; the query of CREATE VIEW / MATERIALIZED
  VIEW / TABLE … AS starts its own line, EXPLAIN's, PREPARE … AS's and
  DECLARE … FOR's stays on theirs.
- **Keyword case is style, not safety, and follows pg_get_viewdef**:
  PostgreSQL folds an unquoted name and keywords are case-blind, so
  re-casing an ASCII word never changes meaning. Reserved (R) and
  type/function-name (T) keywords are upper-cased wherever unqualified;
  column-name (C) ones when called (`COALESCE(`) or BETWEEN/EXISTS/SETOF/
  VALUES; unreserved (U) ones only where the layout knows them as keywords
  (a statement's first word, a clause, a window frame, a column
  constraint, a DDL statement outside parentheses and its name positions).
  Type names, interval fields and called functions keep the case written
  (`int`, `text`, `count(*)`). The word lists are `pg_get_keywords()` on
  pg15 and pg18 merged.
- **The guard compares layout tokens**: an operator's runes written
  together are one token (`<>`, `->>`, `::`), so a split or merge is
  refused as well as any change but whitespace and a keyword's ASCII case.
- **Files are goSSMS's**: File > Open decodes by the BOM only (gokit
  `textenc`) and Save writes the same encoding and majority line ending
  back, through `fileutil.WriteAtomic`; a picture is opened by its bytes;
  `pgms file.sql` opens it in the TUI (gossms's `modeOpenFile`), connected
  by the first connect. Close and quit ask to save unsaved text after the
  transaction question, as SSMS orders them.
- **The grid sort compares by type OID**: integers and floats by value
  (NaN last, as PostgreSQL), numeric exactly by its digits with ±Infinity
  and NaN at the ends, timestamptz by instant across offsets, everything
  else case-insensitively by code point; NULL last both ways. money is
  text (`lc_monetary`'s form). Display only: Results To Text and a re-run
  show the server's order.
- **Export Results writes the set on screen in the order shown**, kinds by
  OID (numbers bare in JSON, numeric as a string, json as a value).
- **Recovered tabs are goSSMS's**: EmergencySave writes every unsaved
  query panel to `config.RecoveredDir` under its title (a file's name once
  it has one); reopening one is File > Open, as in goSSMS. No automatic
  restore at the next start.

## Session settings: a toolbar row, set_config, psql's AUTOCOMMIT off (2026-12-10)

P9.8.

- **A toolbar row of its own** under the connection bar, a `ToolRow` as
  gossms's Plan Compare pickers are: Database ▾, search_path, Timeout,
  Autocommit, each a value on its cell; the Query menu reaches each cell
  through the same gate, for the keyboard. The app's icon Toolbar holds no
  values.
- **The database picker is a new connection**: PostgreSQL has no USE.
  Choosing a database (the picker, or Object Explorer's Use Database —
  gossms's item, above New Query, with the active window's database
  emphasised) asks about an open transaction as Reconnect does, then dials
  `RoleQuery` again with the database replaced; a failed dial leaves the
  tab where it was. Every database is listed, one nobody may connect to
  withheld with the reason.
- **search_path and statement_timeout go through
  `set_config($1, $2, false)`**: bound values, no quoting, and the server
  validates them (its message, DETAIL and HINT in an alert). Refused inside
  a transaction block: a bad value would fail the user's transaction, and a
  ROLLBACK would undo the shown setting. A value set there is pinned and set
  again on the tab's next session (Reconnect, a database change), as SSMS
  re-issues a window's query options.
- **What the toolbar shows is read, not remembered**: `current_setting`
  for both and `current_schemas(true)` after every run (a script's own SET
  shows) and after a close/reconnect prompt's COMMIT or ROLLBACK — except
  in a failed transaction, which answers only ROLLBACK; the last reading
  stands there. IntelliSense resolves the tab's bare names through that
  `current_schemas`, not the pool's.
- **Autocommit off is psql's AUTOCOMMIT off**: a BEGIN, unannounced,
  before a statement run while the session is idle, except those psql's
  `command_no_begin` exempts (transaction control, and what calls
  PreventInTransactionBlock: VACUUM, CLUSTER without arguments, CREATE/DROP
  DATABASE and TABLESPACE, `… INDEX CONCURRENTLY`, REINDEX DATABASE/SYSTEM
  and `… CONCURRENTLY`, ALTER SYSTEM, DISCARD ALL); SAVEPOINT gets one, as
  in psql. The block stays open for the user's COMMIT or ROLLBACK; the
  close, reconnect and quit prompts guard it as any other. It is the
  window's choice, read at each run, and turning it back on leaves an open
  block open.

## Script As: gossms's table, PostgreSQL's verbs, no USE (2026-12-10)

P10.1.

- **gossms's `internal/scripting`, ported**: one family → verbs →
  generator table over pgmo's `Scripter`/`ServerScripter`, read by Object
  Explorer (P10.2) and later the command line (P16). Families are Object
  Explorer's (database, schema, the database folders, role, tablespace,
  and a relation's constraint, index, trigger, policy, rule and statistics
  object); a cast, operator, collation, text search object, language,
  foreign server or user mapping has a pgmo script but no tree node yet.
- **ALTER is CREATE OR REPLACE**, offered only where PostgreSQL has it
  (view, function, procedure, aggregate, trigger, rule); for any other
  family pgmo's ALTER would write the CREATE again.
- **The templates are gosmo's, added to pgmo** (`scripter_dml.go`):
  SELECT/INSERT/UPDATE/DELETE with `<name, type,>` placeholders that do not
  parse (42601), so an unfilled template fails rather than writes a guess.
  INSERT and UPDATE leave out generated columns and `GENERATED ALWAYS`
  identities, which refuse a value; a `BY DEFAULT` identity stays, as a
  serial column does. A materialized view offers SELECT alone. A
  function's SELECT is `SELECT f(…)` or, for rows or OUT arguments,
  `SELECT * FROM f(…)`; SSMS's EXECUTE To is a procedure's `CALL`, `NULL`
  for each OUT argument.
- **Maintenance replaces Rebuild/Reorganize/Update Statistics**: a table
  offers VACUUM, ANALYZE, REINDEX TABLE; a materialized view REFRESH,
  VACUUM, ANALYZE, REINDEX; an index REINDEX INDEX and CLUSTER … USING.
  Plain forms, collected from pgmo's own write methods under
  `WithScript`, so the script is what P10.4's menu would run.
- **A system object is offered its SELECT or CALL template alone**: pgmo
  can read a system view's definition (gosmo could not read a system
  module's), but a CREATE or DROP of what initdb made is a script no one
  runs, while SELECT To `pg_stat_activity` is everyday. A system database
  is offered whole, as gossms's.
- **No database context in the text**: PostgreSQL has no USE, so the
  script is bare and the destination supplies the database (New Query
  Window opens on the object's database, P10.2). A routine is named by its
  argument type OIDs (`Target.Args`, pgmo's identity), not the tree's
  type-name text.

## Script As in Object Explorer: gossms's cascade, the window on the object's database (2026-12-10)

P10.2.

- **gossms's `scripting.go`, ported**: Script <Noun> as ▸ verb ▸ New Query
  Editor Window / File... / Clipboard, spliced above Rename/Delete. Login
  and group roles are both "Script Role as". Not gated: every role reads
  the catalogs pgmo scripts from.
- **The destination supplies the database** (no USE): the query window
  opens on the object's database; a database's own script opens on the
  connection's database, since CREATE and DROP DATABASE run from another.
  File and Clipboard carry the bare text.
- **A routine node carries its argument type OIDs** (`nodeData.ArgTypes`,
  never nil), not resolved again from the type names, so the script names
  the overload the row shows, a zero-argument one included.

## Generate Scripts: gossms's sheet, an Objects page of kinds, pg_dump as a second engine (2026-12-10)

P10.3.

- **gossms's script-only sheet, ported**: Generate Scripts... under Script
  Database as, not gated (it reads the catalog); Script closes the sheet
  and the run is a Background Task with progress and Cancel and no
  timeout. Tools > Background Tasks and the status bar's "N tasks
  running" came with it (gossms `tasks.go`, `tasks_dialog.go`): this was
  pgMS's first long-running task.
- **The "objects picker" picks kinds**, on an Objects page: one row per
  `scripting.ObjectGroups` entry, Object Explorer's words, passed to
  pgmo's `ObjectScriptOptions.Kinds`. A kind that only restates a link
  (a sequence's OWNED BY) is scripted when both its groups are; the
  database's default privileges follow Include privileges. A subset's
  header names its groups and says to run it where the rest exists.
  Nothing ticked is refused. No per-object picker: pgmo filters by kind.
- **pg_dump is a second engine, not a replacement**: offered when the PATH
  has one whose major version is at least the server's (pg_dump refuses a
  newer server), greyed with the reason otherwise. It scripts every kind,
  so a subset is refused with it. Include privileges maps to the absence
  of `--no-privileges`; owners are scripted by both engines.
- **The password goes in a password file of the run's own**
  (`PGPASSFILE`, 0600, removed after), not on the command line nor in
  `PGPASSWORD`: no other user reads it from the process list or the
  environment. A connection without one reads `~/.pgpass`, as pgMS's own
  did. The rest of the connection is pgmo's keyword/value text in
  `--dbname`, the Custom Properties left out (libpq refuses runtime
  parameters as keywords).
- **The query window gets the dump without `\restrict`/`\unrestrict`**
  (pg_dump 17.6+): psql meta-commands the server would refuse as SQL. A
  file keeps them, for psql. `--encoding=UTF8` whatever the database's.
- **The status message waits for the window's connection**
  (`openQueryWithTextThen`, gossms's), so "Connected to …" does not
  overwrite "Scripted N objects".

## Maintenance: gossms's confirm-then-progress, a session of the run's own (2026-12-10)

P10.4.

- **gossms's index maintenance, ported as a cascade**: Object Explorer's
  Maintenance ▸ verb, above Script <Noun> as (where SSMS keeps Tasks), on a
  database, table, materialized view and index; confirmed with what the
  command locks, Script on the confirmation (Delete's), then the progress
  dialog — modal, as gossms's Rebuild, not a Background Task. Options are
  verbs (Vacuum Full, Reindex Concurrently), not a dialog of checkboxes:
  the combinations worth a click are few, and the rest is a script.
- **A database offers no FULL or FREEZE**, a system object nothing (the
  database-wide commands cover the catalogs), a foreign table nothing, a
  database allowing no connections nothing (withheld, saying so).
- **The run opens a session of its own** (`OpenSession`, then a pgmo
  `Server` over that one connection, so pgmo's write runs there): its PID
  is what picks the command's row from the cluster-wide progress views — an
  autovacuum on the same table would otherwise answer — and its notices are
  the run's. A VACUUM or ANALYZE of a relation the role may not touch is a
  WARNING, not an error; even the database owner's VACUUM skips the shared
  catalogs, one warning each. They are shown in a text dialog afterwards,
  the status line counting them.
- **Progress is read once a second on the pool**, `Database.Progress` and
  `SessionByPID`: one sentence, the phase and its counts where the view
  counts them, a database-wide command's current relation, and a lock wait
  with its holders' PIDs (no view counts that, and it is why a maintenance
  command looks stuck). REFRESH has no view: the sentence stays, the
  elapsed time runs.
- **No timeout**: the length is the data's. Cancel sends pgmo's cancel
  request; the run's session is closed either way.
- **The gate, probed on pg15–pg18**: VACUUM and ANALYZE of a relation are
  its owner's or the database owner's; REINDEX, CLUSTER and REFRESH the
  relation owner's alone; a database's its owner's; from 17 MAINTAIN on the
  relation or pg_maintain as well. MAINTAIN is read from the relation's ACL,
  which tables, materialized views and their parts now carry
  (`nodeData.Grants`); the database's owner from the tree's database node.

## Activity collection: gossms's collector, PostgreSQL's counters, waits as a gauge (2026-12-10)

P11.1.

- **gossms's collector and store, ported as they are**: one Collector per
  monitored server, its rate, pause, Trigger and coalesced controls, the
  failure backoff, a 30-minute store whose newest 60 samples keep their
  Detail. gossms's TempDB collector, Poller, helper procedures (sp_block,
  sp_WhoIsActive), memory clerks and schedulers have no PostgreSQL
  counterpart here: temp files are `pg_stat_database`'s, the blocking tree
  is pgmo's `BlockingTree` (P11.3).
- **No permission prologue**: every statistics view is readable by any role.
  What `pg_stat_activity` withholds without `pg_read_all_stats` (another
  role's state and wait) is counted as `SessionStats.Hidden` — a partial
  picture the dashboard can say so of — not refused as gossms refuses
  without VIEW SERVER STATE.
- **Waits are a gauge**: PostgreSQL keeps no cumulative wait totals, so a
  sample counts the processes working at the read by `wait_event_type`
  (CPU for a working one that waits on nothing) — sampled average active
  sessions, as pg_activity and Performance Insights show them. Working:
  state active or fastpath; a stateless server process unless it waits on
  Activity (its idle main loop) or Extension (an extension's idle worker,
  pg_cron's launcher); never an Activity wait (a WAL sender reports active
  while idle). Measured on pg15 and pg18. The reading session is left out.
  The categories are the server's own type names, so labels read as
  `pg_stat_activity` does.
- **Rates over the server's clock**: each reading's `SampledAt`
  (`statement_timestamp()`), not the client's, so a slow round trip does
  not dilute them. A counter that went backwards, or a row whose
  `stats_reset` moved, contributes nothing for that interval; a database or
  `pg_stat_io` row absent from the previous read too.
- **I/O on 15 is cluster blocks**: reads, hits and read time from
  `pg_stat_database`, writes from the background writer's, the backends'
  and the checkpoints' buffers (`IOFromBlocks`); `pg_statio_*` counts the
  same per relation in each database, which a per-relation view (P11.2)
  may read. From 16 `pg_stat_io`, WAL's rows (18) kept out of the data
  total and counted as WAL writes/syncs, which 18 moved there from
  `pg_stat_wal`; backend buffer writes from `pg_stat_io` from 16, from
  `pg_stat_bgwriter` on 15.
- **Cache hit with no lookups is 100%**: nothing missed the cache; a 0 would
  draw an idle server as a cold one.
- **The monitor's own reads count**: each is its own transaction, about
  three a second at the 2-second rate, in TPS and buffer hits — as
  gossms's own batches count in Batch Requests/sec.

## Activity Monitor dashboards: gossms's History and Sample, PostgreSQL's sections (2026-12-10)

P11.2.

- **gossms's panel and dashboards, ported**: History (the store's 30
  minutes) and Sample (its newest sample) as fixed-size canvases through a
  viewport, one collector feeding both, rate/Pause/Retry, a History click
  pinning the column's values. The plan's four dashboards (Overview, I/O,
  Waits, Checkpoints/WAL) are the four sections each tab draws, as
  gossms's are Activity, Waits, Memory and Database IO, rather than four
  tabs: a tab per dashboard would split one instant over four screens.
- **Sections**: Server Activity (sessions by state stacked, transactions,
  cache hit, tuples, temp MB), Waits (full width on History: wait patterns
  need horizontal history), Data I/O, Checkpoints / WAL. Tuples written are
  one series (inserted + updated + deleted) on History so the legend fits;
  Sample splits them.
- **Latency says when it is not measured**: with `track_io_timing` off the
  server times nothing, and a 0 ms line would read as fast storage; the
  latency panels say "track_io_timing is off" instead. The collector reads
  the setting each tick, since a reload can turn it on.
- **Sessions by state**: Active (with fastpath), Idle in transaction, Idle
  in transaction (aborted), Idle; Disabled is in the Sessions total only.
  Hidden sessions (no `pg_read_all_stats`) are a KPI shown only when there
  are some.
- **Checkpoints as counts**: checkpoints are rare, so per-second rates
  would chart as noise; the KPI counts the timed and requested ones over
  the samples held ("Checkpoints in 12 min").
- **Header names the server as Object Explorer does** (host[:port], the
  profile where there is one) and its release; `ServerConn.Address` is
  `Label` without the user.
- **No permission gate**: the menu items need only an open connection
  (every statistics view is readable; P11.1).
- **T5 not taken**: the SQL-agnostic canvas is already tuikit's `charts`;
  pgms keeps gossms's `dashboard` package shape of its own.

## Processes and Blocking tabs: gossms's Sessions and Block, over pgmo's reads (2026-12-11)

P11.3.

- **Two tabs, as gossms's two**: Processes (gossms's Sessions,
  sp_WhoIsActive) is `pg_stat_activity` as a grid; Blocking (Block,
  sp_block) is pgmo's `BlockingTree` drawn in its first column, head
  blockers at the left and each waiter under what it waits on — a process
  waiting on two others shows under each. gossms's `amProcTab` is ported
  with its procedures replaced by `Server.Sessions`: read when first shown,
  on R and on each switch; no timer.
- **The panel's own connection**, not one per tab: gossms gave each
  procedure a connection so a slow one could not delay the dashboards'
  tick; a `pg_stat_activity` read is a moment and the connection is a pool.
- **Switches**: Idle Sessions (I; off leaves out state `idle` — an idle
  session in a transaction stays, as sp_WhoIsActive's default keeps a
  sleeping session holding one) and System Processes (S; off reads
  `ClientSessions`). Blocking reads every process: an autovacuum worker can
  block. The monitor's own reading session is left out.
- **Columns are `pg_stat_activity`'s names** where they are its columns, so
  they read as psql shows them; `client` (host:port, `local` over a socket),
  `blocked_by`, `xact_age` and `state_age` are derived. Ages run from the
  read's own `query_start` — the server's clock — not the client's. A value
  the server left empty (no wait, withheld from this role) is a NULL.
- **Cancel Query and Terminate Session** (gossms's Kill Process) re-read the
  process first (a PID is reused) and ask, default No; Terminate waits up
  to 5 s for the exit so the refresh shows it gone. The monitor's reading
  session is refused; its other pooled connections are not told apart (a
  terminated one is replaced by the pool).
- **The gate, probed on pg15 and pg18**: a process of a role whose
  privileges the connected role holds, or any with `pg_signal_backend` —
  but a superuser role's process, and one with no role (the autovacuum
  launcher), a superuser's alone ("must be a superuser to cancel superuser
  query" on 15, "permission denied to cancel query" on 18). Auxiliary
  processes (checkpointer, background writer, walwriter, io workers) are no
  one's: the server answers false with a WARNING, and the status line says
  the process was not signalled. `gate.Signal`; the target role's SUPERUSER
  comes from the capability probe, which pgmo's `RoleAccess.Superuser` now
  reads.

## Locks and Progress tabs: two more grids of the same tab, a session read beside each (2026-12-11)

P11.4. gossms has neither tab (SQL Server's Activity Monitor shows neither
as a grid), so these are pgMS's own, built as P11.3's `amProcTab` is.

- **One tab type**: Locks and Progress are `amProcTab` kinds — read when
  first shown and on R, a grid with the query panel's cell menu, Cancel
  Query and Terminate Session on the selected row's process.
- **A `pg_stat_activity` read beside each**, after the view's own: pg_locks
  and pg_stat_progress_* carry no role, query or wait, and the signals are
  gated on the process's role. Two statements, not a snapshot: a process
  ended in between shows NULLs and an ungated menu (the server answers).
- **Locks are pg_locks' columns**, in pgmo's order (PID, granted first),
  `t`/`f` as psql shows them; the object columns only where pg_locks sets
  them for the type; `wait_age` from `waitstart`, on the server's clock. A
  prepared transaction's lock has a NULL pid and no process. Waiting Only
  (W, off) narrows to the awaited locks; the monitor's own are left out.
- **Progress is one grid for six views**, in PID order — a CLUSTER or
  VACUUM FULL rebuilding indexes shows in two, so twice. The phase and its
  counts read as the maintenance dialog's sentence (`maintenance.…Step`,
  one wording, P10.4's moved there and exported; COPY's bytes and rows and
  a base backup's streamed bytes added); `done` is the counted share,
  NULL for a phase that counts nothing. A command the server hides from
  the role shows its PID, command and database alone.
- **Auto Refresh, on the Progress tab only, on at first**: progress is
  what moves. It rides the dashboards' collector — a re-read per sample
  while the tab shows — so it has the panel's rate and stops with its
  Pause, with no timer of its own; skipped while a read is in flight or
  the grid's menu or value popup is open (a new source closes both: found
  driving, the Cancel Query chosen from a menu went nowhere). Locks has
  none: a lock list changes under the reader too fast to act on.
- **Relations of other databases are named in their own database**:
  pg_locks and pg_stat_progress_* are cluster-wide but a name is only in
  its database's catalog, and the panel's connection is on one. The OIDs a
  read left unnamed are grouped by database and read with pgmo's new
  `Database.RelationNames` (one `pg_class` read, through that database's
  pool); a database the role may not connect to keeps its OIDs.

## Top Queries: gossms's Query Store panel, one ranking of pg_stat_statements (2026-12-11)

P11.5. gossms's `QueryStorePanel` ported as `TopQueriesPanel`: its two
tool rows, chart over a ranking grid over a second pane, the gesture
routing, the busy latch and `latest` reads, the Show Value of the whole
statement. What differs is PostgreSQL's:

- **One ranking, not seven reports**: pg_stat_statements has counters
  since a reset, no intervals and no plans. The selectors are Order
  (pgmo's every `StatementOrder`), Database (the one opened on, or all),
  Top (10/25/50/100) and Statements (all, or top level only); no window.
  The counters are cumulative, as the view shows them.
- **Read through one database, per (connection, database)**: the
  extension must be installed in the database read from, and its counters
  are the cluster's. A database node's Top Queries reads through that
  database and lists its statements; Tools > Top Queries and the server's
  context menu read through the connection's database and list every
  database's. A database without the extension says so and where to go.
  The reads use Object Explorer's connection (pgmo's pool for the
  database), as gossms's panel used its host connection.
- **The second pane is the selected statement's every counter**, where
  gossms had its plans: from memory, Top read them all.
- **Show Plan is EXPLAIN of the normalised text in the statement's own
  database**, never ANALYZE: a generic plan (`GENERIC_PLAN`) when the text
  has `$N`, which only 16+ can plan unbound (a bound value would fold into
  the plan, § EXPLAIN); a parameterised statement on 15 is refused with the
  reason, a parameter-free one planned. Statements EXPLAIN cannot take are
  refused by their first keyword (a CREATE without AS too). The plan opens
  as the server's JSON in a value panel until P12's viewer.
- **Open in Query Window** gives the normalised text, on its database, to
  fill in and run — not Show Plan's route: the query window's extended
  protocol cannot send an unbound `$1` (probed on pg18: "bind message
  supplies 0 parameters").
- **Reset Statement… and Reset All…**, confirmed, behind the progress
  dialog; gated on pgmo's new `StatStatements.CanReset` (EXECUTE on any
  overload of `pg_stat_statements_reset`: a superuser by default, or a
  grantee). A statement is its role, database and query id together, so all
  three are named; a hidden statement (no query id) is refused, since a
  zero query id resets every statement.

## Server Log viewer: gossms's Log File Viewer over the log directory's files (2026-12-11)

P11.6. gossms's `LogViewer` ported (its `viewerPanel` shell, toolbar row
with More, Filter field, merge checklist, details pane, Export, the busy
latch and `latest` reads, the gesture routing), over pgmo's server log
(P6.4: `ServerLog`, `LogFiles`, `LogFile.Read`, `LogParser`,
`RotateLogFile`). What differs is PostgreSQL's:

- **Formats, not families**: the collector writes the same entries once
  per format in `log_destination`, so the Format selector (stderr, csvlog,
  jsonlog — those with a file) takes gossms's family selector's place and
  files of two formats are never merged. The first read picks csvlog, then
  jsonlog, then stderr, among the formats written now: the first two carry
  every field, stderr only what `log_line_prefix` writes. The File
  selector lists that format's files, newest first, with size, last write
  and "(current)"; Select Files... merges several (File column).
- **No Search dialog**: `xp_readerrorlog` searched server-side;
  `pg_read_binary_file` returns bytes, so a file is read and parsed here
  and the Filter field narrows it, over severity, SQLSTATE, every message
  text, statement, role, database, application and PID. Each file is read
  to its last 16 MB (`log_rotation_size` defaults to 10 MB), the parser
  resynchronising on the first whole entry; the status line says so.
- **Follow** (F, or the cell) is new: every 2 s it reads from where the
  last read ended, merging the new entries at the top — the cursor stays
  on its entry, or on the newest when it was there. A file shorter than
  that offset was truncated and is read again; a current file other than
  the one followed means a rotation: the old file is finished and the new
  one read from its start, both on screen. Follow goes on while the
  selection holds the current file, and stops on a failed read or when an
  older file alone is chosen. A stderr entry is shown only at a line's
  end (continuation lines come in the same write: the collector writes an
  entry whole).
- **Grid columns follow the format**: Time (log_timezone, to the
  millisecond), Severity, PID, User, Database, Message; the three middle
  ones only when some entry has them (a stderr prefix without %p, %u,
  %d). A line the server did not format (a child process's) sorts with
  the entry before it. The details pane shows every field the entry has
  and each text (Message, Detail, Hint, Context, Statement with its error
  position, Internal query, Location) as written.
- **Recycle is Rotate...** (`pg_rotate_logfile`), confirmed, behind the
  progress dialog, waiting up to 2 s for the collector to name its new
  files (the function only signals it); then the new current file is
  shown, or while following the next step adds it. Gated on pgmo's
  `ServerLog.CanRotate` (SUPERUSER or EXECUTE on the function).
- **Access is said before reading**: listing needs SUPERUSER or pg_monitor
  (`pg_ls_logdir`); without it, a role that may name the current files
  (`pg_current_logfile`, pg_monitor from 17) gets those; reading needs
  SUPERUSER or EXECUTE on `pg_read_binary_file` and `pg_stat_file`. A
  collector that is off is pgmo's `Available` message.
- **Opened from Tools > Server Log and the server's context menu** (where
  gossms's View SQL Server Log is), one panel per connection; Object
  Explorer has no Management folder of log files.
- **The Filter field keeps its room** while the row is twice its width:
  a file name fills the File selector, and the buttons going behind More
  costs less than the filter going (gossms drops the field first).

## EXPLAIN plan model: gossms's showplan over pgmo's parser (2026-12-11)

`internal/explain` is gossms's `showplan` (`Plan`, `Statement`, `Node`,
`Rank`) without a parser of its own: pgmo's `ParseExplainJSON` (P6.5) reads
the document, and `Statement` and `Node` embed its `QueryPlan` and
`PlanNode`, so every typed field and every key in document order reach the
viewer unchanged. What the package adds is what a viewer derives:

- **Time is on the processes' wall clock.** Actual Total Time is an
  average per loop, so a node's inclusive time is that × loops, divided
  below a Gather by its processes — the Gather input's loops per Gather
  loop, which counts the leader only when it took part. Exclusive time is
  inclusive less the children's, at least zero; buffers the same, out of
  pgmo's (inclusive) counts. On the corpus and live on pg15–pg18 the own
  times and buffers sum to the root's.
- **An InitPlan is charged where it ran**, not to the node it is listed
  under: a CTE to the first CTE Scan of it, a scalar subquery to the first
  node (preorder) whose keys reference it — `$N` before 17 (from its
  "(returns $N)"), `(InitPlan N)` from 17. A reference only in an Index
  Cond (Order By, TID Cond) of a Nested Loop's inner side goes to the
  Nested Loop: those keys are evaluated on rescan, which the Nested Loop
  does before the scan is timed (live on pg16/pg17, the scan took less
  than the InitPlan). Last, on a timed plan, a node that took less than
  the InitPlan moves the charge up. Unreferenced (an Output-only use
  without VERBOSE): the node it is listed under.
- **Own cost is gossms's**: total less the children's. A SubPlan's cost is
  charged per call to its caller, so a caller keeps every call's cost but
  the first; PostgreSQL's costs cannot separate them.
- **The estimate's error is per loop**, actual over planned, each at least
  one row (`EstimateRatio`; `EstimateFactor` either way). A node that ran
  zero times has none.
- **Names are FORMAT TEXT's** (`DisplayOp`, `Label`): the aggregate
  strategy and partial mode, join type, set-operation command, ModifyTable
  operation, Parallel/Async, Backward, "using index", "on schema.relation
  alias", quoted with `pgsql.QuoteIdent`. Each corpus case has a FORMAT
  TEXT twin and every line's name is checked.
- **auto_explain's plan opens**: a lone `{"Query Text", "Plan"}` object is
  one statement with its text (pgmo, `QueryPlan.QueryText`); a UTF-16 file
  with a BOM is decoded first (gokit `textenc`), as gossms reads .sqlplan.
- **`Rank` gains `RankByEstimate`** for the worst-estimate highlight
  (P12.2); gossms's Live Query Statistics and missing indexes have no
  PostgreSQL counterpart and are not ported. Compare is P12.4.

## EXPLAIN plan viewer: gossms's planview, four tabs, shares of time (2026-12-11)

`internal/tui/planview` is gossms's planview over `internal/explain`:
the same control (tab bar, statement selector, graph canvas and Properties
strip, tree with details, Properties/Node Summary section, search, gesture
routing, clipboard), its names and keys. What differs is PostgreSQL's:

- **Four tabs**: Plan, Tree, JSON (the document, laid out when it came on
  one line), Text (keys 1–4). Text is EXPLAIN (FORMAT TEXT) rebuilt from
  the JSON (`explain.Plan.Text`), following explain.c's text branches for
  15–18: zero counts and false flags left out, Sort Method/Buckets/
  Batches/Buffers/WAL/Heap Blocks/Hits/Storage/Tuples folded on one line,
  workers as "Worker N:", grouping sets, target tables, triggers, JIT,
  Settings, Planning, Serialization; an unknown key as "Key: value".
  `TestLiveTextMatchesFormatText` explains 26 statements both ways on
  pg15–pg18 and matches line for line with the figures masked. Two things
  the JSON does not say are guessed: a trigger's relation is named when
  the triggers are on several tables, "Inner Unique" only on a VERBOSE
  plan (one with Output lists).
- **Shares are of time on a timed plan**, of cost otherwise: the
  percentage on a tile and a row, and the 🔴/🟠/🟡 badges (gossms's 80/40/20
  thresholds), rank by `Statement.TimeShare` when EXPLAIN ANALYZE timed the
  nodes — time is what a reader of an analyzed plan is after; the details
  show both Cost % and Time %.
- **Warnings are explain's** (`Node.Warnings`, gossms's slot for SQL
  Server's): the node with the most own time (a timed plan of two nodes or
  more), the worst row estimate when 10× or more off (`BadEstimateFactor`,
  per loop, the first in preorder on a tie), a Seq Scan of 100,000 rows or
  more (`LargeScanRows`: read, its filter's removals included, when
  analyzed; expected, on an estimated plan, which does not say what the
  filter removes), and a sort, hash or hashed aggregate that spilled to
  disk (in the node or a worker). They take gossms's ⚠, warning colour,
  Status column, `w` jump.
- **Names are FORMAT TEXT's**: a tile shows `DisplayOp` over what it reads
  (the rest of `Label`), a tree row the subplan it heads, `DisplayOp` and
  the rest of `Label`. Tiles are 28 wide (gossms's 20): PostgreSQL's names
  run longer.
- **The details are explain's figures**: operation, object, relationship,
  Cost %, Time %, the cost range and own cost, rows estimated per loop and
  actual over every loop, the estimate's error ("49× under"), own and total
  time, processes, workers, own buffers, width, parallel, warnings. The
  bottom Properties section lists every key EXPLAIN reported.
- **Node Summary** sorts by cost, rows, time and estimate error (`e`,
  `RankByEstimate`).
- **Not ported**: live query statistics and missing-index suggestions
  (no PostgreSQL counterpart). Expand, File > Save, Compare and the plan
  context menu are P12.3/P12.4; the hooks (`OnExpand`, `OnContextMenu`)
  are kept.
- **T6 not extracted**: the graph layout is gossms's `graph_layout.go`,
  ninety lines with one tuning constant changed; a tuikit package for two
  callers is not worth an API to keep stable. Ported, as T5's remainder was.
- **PlanPanel** is gossms's, the plan viewer's window; Top Queries' Show
  Plan opens one instead of the JSON in a query window.
