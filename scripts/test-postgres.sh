#!/usr/bin/env bash
# Run the backend and HA suites on a private, disposable PostgreSQL cluster.
set -euo pipefail
cd "$(dirname "$0")/.."
if [[ -z ${PGBIN:-} ]]; then
    if command -v pg_ctl >/dev/null; then
        PGBIN=$(dirname "$(command -v pg_ctl)")
    elif command -v pg_config >/dev/null; then
        PGBIN=$(pg_config --bindir)
    fi
fi
for tool in initdb pg_ctl createdb; do
    [[ -x ${PGBIN:-}/$tool ]] || { echo "Set PGBIN to the PostgreSQL server bin directory" >&2; exit 1; }
done
# libpq and pgx can inherit connection settings even with an explicit DSN.
bin=$PGBIN
for key in ${!PG@} ${!AGEUI_TEST_@}; do unset "$key"; done
work=$(mktemp -d /tmp/ageui-pg.XXXXXXXX)
cleanup() {
    if [[ -f $work/data/postmaster.pid ]]; then
        "$bin/pg_ctl" -D "$work/data" -m fast -w stop >/dev/null || return 1
    fi
    rm -rf -- "$work"
}
trap cleanup EXIT
trap 'exit 130' INT TERM
"$bin/initdb" -D "$work/data" --no-locale -E UTF8 -U postgres --auth-local=trust --auth-host=reject >/dev/null
"$bin/pg_ctl" -D "$work/data" -o "-h '' -k $work" -l "$work/server.log" -w start >/dev/null ||
    { tail "$work/server.log" >&2; exit 1; }
for db in general history ha integration; do
    "$bin/createdb" -h "$work" -U postgres "$db"
done
dsn="host=$work user=postgres sslmode=disable"
export AGEUI_TEST_POSTGRES_DSN="$dsn dbname=general"
export AGEUI_TEST_HISTORY_POSTGRES_DSN="$dsn dbname=history"
export AGEUI_TEST_HA_DSN="$dsn dbname=ha"
if [[ ${1:-} == --bench-admin-card ]]; then
    "${GO:-go}" test -run '^$' -bench '^BenchmarkAdminCard$' -benchtime=5x -count=1 ./backend
    exit 0
fi
flags=()
if [[ ${AGEUI_CHECK_LOG:-} == 1 ]]; then flags+=(-v); fi
"${GO:-go}" test "${flags[@]}" -count=1 ./backend
export AGEUI_TEST_HA_DSN="$dsn dbname=integration"
"${GO:-go}" test -count=1 -tags=integration -v ./tests -run '^TestPostgresHA$' | tee "$work/ha.log"
grep -q '^--- PASS: TestPostgresHA ' "$work/ha.log"
