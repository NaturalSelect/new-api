#!/usr/bin/env bash
set -euo pipefail

migrate=$(dirname "$0")/migrate.sh
sandbox=$(mktemp -d)
export PGDATAOLD=$sandbox/old PGDATA=$sandbox/new/pgdata
export POSTGRES_USER=root POSTGRES_DB=new-api POSTGRES_PASSWORD=test LC_ALL=C
export PGHOST=$sandbox PGUSER=$POSTGRES_USER
mkdir "$sandbox/new"

cleanup() {
    if [[ -e $PGDATAOLD/postmaster.pid ]]; then "$PGBINOLD/pg_ctl" -D "$PGDATAOLD" -w stop; fi
    if [[ -e $PGDATA/postmaster.pid ]]; then "$PGBINNEW/pg_ctl" -D "$PGDATA" -w stop; fi
    rm -rf -- "$sandbox"
}
trap cleanup EXIT

expect_failure() {
    if timeout 10 bash "$migrate" > "$sandbox/output" 2>&1 || ! grep -Fq "$1" "$sandbox/output"; then
        cat "$sandbox/output" >&2
        exit 1
    fi
}

start() {
    "$1/pg_ctl" -D "$2" -l "$sandbox/postgres.log" -o "-c listen_addresses='' -k $sandbox" -w start
}

fingerprint() {
    find "$1" -type f -exec sha256sum {} + | sort | sha256sum
}

expect_failure 'Expected a PostgreSQL 15 cluster'
"$PGBINOLD/initdb" -D "$PGDATAOLD" -U "$PGUSER" -E UTF8 --data-checksums --auth-local=trust --auth-host=scram-sha-256
start "$PGBINOLD" "$PGDATAOLD"
"$PGBINOLD/createdb" "$POSTGRES_DB"
"$PGBINOLD/psql" -X -v ON_ERROR_STOP=1 -d "$POSTGRES_DB" <<'SQL'
CREATE ROLE auditor;
CREATE TABLE sample (id serial PRIMARY KEY, note text);
INSERT INTO sample (note) VALUES ('first'), ('second');
GRANT SELECT ON sample TO auditor;
SQL
expect_failure 'Stop new-api and postgres'
"$PGBINOLD/pg_ctl" -D "$PGDATAOLD" -w stop
before=$(fingerprint "$PGDATAOLD")
(
    exec 8<"$sandbox/new"
    flock -n 8
    expect_failure 'another migration is running'
)
mkdir "$PGDATA"
expect_failure 'Refusing to overwrite'
rmdir "$PGDATA"
POSTGRES_DB=missing expect_failure 'does not exist'
[[ -z $(ls -A "$sandbox/new") ]]

timeout 45 bash "$migrate"
[[ $(fingerprint "$PGDATAOLD") == "$before" ]]
[[ $(<"$PGDATA/PG_VERSION") == 17 ]]
cmp "$PGDATAOLD/pg_hba.conf" "$PGDATA/pg_hba.conf"
start "$PGBINNEW" "$PGDATA"
result=$("$PGBINNEW/psql" -XAtq -v ON_ERROR_STOP=1 -d "$POSTGRES_DB" <<'SQL'
SHOW data_checksums;
SET ROLE auditor;
SELECT note FROM sample ORDER BY id;
RESET ROLE;
INSERT INTO sample DEFAULT VALUES RETURNING id;
SQL
)
[[ $result == $'on\nfirst\nsecond\n3' ]]
"$PGBINNEW/pg_ctl" -D "$PGDATA" -w stop
after=$(fingerprint "$PGDATA")
timeout 5 bash "$migrate"
[[ $(fingerprint "$PGDATA") == "$after" ]]
echo 'PostgreSQL migration tests passed.'
