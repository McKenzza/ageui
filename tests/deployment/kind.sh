# Sourced by test.sh after starting external agents and a disposable database.
export KUBECONFIG="$LAB/config"
node="$name-control-plane"
k() { kubectl --context="kind-$name" --request-timeout=100s "$@"; }
rollout() { k rollout status "deployment/$1" --timeout=90s; }
mtls() { k create secret generic mtls --from-file="$LAB/backend" --dry-run=client -o yaml | k apply -f -; }
# Use the first revision that supports coordinated agents as the upgrade baseline.
baseline=${AGEUI_UPGRADE_FROM:-48c6df6ccfb8b4af52426a913a3ab13792de14fafacec0dc32de5c68a5de7cf5}
baseline=$(git rev-parse --verify --end-of-options "$baseline^{commit}")
mkdir "$LAB/previous"
git archive "$baseline" go.mod go.sum backend internal frontend | tar -x -C "$LAB/previous"
for component in backend frontend; do
    go build -C "$LAB/previous" -ldflags "-X ageui/internal/buildinfo.Version=$baseline" -o "$LAB/app/$component" "./$component"
done
docker build --network none -t "$name:previous" "$LAB/app"
touch "$LAB/kind-created"
kind create cluster --name "$name" --image kindest/node:v1.34.0 --kubeconfig "$KUBECONFIG" --wait 120s
# Only the API bridge joins the node. Grid Engine stays on its private bridge.
docker network connect "${name}_api" "$node"
kind load docker-image --name "$name" "$name:previous" "$LAB_IMAGE"
printf 'AGEUI_DB_POSTGRES_DSN=%s\n' "$TEST_DSN" >"$LAB/db.env"
k create secret generic db --from-env-file="$LAB/db.env"
mtls
dc config --format json | python3 tests/deployment/manifests.py "$name:previous" \
    "$(ip_of database api)" "$(ip_of directory api)" "$(ip_of agent-a api)" "$(ip_of agent-b api)" | k apply -f -
rollout backend
rollout frontend
k exec deployment/backend -- /probe +agent-a:9443 +agent-b:9443 "-$master:6444" -qmaster:6444
k scale deployment/backend deployment/frontend --replicas=2
rollout backend
rollout frontend
k delete pod "$(k get pod -l app=backend -o jsonpath='{.items[0].metadata.name}')"
rollout backend

# A port-forward targets a specific frontend Pod. Reopen after every rollout.
forward() {
    if [[ -n ${forward_pid:-} ]]; then kill "$forward_pid" 2>/dev/null || true; wait "$forward_pid" || true; fi
    : >"$LAB/forward"
    kubectl --context="kind-$name" port-forward service/frontend :8080 >"$LAB/forward" 2>&1 &
    forward_pid=$!
    wait_for 20 grep -q '127.0.0.1:' "$LAB/forward"
    base="http://$(awk '/127.0.0.1:/ {print $3; exit}' "$LAB/forward")"
}
request() { curl -fsS --max-time 6 -H 'Origin: http://frontend:8080' -b "$LAB/session" "$@"; }
selected() {
    request "$base/api/admin/agents" | python3 -c 'import json,sys
agents=json.load(sys.stdin)["agents"]
sys.exit(not any(a["selected"] and a["origin"]=="https://"+sys.argv[1]+":9443" for a in agents))' "$1"
}
forward
request -c "$LAB/session" -d 'username=tester&password=fixture-password' "$base/api/login"
if selected agent-a; then first=agent-a; next=agent-b; else selected agent-b; first=agent-b; next=agent-a; fi
dc stop -t 2 "$first"
wait_for 60 selected "$next"
echo "Verified agent failover to $next"
python3 scripts/agent-certs.py renew "$LAB/initial" "$LAB/renewed"
stage_certs "$LAB/renewed"
dc start "$first"
wait_for 20 dc exec -T "$first" cmp /tmp/tls/agent.crt /tls/agent.crt
mtls
k rollout restart deployment/backend
rollout backend
dc stop -t 2 "$next"
wait_for 60 selected "$first"
dc start "$next"
echo "Verified renewed client and server certificates"
for component in backend frontend; do
    k set image deployment/"$component" "$component=$LAB_IMAGE"
    rollout "$component"
    [[ $(k exec deployment/"$component" -- "/$component" --version) != "$baseline" ]]
done
forward
wait_for 30 selected "$first"
for component in frontend backend; do
    k rollout undo deployment/"$component"
    rollout "$component"
    [[ $(k exec deployment/"$component" -- "/$component" --version) == "$baseline" ]]
done
forward
wait_for 30 selected "$first"
echo 'Verified upgrade, rollback and session continuity'
