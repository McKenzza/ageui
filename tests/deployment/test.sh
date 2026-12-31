#!/usr/bin/env bash
# Separate, disposable Grid Engine, application and browser processes.
set -euo pipefail
cd "$(dirname "$0")/../.."
mode=${1:-compose}
[[ $mode == compose || $mode == kind ]] || exit 2
mkdir -p bin
LAB=$(mktemp -d "$PWD/bin/lab.XXXXXXXXXX")
export LAB
LAB_UID=$(id -u)
export LAB_UID
name="ageui-lab-${LAB##*.}"
name=${name,,}
export LAB_IMAGE="$name:current" LAB_TOOLS=${LAB_TOOLS:-"$name-tools"}
TEST_PASSWORD=$(openssl rand -hex 18)
LEASE_PASSWORD=$(openssl rand -hex 18)
export TEST_PASSWORD LEASE_PASSWORD
export LEASE_DSN="host=database user=collector dbname=postgres password=$LEASE_PASSWORD sslmode=disable connect_timeout=2"
export TEST_DSN="host=database user=tester dbname=postgres password=$TEST_PASSWORD sslmode=disable connect_timeout=2"
dc() { docker compose -p "$name" -f tests/docker-compose.yml -f tests/deployment/compose.yml --profile gridengine "$@"; }
cleanup() {
    status=$?
    set +e
    if [[ -n ${forward_pid:-} ]]; then kill "$forward_pid" 2>/dev/null; fi
    if ((status)) && [[ -f $LAB/config ]]; then
        k get pods
        k logs deployment/backend --tail 5 | sed "s/$TEST_PASSWORD/[redacted]/g"
    fi
    if ((status)); then dc logs --tail 8 backend agent-a agent-b qmaster | sed "s/$TEST_PASSWORD/[redacted]/g;s/$LEASE_PASSWORD/[redacted]/g"; fi
    if [[ -f $LAB/kind-created ]]; then kind delete cluster --name "$name" --kubeconfig "$LAB/config"; fi
    dc down -t 2 --volumes --remove-orphans || status=1
    docker image rm "$LAB_IMAGE" "$name:previous" >/dev/null 2>&1
    if [[ $LAB_TOOLS == "$name-tools" ]]; then docker image rm "$LAB_TOOLS" >/dev/null 2>&1; fi
    rm -rf -- "$LAB"
    exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT TERM
wait_for() {
    local timeout=$((SECONDS+$1))
    shift
    until "$@" >/dev/null 2>&1; do
        if (( SECONDS >= timeout )); then echo "Timed out waiting for $1" >&2; return 1; fi
        sleep 1
    done
}
sql() { dc exec -T database psql -v ON_ERROR_STOP=1 -At -h /tmp -U tester -d postgres "$@"; }
ip_of() { docker inspect -f "{{(index .NetworkSettings.Networks \"${name}_$2\").IPAddress}}" "$(dc ps -q "$1")"; }
stage_certs() {
    for role in backend agent; do
        mkdir -p "$LAB/$role"
        cp "$1/ca.crt" "$1/$role.crt" "$1/$role.key" "$LAB/$role/"
    done
}
if [[ ${LAB_REUSE_IMAGES:-0} != 1 ]]; then
    dc build qmaster
    docker build -t "$LAB_TOOLS" -f tests/Dockerfile .
fi
mkdir "$LAB/app"
cat >"$LAB/app/Dockerfile" <<'BUILD'
FROM scratch
COPY backend frontend probe /
USER 1000
BUILD
export CGO_ENABLED=0
go build -o "$LAB/app/probe" ./tests/deployment
go build -o "$LAB/app/backend" ./backend
go build -o "$LAB/app/frontend" ./frontend
go build -tags ageui_agent -o "$LAB/ageui-agent" ./backend
go test -c -tags integration -o "$LAB/directory" ./tests
docker build --network none -t "$LAB_IMAGE" "$LAB/app"
python3 scripts/agent-certs.py init "$LAB/initial" --host agent-a --host agent-b --client-name backend.test
stage_certs "$LAB/initial"
dc up --no-build -d database directory qmaster execd-01 execd-02 agent-a agent-b
wait_for 90 dc exec -T qmaster test -f /tmp/cluster-ready
if [[ $mode == compose ]]; then
    job=$(dc exec -T -u tester -w /tmp qmaster qsub -terse -h -N ageui-e2e -o /dev/null -e /dev/null -b y /bin/sleep 3)
    [[ $job =~ ^[0-9]+$ ]]
fi
wait_for 60 sql -c 'SELECT 1'
sql -f /lease.sql
sql <<'SQL'
\getenv password LEASE_PASSWORD
CREATE ROLE collector LOGIN PASSWORD :'password';
GRANT SELECT, INSERT, UPDATE ON ageui_collector_lease TO collector;
SQL
master=$(ip_of qmaster gridengine)
[[ -n $master ]]
# Prove the target port is actually open on the trusted side.
dc exec -T agent-a timeout 5 bash -c 'exec 3<>/dev/tcp/qmaster/6444'
leased() { [[ $(sql -c "SELECT count(*) FROM ageui_collector_lease WHERE cluster_id='lab' AND expires_at>now()") == 1 ]]; }
wait_for 30 leased
if [[ $mode == kind ]]; then
    source tests/deployment/kind.sh
    exit 0
fi
dc up --no-build -d backend frontend
wait_for 40 dc exec -T backend /probe +127.0.0.1:8081
dc exec -T backend /probe +agent-a:9443 +agent-b:9443 "-$master:6444" -qmaster:6444
dc run --rm --no-deps browser live "$job"
dc exec -T -u tester qmaster qrls "$job"
archived() { [[ $(sql -c "SELECT count(*) FROM ageui_history_job WHERE cluster='lab' AND owner_name='tester' AND job_id=$job AND name_search='ageui-e2e' AND NOT failed") == 1 ]]; }
wait_for 150 archived
dc run --rm --no-deps browser history "$job"
echo "Verified Grid Engine job $job in Chromium and PostgreSQL"
