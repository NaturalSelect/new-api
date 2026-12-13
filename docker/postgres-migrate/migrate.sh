#!/usr/bin/env bash
set -euo pipefail
umask 077

fail() {
    echo "$*" >&2
    exit 1
}

volume=$(dirname "${PGDATA:?}")
if (( EUID == 0 )); then
    chown postgres:postgres "$volume"
    exec gosu postgres bash "$0"
fi

if [[ -s $PGDATA/PG_VERSION && $(<"$PGDATA/PG_VERSION") == 17 ]]; then
    echo 'PostgreSQL 17 is already initialized. Nothing to migrate.'
    exit 0
fi
exec 9<"$volume"
flock -n 9 || fail 'PostgreSQL or another migration is running. Stop new-api and postgres first.'
[[ ! -e $PGDATA ]] || fail 'Refusing to overwrite an existing target directory.'
[[ -f $PGDATAOLD/PG_VERSION && $(<"$PGDATAOLD/PG_VERSION") == 15 ]] || fail 'Expected a PostgreSQL 15 cluster in pg_data.'
[[ ! -e $PGDATAOLD/postmaster.pid ]] || fail 'Stop new-api and postgres before migrating.'
[[ -z $(find "$PGDATAOLD" -type l -print -quit) ]] || fail 'External tablespaces and symlinks require manual migration.'
control=$(LC_ALL=C "$PGBINOLD/pg_controldata" "$PGDATAOLD")
grep -Eq '^Database cluster state: +shut down$' <<<"$control" || fail 'PostgreSQL 15 must be shut down cleanly.'

work=$(mktemp -d "$volume/.upgrade.XXXXXX")
target=$(mktemp -d "$volume/.pgdata.XXXXXX")
cleanup() {
    if [[ -e $work/15/postmaster.pid ]]; then
        "$PGBINOLD/pg_ctl" -D "$work/15" -m fast -w stop || return 1
    fi
    if [[ -e $target/postmaster.pid ]]; then
        "$PGBINNEW/pg_ctl" -D "$target" -m fast -w stop || return 1
    fi
    rm -rf -- "$work" "$target"
}
trap cleanup EXIT
trap 'exit 1' INT TERM
cd "$work"

# NOTE: Only the disposable copy participates in pg_upgrade --link. The original volume is read-only.
required=$(du -sk "$PGDATAOLD" | cut -f1)
touch probe
if ln probe "$target/probe" 2>/dev/null; then
    mode=--link
    rm "$target/probe"
else
    mode=--copy
    required=$((required * 2))
fi
available=$(df -Pk "$volume" | awk 'NR == 2 {print $4}')
(( available > required + 262144 )) || fail "Insufficient space on pg_data_17 for $mode: need at least $((required / 1024 + 256)) MiB."
echo "Preparing PostgreSQL 15 snapshot for pg_upgrade $mode..."
cp -a "$PGDATAOLD" 15
export PGPASSWORD=$POSTGRES_PASSWORD

start_cluster() {
    "$1/pg_ctl" -D "$2" -l "$work/postgres.log" -w -o "-c listen_addresses='' -c unix_socket_directories='$work'" start || {
        tail -n 30 "$work/postgres.log" >&2
        fail 'Temporary PostgreSQL server failed to start.'
    }
}

query() {
    "$PGBINNEW/psql" -XAtw -v ON_ERROR_STOP=1 -h "$work" -U "$POSTGRES_USER" -d "$POSTGRES_DB" "$@"
}

inventory() {
    query <<'SQL'
SELECT datname FROM pg_database ORDER BY datname COLLATE "C";
SELECT format('SELECT %L, count(*) FROM ONLY %I.%I', nspname || '.' || relname, nspname, relname)
FROM pg_class JOIN pg_namespace ON pg_namespace.oid = relnamespace
WHERE relkind = 'r' AND nspname NOT IN ('pg_catalog', 'information_schema') AND nspname !~ '^pg_toast'
ORDER BY nspname COLLATE "C", relname COLLATE "C"
\gexec
SQL
}

start_cluster "$PGBINOLD" 15
inventory > before
settings=$(query -c "SELECT pg_encoding_to_char(encoding), datcollate, datctype, current_setting('data_checksums') FROM pg_database WHERE datname = 'template0'")
IFS='|' read -r encoding collate ctype checksums <<<"$settings"
"$PGBINOLD/pg_ctl" -D 15 -w stop

init=(--encoding="$encoding" --lc-collate="$collate" --lc-ctype="$ctype" --auth-local=trust --auth-host=scram-sha-256)
if [[ $checksums == on ]]; then init+=(--data-checksums); fi
"$PGBINNEW/initdb" -D "$target" -U "$POSTGRES_USER" "${init[@]}"
"$PGBINNEW/pg_upgrade" "$mode" -U "$POSTGRES_USER" -d "$work/15" -D "$target" || {
    tail -n 20 "$target"/pg_upgrade_output.d/*/log/pg_upgrade_{internal,server}.log >&2
    fail 'PostgreSQL upgrade failed. The original pg_data volume is unchanged.'
}
cp 15/{postgresql.conf,postgresql.auto.conf,pg_hba.conf,pg_ident.conf} "$target/"
start_cluster "$PGBINNEW" "$target"
inventory > after
cmp before after || fail 'Database names or application table row counts changed during migration.'
"$PGBINNEW/vacuumdb" -w -h "$work" -U "$POSTGRES_USER" --all --analyze-in-stages
"$PGBINNEW/pg_ctl" -D "$target" -w stop

# NOTE: A single rename on the destination volume publishes only a verified, stopped cluster.
mv -T "$target" "$PGDATA"
echo 'PostgreSQL 17 is ready. The original pg_data volume is unchanged.'
