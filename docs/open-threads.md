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

## P7.2.4 leftovers: what the copied code waits for

Copied from gossms `765e0891e2a3` ahead of its callers:

- `emergency_save.go` saves any panel implementing `recoverablePanel`
  (`Dirty`, `Text`); P9's query panel must implement it, or nothing is saved.
- Not ported, no PostgreSQL counterpart: gossms's `tracked.go` (Query Store
  tracked queries), the auth-method table, Extended Events settings, the
  `SQLFormatStyle` setting (pgms has one SQL style), and the legacy
  password and `encrypt` formats (`docs/decisions.md` § Saved connections).

## P7.4 frame: what each later phase adds to it

The frame (`PLAN.md` P7.4) carries gossms's mechanisms but only the menu
items, keys and help lines whose action exists. Each of these lands with its
action, in gossms's position, its key added to `helpLines` in the same change
(`TestHelpListsEveryMenuShortcut`):

- **P8 Object Explorer**: the tree in `object_explorer.go` (TreeModel,
  loaders, context menus, Group by Schema title button, Alt+G, View >
  Refresh/F5), Options' icon style taking effect (gossms's `apply` rebuilds
  the explorer), the Object Explorer Details panel (then Ctrl+0 is it), the
  node drag into the editor (`App.drag`, `drawDragGhost`).
- **P9 Query panel**: Ctrl+N/O/S, File > Open/Save/Save As/Export, the Query
  menu, Edit's editor items, Find/Replace (Ctrl+F, F3), Alt+Z, Alt+Shift+F,
  F5 execute; the Ctrl+Tab cycle's middle stop (results); the toolbar's
  buttons; `requestQuit`'s and `requestClosePanel`'s save and
  open-transaction prompts; `activeClipboardTarget`'s query-panel arms;
  Options' indent pushed into open query editors; the status bar's
  "N servers connected" / "N tasks running" suffixes.
- **Later**: Tools > Activity Monitor (P11), Background Tasks and the
  `loop.Tasks` registry (first long-running task), Help > Check for Updates
  (P15).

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

## P7.6 capability probe: what P8 wires up

`internal/db` probes and caches (`PLAN.md` P7.6); nothing reads it yet.

- A server-node Refresh calls `ClearCapabilityCache` and, off the UI
  goroutine, `ProbeCapabilities(sc.Server.Context())`, as gossms's does.
- Selecting a node primes `DatabasePrivileges` off the UI goroutine so menu
  `Enabled` predicates can read `CachedDatabasePrivileges`.
- `gate` (ARCHITECTURE.md § Package map) reads `Capabilities().Probed()`
  and `known` before withholding anything (`docs/db-rules.md`).
- A database created through pgMS is unknown — offered — until that
  Refresh: `DatabasePrivileges` does not re-probe for a name it did not see.

## gokit: two copies until gossms switches

gokit (D11) was extracted from gossms `765e0891e2a3`; gossms still has its own
`fileutil`, `textenc`, `textutil`, `export` and JSON/XML `format`. The author
deferred gossms's switch (2026-12-02; `PLAN.md` § gossms switch to gokit,
G1–G5). Until it happens, a fix in any of them has to land in both places.
gokit also has no commits or tags yet, which the switch needs first.
