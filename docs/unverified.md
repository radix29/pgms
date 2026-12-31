# Unverified

Built, but not run against a live system that could prove it. Not known to be
broken. Delete an item once verified; a bug it finds goes to `open-threads.md`.

## Environment

What the lab has and lacks, beyond `testing.md` (the source of truth, the
author's to update: it omits pg_stat_statements, pg_cron and logical
replication, and says there is no TLS). All clusters:

- `shared_preload_libraries = 'pg_stat_statements,pg_cron'`, `wal_level =
  logical`, `cron.database_name = 'radu'`, `cron.use_background_workers = on`;
  both extensions in `radu`.
- pg_cron jobs fail with "connection failed" (no SCRAM password): tests must
  unschedule them and delete their `cron.job_run_details` rows.
- No publication, subscription, slot or standby; tests create their own. Standby
  views are never read live.
- TLS is on with no CA known to the client: `verify-full` is untestable.
- No `pgaudit`, `pg_hint_plan`, `pg_partman`; contrib is there.

## Not driven live

- Health Report checks the lab cannot raise (fakes only): `trust` and unreadable
  `pg_hba.conf` lines, prepared transactions, lost or lagging slots, multixact
  age, a standby.
- pg_cron change/disable as a non-superuser with EXECUTE on `cron.alter_job`.
- Replication dashboard note without `pg_read_all_stats`.
- New Tablespace past the server's refusal; New dialogs on relations other than
  Index and Policy on pg15.
- Query window plans in the TUI on pg15–17; a grown Hash in a live plan.
- Latency charts after an outlier leaves.
- The macOS desktop file picker.
- On Windows: a real backup or restore (no client tools there), Entra, the SSH
  tunnel, the Picture Viewer.
- DML templates on foreign tables: checked as text only.

## Entra sign-in

Offline tests pass; Browser is live-tested on Azure and MSIT Fabric. Keyboard,
reverse focus, Escape and resize are driven in tmux for both methods.

- T028: Device Code with read-only SQL on Azure and Fabric. Fabric refused it by
  device policy (`530033`): do not bypass Conditional Access or count Browser
  success.

## Release

- Check for Updates against the live release.
- Installing through APT and real Homebrew, and detecting each.
- The Store (`AppxManifest.xml`) check.
- The Linux `.sql` association: checked with `gio mime` only, usually invisible
  under Linuxbrew (`XDG_DATA_DIRS`).
