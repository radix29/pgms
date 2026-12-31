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
- No `pgaudit` or Kerberos (`testing.md` § Private Kerberos and `pgaudit` lab has
  both, on 18 alone), `pg_hint_plan`, `pg_partman`; contrib is there.

## Not driven live

- Health Report checks the lab cannot raise (fakes only): `trust` and unreadable
  `pg_hba.conf` lines, prepared transactions, lost or lagging slots, multixact
  age, a standby.
- pg_cron change/disable as a non-superuser with EXECUTE on `cron.alter_job`.
- Replication dashboard note without `pg_read_all_stats`.
- New Tablespace past the server's refusal; New dialogs on relations other than
  Index and Policy on pg15.
- Creating and refreshing a subscription as a non-superuser with
  pg_create_subscription; a slot created on a publisher in another cluster.
- Query window plans in the TUI on pg15–17; a grown Hash in a live plan.
- Latency charts after an outlier leaves.
- The macOS desktop file picker.
- On Windows: a real backup or restore (no client tools there), Entra, the SSH
  tunnel, the Picture Viewer.
- DML templates on foreign tables: checked as text only.

## GSSAPI sign-in

- SSPI on a Windows machine in a domain: the lab's is in none, where it reports
  no credentials.
- Active Directory, a realm found through DNS, a referral to another realm, and
  a host that is a DNS alias.
- Through an SSH tunnel; on macOS.

## Managed services

No cloud account in the lab: tokens and roles were checked offline and on a
private cluster with the roles RDS documents.

- AWS IAM on RDS and Aurora, with SSO and an assumed role; Google IAM on Cloud
  SQL, with a person's and a service account's credentials.
- The layout and the administrator's offered actions on RDS, Azure, Cloud SQL and
  AlloyDB; the roles and databases each really has.
- `pg_dump` with an IAM token.
- Whether Compute Engine's metadata server limits a token to the scope asked for:
  its answer names no scope, so `googleToken` sends it unchecked.

## Entra sign-in

Offline tests pass; Browser is live-tested on Azure and MSIT Fabric. Keyboard,
reverse focus, Escape and resize are driven in tmux for both methods.

- T028: Device Code with read-only SQL on Azure and Fabric. Fabric refused it by
  device policy (`530033`): do not bypass Conditional Access or count Browser
  success.

## Release

- Homebrew on macOS, and both channels on arm64 (APT and Linuxbrew are checked
  on amd64).
- An upgrade from one release to the next through APT or Homebrew: only v0.1.0
  exists.
- The Store (`AppxManifest.xml`) check.
