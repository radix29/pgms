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

- `cmd/pgms` (P7.3) must call `App.EmergencySave` from its recover after the
  terminal is restored, and relay SIGHUP/SIGTERM to `App.SaveOnSignal`, as
  gossms's `cmd/gossms/main.go` does; until then neither runs.
- `App` (`internal/tui/app.go`) is only the wake queue, status text, panel
  stack and `quit`; P7.4 adds the frame, `requestQuit`, the status-history
  dialog `setStatus` should feed, and `wakeEventLoop`/`animateUntil`.
- `emergency_save.go` saves any panel implementing `recoverablePanel`
  (`Dirty`, `Text`); P9's query panel must implement it, or nothing is saved.
- `TestIndentWidthDefaultsAgree` (config's indent bounds vs the editor's)
  comes with the first `internal/tui` code that imports the editor.
- libpq file lookups (D7: `.pg_service.conf`, `.pgpass`), which
  `ARCHITECTURE.md` places in `internal/config`, are P7.5's.
- Not ported, no PostgreSQL counterpart: gossms's `tracked.go` (Query Store
  tracked queries), the auth-method table, Extended Events settings, the
  `SQLFormatStyle` setting (pgms has one SQL style), and the legacy
  password and `encrypt` formats (`docs/decisions.md` § Saved connections).

## gokit: two copies until gossms switches

gokit (D11) was extracted from gossms `765e0891e2a3`; gossms still has its own
`fileutil`, `textenc`, `textutil`, `export` and JSON/XML `format`. The author
deferred gossms's switch (2026-12-02; `PLAN.md` § gossms switch to gokit,
G1–G5). Until it happens, a fix in any of them has to land in both places.
gokit also has no commits or tags yet, which the switch needs first.
