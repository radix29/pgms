-- Activity Monitor load generator.
--
-- Puts enough work through a PostgreSQL cluster to make every panel of the
-- Activity Monitor's History and Sample dashboards move: commits and
-- rollbacks, tuples returned, fetched and written, buffer hits and reads,
-- temporary files (a sort past work_mem), WAL, buffers written, and Lock and
-- CPU waits.
--
-- pgbench does the same and better where it is installed; this needs only
-- psql. Run it in a throwaway database, from one or more sessions, and watch
-- the dashboards:
--
--   createdb pgms_test_load
--   psql service=pg18 -d pgms_test_load -v rounds=3000 -f cmd/amdemo/loadtest.sql
--   dropdb pgms_test_load
--
-- One session fills every panel but the Lock waits: a lock wait needs
-- somebody to wait on. Run two copies at once for that (they queue on one
-- advisory lock held for a few milliseconds each round).
--
-- Each round is its own statement (\gexec), not one long procedure: a
-- backend reports its statistics when it goes idle, so a single CALL looping
-- for minutes shows in pg_stat_database and pg_stat_wal only when it ends.
--
-- The table is created if missing and left behind, so repeated runs find
-- data to read; dropping the database removes it.

\if :{?rounds}
\else
\set rounds 1000
\endif

\set ON_ERROR_STOP on

-- Small enough that the sort below spills to a temporary file.
SET work_mem = '64kB';

-- One copy sets up at a time: concurrent CREATE OR REPLACE of one
-- function fails with "tuple concurrently updated".
SELECT pg_advisory_lock(20261209) \gset

CREATE TABLE IF NOT EXISTS am_load (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    k  integer NOT NULL,
    v  text NOT NULL
);
CREATE INDEX IF NOT EXISTS am_load_k ON am_load (k);

-- One round of work, n its number.
CREATE OR REPLACE FUNCTION am_load_round(n integer) RETURNS void
LANGUAGE plpgsql AS $$
BEGIN
    -- Written tuples and WAL.
    INSERT INTO am_load (k, v)
    SELECT (random() * 10000)::integer, md5(g::text || n)
    FROM generate_series(1, 200) AS g;
    UPDATE am_load SET v = md5(v) WHERE k = n % 10000;
    DELETE FROM am_load
    WHERE id < (SELECT max(id) - 200000 FROM am_load) AND k = n % 10000;
    -- Fetched tuples: index scans.
    PERFORM count(*) FROM am_load WHERE k BETWEEN n % 10000 AND n % 10000 + 20;
    -- Every twentieth round a sort past work_mem: returned tuples and a
    -- temporary file.
    IF n % 20 = 0 THEN
        PERFORM count(*) FROM (SELECT v FROM am_load ORDER BY v LIMIT 50000) AS s;
    END IF;
    -- A short critical section another copy waits on: Lock waits. Held to
    -- the end of the round's transaction.
    PERFORM pg_advisory_xact_lock(20261210);
    PERFORM pg_sleep(0.002);
END
$$;

SELECT pg_advisory_unlock(20261209) \gset

-- Every seventh round rolls back instead of committing.
\o /dev/null
SELECT CASE WHEN g % 7 = 0
            THEN format('BEGIN; SELECT am_load_round(%s); ROLLBACK', g)
            ELSE format('SELECT am_load_round(%s)', g)
       END
FROM generate_series(1, :rounds) AS g \gexec
