# Open threads

Work knowingly left undone, deferred scope and what to watch. Close an item by
deleting it. The plan (what will be done, in order) is `PLAN.md`; this file
is for what is *not* being done, or is blocked.

## Version support: the policy

The floor is **PostgreSQL 15** (`PLAN.md` D2), the oldest lab cluster. Every
gate is held in pgmo's `version_gate.go` and swept on pg15 (`PLAN.md` P1.4,
P3.8). The gates themselves are recorded in pgmo's `OPEN-THREADS.md`.

## Environment: what the lab can and cannot do

The clusters are described in `testing.md`. Since the D10 reconfiguration
(2026-11-20; `PLAN.md` § Lab gaps has the exact state) all four preload
`pg_stat_statements` and `pg_cron` (both created in `radu`; pg_cron runs jobs
as background workers) and run `wal_level = logical`. Still missing:

- A physical standby: physical replication views (P14.1) are read only on
  primaries with nothing attached.
- `sslmode=verify-full`: TLS is on, but no CA for the server certificate is
  known to the client side.

`testing.md` does not mention the D10 settings either. Left for the author,
since that file is preserved as is.

`testing.md`'s note that `sslmode=disable` "assumes the lab clusters have no
TLS configured" is out of date: every cluster has `ssl = on` and negotiates
TLSv1.3. Left for the author to update (that file is preserved as is).

## Upstream drift

Code copied from gossms (`PLAN.md` P7.2.4) and the gokit extraction (D11) drift from their source. The
upstream check (`CLAUDE.md` § Upstream baseline) is how it is caught.

**gossms commits reviewed 2026-12-08 (`PLAN.md` § Upstream sync log) and not
yet ported**, in areas pgms has built:

- **Details pane titles** (`4cbf700`, its Details half): the connection
  caption with edition, the last-refresh time and a Refresh icon in the
  panel title (`panel_title.go`); no duplicate server identity in the root
  heading.
- **MC themes in Details** (`8032d32`): the `/..` parent row (tuikit
  `DataGrid.OnParentClick`, drawn when the palette sets
  `GridShowParentRow`), fixed-folder prefixes, an empty listing selecting
  `/..` (Enter on a child row came with the footer, 2026-12-10).
- **MC tree branches** (`30e0c2b`, with `9c4c5a4`'s Options tree style):
  connected branches, three-column levels, icon-free roots under MC.
- **Composite Table and View Details** (`7a4eea0`, `7146fe8`, fixes
  `30c4947`, `15bcb18`): metrics plus embedded child-family grids for a
  table; a read-only definition editor above the columns for a view.
- **Grid edges from the theme** (`bab00df`, its Details half).

**tuikit/gokit features reviewed 2026-12-10 and not yet adopted** (their
gossms users are after the baseline):

- **Footer, not ported with it** (gossms `a048389`): Tab/Shift+Tab entering
  Details at its first or last control and leaving it at the opposite
  boundary (`focusTabEntry`), and the too-small terminal gating (a "Terminal
  too small" frame, panel overlays' input held dormant). The footer itself
  is ported; pgMS's too-small terminal still draws the last layout, minus
  the footer.
- **Details item colours** (tuikit `274270c`, gossms `a894673`): goes with
  the MC themes in Details above.

**For later phases** — built from the new baseline, so these come with the
gossms code they read; listed so none is missed:

- P9 (the executor's `4aae454`, `4326e0e`, `1ca0b10`, reviewed with P9.4,
  are n/a: the session is pgmo's own connection, never a pool checkout,
  and PostgreSQL has no `GO n`): completion mechanics (`fa9d965`
  schema-qualified insert of an unqualified candidate, `d6a56a3` Enter at
  an alias position, `10d1d9f` phases; the T-SQL vocabulary is n/a), the
  active query database in Object Explorer (`2874a6f`, `51cd9db`, `660bbca`, `aa2c8c7`, `fbab00c`'s
  `StyleTreeCurrentSelected`), current-line highlight (`1d2063c`), SQL input
  keeping its line endings (`56a219c`), opening `.sql` files from the
  command line and the desktop entry (`808eb11`, `42bdeb2`), result-grid
  edges (`bab00df`), picture brightness/contrast and gotuipic v0.0.3
  (`abe5a4c`, `c6ab6cf`, `e2e6913`).
- P11: chart tooltips through `charts.Pin` (`7be40cb`), scrollbar drags
  (`38df344`), column widths kept across column changes (`8a7c238`), one
  refresh control and connection identity (`bcdf7f4`, `ff18f68`), header
  styling and titles (`7db3af8`, `4cbf700`).
- P12: tree Left goes to the parent (`1d2063c`), gesture routing
  (`38df344`, `f4e617b`), scroll clamp after collapse (`c1cf5cd`),
  `StyleTreeSelected` (`fbab00c`), partly visible graph tiles (`ecb46e4`),
  MC tree rendering (`30e0c2b`).
- P14: shared replication panel headers (`597bb9f`).
- P15: Microsoft Store packaging (`a71a4d2`, `50d9512`, `cdf8461`,
  `f8a1bd3`, `44b1146`, `00ba8e0`) only through P15.2.5; `wintest.sh` env
  (`36c62ca`).
- P16: every `internal/cli` commit (safety classification, parameters,
  output escaping, response-file encodings).

## P7.2.4 leftovers: what the copied code waits for

Copied from gossms `765e0891e2a3` ahead of its callers:

- `emergency_save.go` saves any panel implementing `recoverablePanel`
  (`Dirty`, `Text`); the query panel does since P9.4.
- Not ported, no PostgreSQL counterpart: gossms's `tracked.go` (Query Store
  tracked queries), the auth-method table, Extended Events settings, the
  `SQLFormatStyle` setting (pgms has one SQL style), and the legacy
  password and `encrypt` formats (`docs/decisions.md` § Saved connections).

## P7.4 frame: what each later phase adds to it

The frame (`PLAN.md` P7.4) carries gossms's mechanisms but only the menu
items, keys and help lines whose action exists. Each of these lands with its
action, in gossms's position, its key added to `helpLines` in the same change
(`TestHelpListsEveryMenuShortcut`):

- **P8 Object Explorer** (the tree, Refresh/F5 and the icon style landed
  with P8.1, Group by Schema's View item, Alt+G and title button with
  P8.3, the Filter pair with P8.4a, the node drag with P8.4b, the Object
  Explorer Details panel and Ctrl+0 with P8.4c1): the context menus' further
  items.
- **P9 Query panel** (Ctrl+N, F5, the Query menu's Execute/Execute at
  Cursor/Cancel/Reconnect/Refresh IntelliSense, the toolbar's query
  buttons, the Ctrl+Tab middle stop, the open-transaction prompts, the
  clipboard arms, the drop's insert and Options' indent landed with P9.4;
  Results To Text/Grid/File with P9.5; Ctrl+O/S, File > Open/Save/Save
  As/Export Results, the save prompts and Alt+Shift+F with P9.7):
  Edit's editor items, Find/Replace (Ctrl+F, F3), Alt+Z; the
  plan items and toggles (P12); the status bar's "N servers connected"
  suffix ("N tasks running" landed with P10.3).
- **Later**: Help > Check for Updates (P15). Tools > Activity Monitor and
  the toolbar's 📈 landed with P11.2. Tools > Background Tasks and the `loop.Tasks` registry landed with
  P10.3, Generate Scripts being the first long-running task.

Options already offers settings nothing reads yet (cell and text lengths,
max fetch rows, IntelliSense, export formulas): they are saved, and read by
P9's results and editor as in gossms.

## P7.5 Connect dialog: what it does not offer

- No field for `sslcert`/`sslkey` (client certificates), `target_session_attrs`,
  `connect_timeout` or a different port per host: `config.Connection` has none,
  so a connection string naming one is refused on the Connection String tab
  rather than dropped. A service entry may still set them; pgx applies them.
- `pgms profile test <name>` (the Profile dialog's purpose) is P16's command
  line; until then a profile name only labels the History row.
- Object Explorer roots have no children until P8's tree; File > Disconnect
  acts on the selected root.
- The Delete confirmation and History labels name a connection by
  `connectionLabel`; the dedup key stays `GeneratedName`.

## P7.6 capability probe: what is not read yet

`internal/db` probes and caches (`PLAN.md` P7.6); the gate (P8.6) reads the
cluster scope (`Capabilities`). The server-node Refresh re-probe and the
selection's priming of `DatabasePrivileges` landed with P8.1.

- **`DatabasePrivileges` gates two actions**: Rename on a schema
  (`gate.DatabaseCreate`, P8.7a) and New Schema / New Extension (P8.7b),
  reading `known` before withholding.
- A database created through pgMS is unknown — offered — until a
  server-node Refresh: `DatabasePrivileges` does not re-probe for a name it did not see.

## P8.1 Object Explorer: what the tree leaves out

- **Publications, Subscriptions, Replication, pg_cron**: in P8.1's list but
  deferred to P14.3/P14.5 with the author (2026-12-02), since pgmo has no
  listing for them yet (P14.1, P14.2, P14.4). Each lands as its folder: the
  first two among a database's folders, the other two on the server node.
- **Relation parts** (P8.2): a table's Constraints leave out its NOT NULL
  constraints (from 18 a named row per such column; the column's label says
  "not null") — Table Properties' Constraints page (P8.5) is where they show.
  A column has no primary-key glyph (gossms's `IsPrimaryKey` override): the
  Columns folder reads columns only. Inheritance children (INHERITS, not
  partitions) stay in Tables; the Partitions folder is a partitioned
  table's alone. Functions, sequences, types and the rest are still leaves.
- **Foreign Data Wrappers** lists the wrappers only; their foreign servers and
  user mappings (pgmo `ForeignServers`, `UserMappings`) have no node and no
  plan item. pgAdmin nests them under the wrapper.
- **Settings** is a flat list of names (a pending restart marked) in the
  tree; Details lists values, units, sources and contexts (P8.4c1); they are
  edited in Server Settings (P8.5d), Properties... on the folder or a setting.
- **Context menus** are Refresh everywhere, Disconnect on the server, the
  Filter pair on a filterable folder (P8.4a) and Properties... on schemas,
  sequences (P8.5a), databases, roles, tablespaces and extensions (P8.5b),
  tables, views, materialized views, indexes, functions and procedures
  (P8.5c), the Settings folder and each setting (P8.5d), Rename / Move to
  Schema / Delete (P8.7a), a folder's New <object>... (P8.7b): New Query (P9)
  and Script As (P10) join in gossms's positions.

## P8.3 Group by Schema: what waits for later phases

- **Writes** (P8.7a): `listingParent` is what a write's folder reload goes
  through (a group has no loader); the rename/Move-to-Schema follow
  (`ObjectExplorer.Follow`, `landFollow` opening the group the object lands
  in) is ported.

## P8.4 folder filter: what it does not offer

- **A relation's folders** (Columns, Indexes, Triggers…) take no filter:
  pgmo's part reads (`Table.Columns` and the rest) have no `ObjectFilter`,
  and pgMS filters no rows itself (`docs/db-rules.md`). gossms filters a
  table's Triggers client-side. A pgmo feature first, if wanted.
- **No System or Extension Member row**: `ObjectFilter.System` and
  `ExtensionMember` exist, but the System folders already split the first;
  a True/False row (gossms's Is Memory Optimized kind) would carry the
  second. Not in gossms, so not ported.
- **No Creation Date**: PostgreSQL records none.
- **Session only**, as gossms: nothing is saved to the config.

## P8.4b node drag: what it leaves out

- **Only the active query panel's editor takes a drop** (P9.4); anywhere
  else says where to drop. tmux sends no mouse events, so the drop is
  unit-tested only.
- **A routine drops its name alone** (`app."Total"`), not its signature:
  what follows in a query is the caller's to write, as in gossms. A
  `DROP FUNCTION` needs the arguments when the name is overloaded.

## P8.4c Details pane: what it leaves out

- **Sizes only where P8.4c2 put them**: the Databases and Tables folders'
  columns and a database's record. Materialized views, indexes, a table's
  own record and a schema have none yet (pgmo has `Table.Size`,
  `MaterializedView.Size`; no per-index or per-schema read).
- **A partitioned table's size is its own, 0 B**: its rows are in its
  partitions, which the Tables folder does not list (pgmo
  `OPEN-THREADS.md` § databases: summing the tree is a pgmo feature first).
- **A database's record reads its size on every fetch**: `SpaceByKind`
  stats every file of the database, as `pg_database_size` does; on a
  database of very many relations the record waits on it. The Databases
  folder fans one `Database.Size` per row (8 at a time), not one read for
  all.
- **ROWS counts estimates** (`n_live_tup`/`n_dead_tup`), up to a second
  late, TOAST chunks left out; a database never analyzed may show none.
- **Delete** from the pane is the grid menu's, over the selected rows
  (P8.7a); there is no Delete key, as gossms.
- **No Query Store** row or pane: PostgreSQL has none; `pg_stat_statements`
  is P11.
- **Multi-line values are flattened** to one line (a comment, a view's
  definition): the full text is Properties' (P8.5) and Script As's (P10).
  A function's, procedure's, trigger's and event trigger's definition is
  the object view's (`detail_browser_object_pane.go`, gossms `d049b49`); a
  view's comes with the composite View Details (§ Upstream drift).
- **The object view's definition does not wrap** until P9's Edit > Word
  Wrap (gossms's `toggleWordWrap` sets it on the editor too); it is
  highlighted since P9.2, as are the Properties Definition pages and the
  New View/Routine query editors. Its mouse routing
  (refresh button, click and right-click in the editor) is unit-tested
  only: tmux sends no mouse events.
- **A dollar-quoted body is coloured as one string** (P9.2,
  `docs/decisions.md` § Highlighting): a function's code in the object
  view and Definition pages reads in the string colour. Colouring an
  `sql`/`plpgsql` body as code needs the lexer to lex inside the quote
  with a nested state the line cache carries; not attempted.
- **A relation's part folders re-read the whole part list** for a record
  (pgmo's part reads take no `ObjectFilter`, § P8.4 folder filter): one
  table's columns, cheap, but not narrowed.

## P8.5a Properties framework: what it leaves out

- **Script Changes has no query window to open** (P9): the script is copied
  to the clipboard and shown read-only (`ScriptDialog`). P9 opens it in a
  query window on the dialog's connection and database, as gossms's
  `openQueryWithText`.
- **No "blocked by session N" on the spinner**: gossms's `watchBlocking`
  finds its own blocked requests by client process id; PostgreSQL has none
  in `pg_stat_activity`, and pgMS cannot yet tell its own backends from
  another pgMS's (a pgmo read of the pool's backend PIDs would). A write
  waiting on a lock spins until Cancel.
- **Not ported until a sheet needs it**: the renaming General page
  (`propPage.renames`, `commitRename`, the header following a rename — no
  sheet renames, P8.5b's included: Rename is the tree's, P8.7), planned
  dialogs, page actions, apply notes. `showReloading` came with P8.5b.
- **Properties is on the tree's context menu only**: not on a Details row's
  menu, not on a key (gossms has neither key).
- **REVOKE takes away only the connected role's grants** (a superuser's:
  the owner's); a grant another grantor made stays and shows again after
  Apply. The Grantor column names who made each; revoking "as" another
  grantor needs `SET ROLE`, which pgMS does not offer.
- **The grantee list is every role**, PUBLIC first: on a cluster of
  thousands of roles the filter is the way in.
- **The Comment editor expands tabs** (tuikit's editor normalises them), so
  saving an edited comment that held a tab writes spaces.
- **Rename and Move to Schema stay the tree's** (P8.7), as gossms's Schema
  and Sequence Properties.

## P8.5b Database, Role, Tablespace, Extension Properties: what they leave out

- **No sheet renames** (P8.7's tree Rename): a database's rename also needs
  no session in it, which pgMS's own pool holds.
- **A database's default tablespace is shown, not changed**: `ALTER
  DATABASE … SET TABLESPACE` needs no session in the database, and pgMS
  holds one (its pool, the Details charts). P8.7's database actions
  (offline-style "close pgMS's sessions first") are where it belongs.
- **Database Parameters lists the database-wide defaults only**: the
  role-in-database ones (`ALTER ROLE … IN DATABASE`) are on each role's
  Parameters page; pgmo's `Database` does not read them.
- **Membership grants and revokes as the connected role** (`GRANTED BY`
  not offered): a membership another grantor also gave stays after a
  revoke, and the row shows it again — as Privileges' REVOKE (§ P8.5a). From
  16 a superuser's grant is recorded as the bootstrap superuser's, and so is
  its revoke.
- **Membership pages list every role**, held first: no filter row yet (the
  Privileges page's filter is the pattern if a cluster's roles make it
  long). Members leaves out predefined roles not already members; neither
  offers `pg_database_owner`.
- **A role's password state is not shown**: `rolpassword` is superuser-only
  (`pg_authid`), so the page cannot say whether one is set; Remove the
  password clears it either way.
- **Extension owner is static**: PostgreSQL has no `ALTER EXTENSION …
  OWNER`. The Version picker lists `pg_extension_update_paths` targets
  (pgmo `Extension.UpdateTargets`), downgrades included where scripts give
  one.
- **Tablespace Options knows the four parameters of 15–18**; one a later
  release adds is shown read-only until added to `tablespaceOptions`.

## P8.5c Table, Index, View, Function Properties: what they leave out

- **Columns and Constraints are read-only**: adding, altering, dropping or
  commenting a column or a constraint, and VALIDATE CONSTRAINT, are the
  tree's (P8.7) or New Table's. pgmo has every write (`AlterColumn`,
  `AddConstraint`, `ValidateConstraint`, `SetColumnComment`…).
- **No column privileges editor**: a column's own grants are shown in the
  Columns detail (`GRANT SELECT (col)`), not edited; the Privileges page is
  the table's.
- **No persistence change** (`ALTER TABLE … SET LOGGED/UNLOGGED`): it
  rewrites the table; not in pgmo yet.
- **A definition is not edited**: a view's query, a function's or
  procedure's body are shown read-only; CREATE OR REPLACE is Script As's
  (P10). A routine's arguments, a function's return type and an index's key
  cannot be altered by PostgreSQL at all.
- **No per-index size and no Fragmentation page**: pgmo has no per-index
  size read (§ P8.4c); gossms's Fragmentation is pgstattuple's
  (`Database.BTreeIndexStats`), a page to add.
- **A foreign table has no sheet**, nor its indexes (it has none), its
  triggers, rules, policies, statistics, aggregates, types, domains: their
  sheets are not in P8.5's list.
- **The Storage page's tablespace list is read when the page loads**; a
  tablespace created meanwhile appears after F5. pg_global is never offered.

## P8.5d Server Settings: what it leaves out

- **Apply always reloads** (pg_reload_conf) after its ALTER SYSTEM writes, as
  gossms's apply always ran RECONFIGURE: there is no "write the file only".
  It then waits up to 2 s for the reload to take effect (pgmo
  `ReloadConfigurationAndWait`) so the re-read page is current.
- **No pending-reload marker**: a line written by hand to a file and not yet
  reloaded is not flagged (pgmo `OPEN-THREADS.md`, the derived
  pending-reload). Configuration Files shows the line.
- **New value is free text** for every type: no picker for a bool or an
  enum. A bool's word and a plain number's range are checked before sending;
  an enum is left to the server, which takes values pg_settings does not list
  (`synchronous_commit = true`).
- **No ALTER SYSTEM RESET ALL** (pgmo `AlterSystemResetAll`): it also removes
  what packaging or an operator wrote (`shared_preload_libraries`); offered,
  it wants a confirmation.
- **The SET and ALTER SYSTEM privileges on a parameter** (`GRANT SET ON
  PARAMETER`, pg_parameter_acl) are not shown or edited; ALTER SYSTEM allowed
  shows only `has_parameter_privilege`.
- **A parameter pending a restart starts New value at the files' value**
  only when the role may read pg_file_settings; otherwise at the running
  value, and writing that back is no change.
- **The server node has no Properties** (gossms's Server Properties:
  General, Memory, Connections…). Its facts are Details'; its parameters
  this sheet's.

## P8.6 permission gate: what it leaves out

- **Menus**: Rename / Move to Schema / Delete are gated since P8.7a
  (`gatedObjectItem`), New since P8.7b (`newObjectEntries`).
- **Member Of is gated as a page**: offered while the role may grant any
  other role (ADMIN OPTION on one, or CREATEROLE before 16); a row for a
  group it may not grant stays editable and the server refuses it. tuikit's
  `ToggleGridRow` has no per-row lock.
- **A role created since the probe is unknown, so offered**, as is an object
  it owns; a server-node Refresh re-probes. Grants made since likewise reach
  the gate only after a Refresh.
- **The banner says "this role"**: it is `current_user`, which a `role=`
  custom property (SET ROLE at login) makes differ from the user the tree's
  root names.
- **ALTER SYSTEM by a non-superuser**: a role granted ALTER SYSTEM on a
  parameter may write it, but Apply's `pg_reload_conf()` needs EXECUTE on it
  (revoked from PUBLIC), so the reload fails after the write landed; the
  gate does not ask about the reload.
- **Parameters pages are gated as a whole**: a database owner or a role's
  own defaults cover user-context parameters; a superuser-context one
  (`log_statement`) is refused by the server, not withheld.
- **Owner changes are gated on ownership only**: the server also wants
  membership (from 16, SET) in the new owner, and CREATEDB for a database;
  it refuses the change if those are missing.

## P8.7a Delete, Rename, Move to Schema: what they leave out

- **No DROP DATABASE … WITH (FORCE)**: pgMS closes its own idle pool on the
  database (pgmo), and the server refuses while any other session is
  connected (55006). The typed confirmation says so. pgmo has `Force`; a
  checkbox beside the typed name needs tuikit's `TypedConfirmDialog` to take
  an option.
- **What is withheld whatever the role holds** (`objectWithheld`): system
  objects and predefined roles, an extension's members (even their rename,
  which the server allows: the extension's scripts would name what is gone),
  template databases (clear Is Template first), the database the connection
  is on, the connected role.
- **No Move to Schema for an extension** (Extension Properties' SET SCHEMA,
  relocatable ones only) nor for a relation's parts, which follow their
  relation; a statistics object moves on its own. **No rename for an
  extension**: PostgreSQL has none.
- **A view's or materialized view's column renames but is not dropped**
  (ALTER TABLE … DROP COLUMN refuses one); Constraints exist on tables and
  foreign tables only.
- **Move to Schema lists every user schema** of the database but the
  object's own; CREATE on the target is the server's to refuse (the gate asks
  only ownership).
- **No DROP INDEX CONCURRENTLY**, no REASSIGN OWNED / DROP OWNED helper before
  a role's drop (pgmo has `Database.ReassignOwned`/`DropOwned`), no drop of a
  foreign server or user mapping (they have no node, § P8.1).
- **Script shows the statements in the Script Changes dialog** and copies
  them, until P9's query window (§ P8.5a).
- **One object at a time from the tree** (a single selection), a batch from
  the Details pane; Rename and Move are the tree's alone, as gossms.
- **Session state keyed by a database's name** (saved folder filters,
  `DatabasePrivileges`) is not moved by its rename: the renamed database's
  folders start unfiltered, and its privileges are unknown (offered) until a
  server-node Refresh.

## P8.7b New dialogs: what they leave out

- **New Sequence is not gated in the menu**: CREATE is per schema and the
  menu holds no schema's ACL; the dialog refuses a schema the role may not
  create in (`schemaCreateRefusal`). Its picker lists every non-system
  schema, those included.
- **No owner on New Sequence** (gossms has none either): Sequence
  Properties changes it. **No Parameters page** on New Role or New Database
  (ALTER … SET after the CREATE): their Properties have it.
- **The Owner picker lists every role but the predefined ones**: the server
  refuses one the connected role is not a member of (16: with SET); the
  picker does not narrow to those.
- **Member Of offers every role but `pg_database_owner`**; a row the role
  may not grant is refused at OK (`RoleGrantor`), not locked in the grid
  (tuikit's `ToggleGridRow` has no per-row lock, § P8.6). New Role's
  memberships take the server's default options (16: INHERIT from the new
  role's Inherit, SET true); Role Properties' Member Of sets them per grant.
- **The selection does not follow the created object** to its new node; the
  folder reloads (gossms does the same). A database or role created here is
  unknown to the gate's per-database and role probes — offered — until a
  server-node Refresh (§ P7.6).
- **New Tablespace was driven only to the server's refusal** (a missing
  directory): creating one needs an empty directory the server's account
  owns on the lab hosts, which pgMS's sessions cannot make. Its statement is
  covered by the Script Changes test.
- **New Extension lists only what the database has not installed**, from
  the server's control files; no extension the server lacks can be named.
- **Script shows the statements in the Script Changes dialog** (§ P8.5a)
  until P9's query window; a password is the placeholder there.

## P8.7c New dialogs on schemas and relations: what they leave out

- **↑/↓ through a radio group changes its choice** (tuikit's `RadioBox`,
  as goSSMS): stepping from New Policy's Name down to Roles passes Type
  and leaves it Restrictive. Seen driving it; a tuikit change (announce
  first) or a Select there would end it.
- **An item list's grid row shows the detail rows' edits only once another
  row is selected**; OK and Script read the edited values (the form's
  commit), so only the grid lags.
- **`TO someone, PUBLIC` is stored as PUBLIC alone** by the server (it
  warns); New Policy sends what was typed and does not warn first.
- **Only New Index and New Policy were driven on pg15**; the others on
  pg18. pgmo's `TestLiveObjectWrites` runs every CREATE on pg15 and pg18.
- **A context menu opened by Shift+F10 has no item selected**: Enter does
  nothing until ↓ (tuikit's menu, as goSSMS).

## P9.3 completion: what it leaves out

- **Where it runs**: the query panel (P9.4) and the New View/Materialized
  View query and New Function/Procedure body editors, all through
  `App.installCompletion`. The object view and Properties Definition pages
  are read-only and get none.
- **Per-keystroke cost** is the script's prefix: `StatementSpan` lexes from
  the top. goSSMS's `PrefixCache`/`BatchCache` (resume from the last `;`
  before an edit) waits until a large script in the query panel shows the
  need.
- **Ctrl+R reloads in the query panel only** (P9.4); a dialog opened after
  a change reloads on its own.
- **Not resolved**: a PL/pgSQL body's own variables and its `DECLARE`d
  names (the body is completed as SQL); `U&"…"` names (escapes undecoded);
  a parenthesised join's alias; columns added by a recursive CTE's
  `SEARCH`/`CYCLE`; temporary
  tables (another session's schema; the query panel's own temp schema
  could be read with its session).
- **Not offered**: routine signatures/argument hints; DDL-specific lists
  (`ALTER TABLE t ALTER COLUMN |`, `DROP FUNCTION |`, `CREATE INDEX … ON
  t (|`); option words inside `WITH (…)`; sequences as FROM items; an
  `INSERT … SELECT`'s select list still offers the target's columns.

## P9.4 query panel: what it leaves out

- **Two backends per tab**: the tab's connection pool (IntelliSense,
  at most its idle connection) and its session. goSSMS's tab holds a pool
  and a session too; a tab sharing Object Explorer's pool would lose its
  `application_name` and die with Object Explorer's disconnect.
- **Every row is kept** in memory up to Max fetch rows (Options, 0 for
  none; P9.5).
- **A statement that failed after describing its columns** (a cancelled
  `SELECT pg_sleep(…)`, a row-time error) leaves its set as a tab, with
  the rows read before the failure, as goSSMS keeps a partial grid.
- **Script Changes still goes to the clipboard** (§ P8.5a): opening it in
  a query window (gossms's `openQueryWithText`) now has its target, but
  retires `ScriptDialog` and changes three callers; a step of its own.
- **The database is the connection's**: the toolbar's picker (P9.8)
  opens a new connection; New Query on another database's node opens a tab
  there.
- **The connection bar names the server as connected through**: a service
  connection reads "service pg18", not the host it resolved to.

## P9.5 results: what they leave out

- **Max fetch rows inside a transaction block fails it**: the cut is a
  cancel request (57014), and PostgreSQL fails the block on any error.
  Messages says so and the bar shows the failed state; a portal row limit
  (`Execute` with a max-rows count) would avoid it but needs the
  protocol below pgconn's `ExecParams`. A set that ended before the cancel
  landed keeps the transaction.
- **A user type's name is unknown**: `ColumnTypes` is pgx's name for the
  built-ins, "" for an enum, a composite or an extension's type (they are
  text-kind, left-aligned). Nothing shows the names yet; a header tooltip
  or Output Column Metadata would need `format_type` over the tab's pool.
- **bytea_output 'escape'** cells are not sniffed for pictures (only `\x…`
  hex is).
- **Results To Text** shows tabs and control characters as the editor
  does, not as psql escapes them; a header with a line break is laid out
  like a cell.

## P9.7 Format Document, files, export: what they leave out

- **A BEGIN ATOMIC body is not laid out**: CREATE FUNCTION has no clause
  rules, so its body keeps the source's lines, as any routine header
  does. A dollar-quoted body is never formatted (one token).
- **CTE SEARCH/CYCLE clauses, MERGE's RETURNING (17+), TABLESAMPLE's
  REPEATABLE, OVERRIDING in odd places** are laid out inline and their
  unreserved words keep their case.
- **The grid sort is code-point order**, not the column's collation; a
  money column sorts as text (its `lc_monetary` form); a non-ISO
  DateStyle's timestamptz falls back to text.
- **Recovered files are not offered at start**: they wait in
  `config.RecoveredDir` for File > Open, as goSSMS has it.
- **File > Open has no .plan file** (gossms's .sqlplan): the EXPLAIN
  viewer is P12.

## P9.8 session settings: what they leave out

- **An empty search_path cannot be typed**: the prompt refuses an empty
  value; `SET search_path = ''` in the editor does it, and the toolbar
  shows it after the run. No Reset to the role's default either (`RESET`
  in the editor).
- **A script's own SET is not pinned**: Reconnect and a database change
  set again only what was chosen on the toolbar.
- **The settings read after a run is one more round trip**, inside an open
  transaction too; a `statement_timeout` short enough to cancel
  `current_setting` there would fail the transaction.
- **Other settings** (`work_mem`, `role`, `timezone`, `application_name`)
  have no cell: SET in the editor.
- **Autocommit off is not saved** with the window or in Options: each tab
  starts with it on, as psql starts.

## P10.1 scripting: what it leaves out

- **Families without a tree node** (cast, operator, collation, text search
  objects, language, foreign server, user mapping) are scripted by pgmo but
  not in the table until Object Explorer lists them.
- **No ALTER for a foreign table, sequence, type or domain**: PostgreSQL's
  ALTERs there change one property each; the Properties sheets' Script
  Changes is that script.
- **Maintenance scripts are the plain forms**; options (FULL, FREEZE,
  CONCURRENTLY, VERBOSE) are typed in the editor, or chosen in the
  Maintenance cascade (P10.4). A foreign table offers no ANALYZE yet.
- **A foreign table's DML templates are checked as text only** in the live
  test: running them needs a wrapper with a handler.
- **Script To File proposes `schema.name.sql`** for a routine, as gossms
  does: two overloads propose one name, the second save asking to
  overwrite.

## P10.3 Generate Scripts: what it leaves out

- **pg_dump is found on PATH only**; a configured path is P13.1's, with
  pg_restore and pg_dumpall.
- **A service file entry holding a password beats the one typed** for
  pg_dump: libpq reads the service before the password file pgMS writes,
  where pgmo puts the typed field first. Passwords in a service file are
  rare and discouraged; not worked around.
- **Custom Properties do not reach pg_dump**: they are runtime parameters,
  which libpq refuses as connection keywords, and pg_dump sets the session
  it needs. A `role` set there is not assumed.
- **pg_dump scripts every kind**: a subset on Objects is refused with it
  rather than mapped onto `--schema`/`--table`, which select by name, not
  kind.
- **A partial script is not closed under its dependencies**: a table
  ticked without the types or sequences it uses names them as if present.
  The header says so; closing the set would be a pgmo feature.
- **No object-by-object picker** (SSMS's "Select specific database
  objects"): the Objects page picks kinds, which pgmo's `Kinds` filter
  takes as is.

## P10.4 Maintenance: what it leaves out

- **Not in the Details pane**: the cascade is Object Explorer's; a Details
  row's menu has Delete and friends only.
- **No schema scope** (REINDEX SCHEMA), no database-wide CLUSTER, no
  ANALYZE of a foreign table, no VERBOSE, PARALLEL, SKIP_LOCKED,
  INDEX_CLEANUP or TABLESPACE: a script (Script on the confirmation, then
  edit).
- **A partition's MAINTAIN grant is not read**: a partition listed under
  its parent carries its own owner but no ACL, so on 17+ a non-owner holding
  MAINTAIN on the partition alone sees its items greyed.
- **Cluster on This Index is offered on every index**: the server refuses
  one whose access method cannot cluster (hash, GIN, BRIN), with its own
  message; the node does not carry the method.
- **Modal**: a long VACUUM FULL holds the window until it finishes or is
  cancelled; a Background Task form (P10.3's) would free it.

## P11.1 activity collection: what it leaves out

- **The monitor's own transactions are not subtracted** (about three a
  second at the 2-second rate): pg_stat_database cannot tell them apart.
- **No per-relation I/O on 15**: `pg_statio_*` is per database; the
  cluster's I/O there is `pg_stat_database`'s and `pg_stat_bgwriter`'s
  blocks, with no extends, evictions or writebacks.
- **Latencies read 0 unless `track_io_timing` is on** (off on the lab
  clusters); the dashboards say so rather than draw 0 ms (P11.2).
- **`pgbench` is not installed** on the development machine
  (`pg_wrapper: pgbench was not found in /usr/lib/postgresql/18/bin`),
  though `testing.md` lists it; P11's 30-minute exit run needs it, or
  `cmd/amdemo/loadtest.sql` (P11.2), a psql load of short statements.

## P11.2 dashboards: what they leave out

- **No per-relation I/O view on 15** (`pg_statio_*`): it is per database,
  so a cluster-wide view needs a pool per database; the plan's "`pg_statio_*`
  on 15" is the cluster's blocks from `pg_stat_database` and
  `pg_stat_bgwriter` (P11.1) instead. Nor a per-process I/O panel from
  `SampleDetail.IOByProcess` on 16+, collected but not drawn.
- **A long statement's work shows when it ends**: a backend reports its
  counters to the cumulative statistics when it goes idle, so one CALL or
  statement running for minutes adds nothing to TPS, tuples or WAL until it
  finishes, then all at once. The waits (a gauge) show it working
  meanwhile. Found driving the first load script (one looping CALL); not
  said on screen.
- **Sample's database names are clipped** to the bar label width
  ("pgms_test_am12…"); the full name is not offered.
- **No tooltip on Sample**: its bars carry their values, so a click there
  pins nothing (gossms's pins its memory composition bar, which pgms has no
  counterpart of).

## P11.3 Processes and Blocking: what they leave out

- **No `pg_signal_autovacuum_worker` (18)**: an autovacuum worker has no
  role, so the gate offers its signals to a superuser alone; a holder of
  that predefined role may signal it on 18 but is withheld. pgmo does not
  probe the role.
- **The non-superuser gate is unit-tested, not driven**: the lab logins are
  superusers and a second login needs a password; the rule itself was
  probed with `SET ROLE` on pg15 and pg18.
- **No sorting or filtering** of the grids (gossms's have none either), no
  auto-refresh, and no "open the query in an editor".
- **The confirmation centres its lines** (tuikit's ConfirmDialog), as
  gossms's Kill Process prompt does.

## P11.4 Locks and Progress: what they leave out

- **No blocking view of locks**: the Locks grid lists, it does not pair a
  waiter with the lock it waits behind (Blocking has the tree by process).
  An `object` lock's `classid` is a number, not the catalog's name.
- **Naming opens a pool per database** with unnamed relations, kept until
  pgmo evicts it; those idle connections show on Processes with Idle
  Sessions on, as the monitor's own application name.
- **`internal/tui` flakes, found at P11.5**: about one full package run in
  fifteen fails `TestDbFolderDialogFromASchemaGroup` or
  `TestEmbeddedDrillFindsTheTreeFolder`. The first's `d.show` starts the
  dialog's async schema read (`new_sequence_dialog.go`) on a fake with no
  `pg_namespace` rule, and pgmotest fails the test when that read lands
  before it ends ("no rule answers query … pg_namespace"); the second is
  likely the same shape. A rule for the read (or waiting for it) fixes
  each; not done in P11.5.

## P11.5 Top Queries: what it leaves out

- **No interval view**: the counters are since the last reset; gossms's
  windows (5 m … 30 d) and its per-query history chart have no source
  without differencing two reads (P11.1's store could hold them).
- **Show Plan plans as pgMS's login** with the database's default
  `search_path`, not the original session's: an unqualified name the
  original resolved elsewhere fails or plans another relation.
- **pgMS's own reads are counted** among the statements (the setup read,
  Top, EXPLAIN): the extension cannot be told to skip a session.
- **No footer actions** for the panel, and no keyboard path to the toolbar
  but F5 (as gossms's Query Store panel).
- **An open panel is not re-pointed** by opening Top Queries again on the
  same database from the server (all) or the node (one): it is raised with
  its own Database choice.

## P11.6 Server Log viewer: what it leaves out

- **The non-superuser paths are unit-tested, not driven** (pg_monitor's
  listing, the current files alone, Rotate withheld): the lab logins are
  superusers (§ P11.3).
- **A file is parsed with today's `log_line_prefix`**: an older stderr
  file written under another prefix parses as unformatted lines. csvlog
  and jsonlog are unaffected.
- **Follow keeps every entry**: a server logging heavily for hours grows
  the grid without bound until Refresh.
- **No severity selector**: the Filter matches text ("ERROR"), not a
  severity and above.
- **No Object Explorer nodes for log files**, and no footer action.

## P12.1 EXPLAIN plan model: what it leaves out

- **A CTE read by several CTE Scans** is charged in full to the first;
  the others keep the share of its work they pulled.
- **An InitPlan used by several nodes** is charged to the first in
  preorder, which may not be where it ran first.
- **A row estimate under a Limit** (or any parent that stops reading)
  reads as an overestimate: the node was not run to the end.
- **A Gather that never ran** gives its input one process.
- **psql's aligned output** ("QUERY PLAN" header, "+" continuations) is not
  a plan document: saving needs `-At` or `\o` of unaligned output.

## P12.2 EXPLAIN plan viewer: what it leaves out

- **An analyzed plan is not driven in the binary**: the only way in is
  Top Queries' Show Plan, which explains without ANALYZE, until P12.3's
  Query menu (and P12.4's File > Open). Analyzed plans are covered by the
  unit tests over the corpus (times, buffers, warnings, text).
- **The Text tab guesses two things** the JSON does not hold: a trigger's
  relation is named only when the triggers are on several tables (the
  server also names it for one fired on a table the statement did not
  modify), and "Inner Unique" is written only on a VERBOSE plan.
- **A large Seq Scan on an estimated plan** is judged by the rows the
  planner expects it to return: a filter that removes most of a large
  table hides it.
- **A Hash whose batches grew** ("Batches: 4 (originally 1)") is checked
  against explain.c and a unit test, not a live plan: the live cases did
  not make one.
- **The statement bar's text** is auto_explain's Query Text; EXPLAIN's own
  plan of several statements (a rule's rewrite) shows none.
- **No Expand, Save, Compare or plan context menu** yet (P12.3, P12.4).

## gokit: two copies until gossms switches

gokit (D11) was extracted from gossms `765e0891e2a3`; gossms still has its own
`fileutil`, `textenc`, `textutil`, `export` and JSON/XML `format`. The author
deferred gossms's switch (2026-12-02; `PLAN.md` § gossms switch to gokit,
G1–G5). Until it happens, a fix in any of them has to land in both places.
gokit also has no commits or tags yet, which the switch needs first.
