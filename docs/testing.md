# Test PostgreSQL clusters: connectivity

Five lab clusters on two hosts. No passwords are stored in this repo.

| Target | Host | IP | Port | Version |
|---|---|---|---|---|
| `pg19` | ubusql1 | 192.168.178.97 | 5419 | PostgreSQL 19 |
| `pg18` | ubusql1 | 192.168.178.97 | 5418 | PostgreSQL 18 |
| `pg17` | ubusql1 | 192.168.178.97 | 5417 | PostgreSQL 17 |
| `pg16` | ubusql2 | 192.168.178.98 | 5416 | PostgreSQL 16 |
| `pg15` | ubusql2 | 192.168.178.98 | 5415 | PostgreSQL 15 |

Port = 5400 + major version. Role `radu` (superuser), database `radu`. The `postgres` role also exists. `pg_hba.conf` allows 192.168.178.0/24 with scram-sha-256.

## Method 1: TCP with service names (local tools)

Credentials live outside the repo, both files mode 600:

- `~/.pg_service.conf`: services `pg19`, `pg18`, `pg17`, `pg16`, `pg15` (host, port, user `radu`, dbname `radu`).
- `~/.pgpass`: the `radu` password for each host:port.

```bash
psql service=pg18 -c 'select version()'
pgcli service=pg17
PGSERVICE=pg16 pg_activity
pg_dump service=pg15 -s > schema.sql
pgbench service=pg18 -i
```

Tools that take URLs (no password in the URL; libpq reads `~/.pgpass`):

```bash
goose -dir migrations postgres "postgres://radu@ubusql1:5418/radu?sslmode=disable" up
migrate -path migrations -database "postgres://radu@ubusql2:5416/radu?sslmode=disable" up
```
`sslmode=disable` assumes the lab clusters have no TLS configured. Change it if that is wrong.

## Method 2: SSH + peer auth (no password at all)

SSH key `~/.ssh/id_ed25519_pglab` is installed on both hosts (`Host ubusql1 ubusql2` in `~/.ssh/config`). `bin/pgx` runs `psql` on the host over SSH as `radu` via the local socket:

```bash
bin/pgx pg18 -c 'select version()'
echo 'select 1' | bin/pgx pg15 -At
bin/pgx pg17 -d otherdb -f - < script.sql
```
Default database is `radu`. Use this when TCP or the password files are unavailable.

## Private Kerberos and `pgaudit` lab

Neither is on the clusters above. `~/.local/pglab-krb/lab.sh` runs its own, with
no root: PostgreSQL 18 with `pgaudit` on 127.0.0.1:5518 (`gss` over TCP, trust on
the socket in `run/`) and a Kerberos server (realm `PGLAB.TEST`, principals
`alice` and `bob`; keys are random, in `run/*.keytab`). `alice` is a superuser.

```bash
L=~/.local/pglab-krb
$L/lab.sh start          # stop, psql [args]
$L/lab.sh kinit alice    # a ticket in run/ccache
export KRB5_CONFIG=$L/run/krb5.conf KRB5CCNAME=$L/run/ccache
cd ~/go/pgmo && go test -tags livedb ./gssapi -run Live -livedb 'host=localhost port=5518 user=alice dbname=postgres'
```

## Health check

```bash
for s in pg19 pg18 pg17 pg16 pg15; do PGSERVICE=$s pg_isready; done
```

## Installed tooling

- Client (apt): `psql`, `pg_dump`, `pg_restore`, `pgbench`, `pg_isready` (v18), `pgcli`, `pspg`, `pgbadger`.
- pipx: `sqlfluff`, `pg_activity`.
- Go (`~/go/bin`): `goose`, `migrate` (golang-migrate, postgres driver), `sqlc`.

## Notes

- `hypopg` 1.4.6 is created in the `radu` database of all five clusters.
- This is a lab. The password is the lab convention; do not reuse it elsewhere.
- Use throwaway schemas or databases for experiments and drop them afterwards.
