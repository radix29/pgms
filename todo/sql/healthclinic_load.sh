#!/usr/bin/env bash
# Load generator for pgMS's Activity Monitor on the HealthClinic database
# (healthclinic_database.sql + healthclinic_sample_data.sql).
#
#   todo/sql/healthclinic_load.sh [seconds]          default 300; Ctrl+C stops
#   PGSERVICE=pg18 DB=other WORKERS=8 todo/sql/healthclinic_load.sh 60
#
# Writes go to dbo.loadgen_scratch only, in rows with grp >= 1000000, which
# are deleted on exit. Every statement is short except the deliberate ones.
set -u
CONN="service=${PGSERVICE:-pg19} dbname=${DB:-healthclinic}"   # dbname here beats the service file's
DURATION=${1:-300}
WORKERS=${WORKERS:-6}

sql() { psql -X -q -v ON_ERROR_STOP=1 -d "$CONN" "$@"; }

sql <<'SQL' || exit 1
INSERT INTO dbo.loadgen_scratch (grp, val)
SELECT 1000000 + g % 100, g FROM generate_series(1, 20000) g;
-- One row each for the blocker (1000100) and the deadlock pair; never deleted.
INSERT INTO dbo.loadgen_scratch (grp, val) VALUES (1000100, 0), (1000101, 0), (1000102, 0);
SQL

cleanup() {
    trap - EXIT INT TERM
    kill $(jobs -p) 2>/dev/null
    wait 2>/dev/null
    # Backends of killed clients may still hold locks for a moment.
    sql -c "SELECT pg_terminate_backend(pid, 5000) FROM pg_stat_activity
            WHERE application_name LIKE 'hcload%' AND pid <> pg_backend_pid()" >/dev/null 2>&1
    sql -c "DELETE FROM dbo.loadgen_scratch WHERE grp >= 1000000" \
        -c "VACUUM ANALYZE dbo.loadgen_scratch"
    echo "load stopped, scratch rows removed"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

# start <name> <generator>: one psql session fed forever, cut off at DURATION.
# Errors (deadlocks) are expected, so no ON_ERROR_STOP here.
start() {
    PGAPPNAME="hcload $1" timeout "$DURATION" \
        psql -X -q -o /dev/null -d "$CONN" -f <($2 2>/dev/null) 2>/dev/null &
}

# OLTP: joins, view reads, inserts, updates, deletes, a rollback now and then.
oltp() {
    while :; do
        cat <<'SQL' || return
SELECT * FROM dbo.vw_patient_history
 WHERE patient_id = (SELECT 1 + (random() * max(patient_id))::int FROM dbo.patients);
SELECT * FROM dbo.vw_upcoming_appointments ORDER BY scheduled_at LIMIT 50;
SELECT count(*), sum(amount) FROM dbo.vw_unpaid_invoices;
INSERT INTO dbo.loadgen_scratch (grp, val)
 SELECT 1000000 + (random() * 99)::int, g FROM generate_series(1, 100) g;
UPDATE dbo.loadgen_scratch SET val = val + 1, ts = LOCALTIMESTAMP
 WHERE grp = 1000000 + (random() * 99)::int;
DELETE FROM dbo.loadgen_scratch WHERE id IN
 (SELECT id FROM dbo.loadgen_scratch WHERE grp BETWEEN 1000000 AND 1000099 ORDER BY id LIMIT 100 FOR UPDATE SKIP LOCKED);
BEGIN;
UPDATE dbo.loadgen_scratch SET val = 0 WHERE grp = 1000000 + (random() * 99)::int;
ROLLBACK;
SELECT pg_sleep(0.05);
SQL
    done
}

# Reports: CPU, buffer reads and temporary files.
report() {
    echo "SET work_mem = '64kB';"
    while :; do
        cat <<'SQL' || return
SELECT payload, count(*) FROM dbo.loadgen_scratch GROUP BY payload, id ORDER BY id DESC LIMIT 10;
SELECT d.last_name, count(*), sum(i.amount)
  FROM dbo.invoices i JOIN dbo.appointments a USING (appointment_id)
  JOIN dbo.doctors d USING (doctor_id) GROUP BY d.last_name ORDER BY 3 DESC;
SELECT count(*) FROM generate_series(1, 3000000) g WHERE md5(g::text) LIKE 'ab%';
SELECT pg_sleep(1);
SQL
    done
}

# Holds row locks while idle in transaction for 10 s.
blocker() {
    while :; do
        cat <<'SQL' || return
BEGIN;
UPDATE dbo.loadgen_scratch SET val = val WHERE grp = 1000100;
\! sleep 10
ROLLBACK;
\! sleep 5
SQL
    done
}

# Queues behind the blocker: Lock waits and blocking chains.
waiter() {
    while :; do
        cat <<'SQL' || return
UPDATE dbo.loadgen_scratch SET val = val + 1 WHERE grp = 1000100;
SELECT pg_sleep(1);
SQL
    done
}

# Two of these lock the same two groups in opposite order: deadlocks.
deadlock() {
    while :; do
        cat <<SQL || return
BEGIN;
UPDATE dbo.loadgen_scratch SET val = val WHERE grp = $1;
SELECT pg_sleep(0.5);
UPDATE dbo.loadgen_scratch SET val = val WHERE grp = $2;
COMMIT;
SELECT pg_sleep(8);
SQL
    done
}
deadlock_a() { deadlock 1000101 1000102; }
deadlock_b() { deadlock 1000102 1000101; }

for ((w = 1; w <= WORKERS; w++)); do start "oltp $w" oltp; done
start report report
start blocker blocker
start waiter1 waiter
start waiter2 waiter
start deadlock_a deadlock_a
start deadlock_b deadlock_b

echo "load running on $CONN for ${DURATION}s; Ctrl+C to stop"
wait
