#!/usr/bin/env bash
# Live HA test for a lab cluster with a 2+ replica portal and a PostgreSQL-backed
# single-active Headscale. It verifies that an established mesh SSH session
# survives portal rollouts, portal pod loss, a Headscale restart, and a region
# portal rollout, and that new SSH sessions keep working during churn.
#
# The test is deliberately strict:
#   - a session must have produced several ticks before an action starts;
#   - ticks must stay continuous (no gap over the per-test allowance);
#   - the portal must never drop below one ready replica during hub rollouts;
#   - a killed portal pod must be replaced and the replacement must be Ready;
#   - at least one new session must succeed while the rollout is actually
#     churning, not only after it finishes.
#
# Requires: kubectl, curl, jq, ssh, and a reachable portal token. The workspace
# defaults to an existing one; if WORKSPACE is empty a temporary workspace is
# created and deleted at the end.
set -uo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
HUB_NS=${HUB_NS:-poddy-system}
HUB_RELEASE=${HUB_RELEASE:-poddy}
REGION_NS=${REGION_NS:-}
REGION_RELEASE=${REGION_RELEASE:-}
REGION_NAME=${REGION_NAME:-}
WORKSPACE=${WORKSPACE:-}
WORKSPACE_NS=${WORKSPACE_NS:-}
KUBECONFIG=${KUBECONFIG:-/tmp/opencode/k3s.yaml}
CLI=${PODDY_CLI:-/tmp/opencode/poddy-cli}
export KUBECONFIG

fail=0
created_workspace=0
session_pid=""
session_out=""
monitor_pid=""
test_home=""

pass() { printf 'PASS  %s\n' "$*"; }
fails() { printf 'FAIL  %s\n' "$*"; fail=1; }
info() { printf '==> %s\n' "$*"; }

cleanup_mesh_nodes() {
  local prefix=$1 hs_pod ids id
  hs_pod=$(kubectl -n "$HUB_NS" get pods -l poddy.io/component=headscale -o name 2>/dev/null | head -1)
  [[ -n "$hs_pod" ]] || return 0
  ids=$(kubectl -n "$HUB_NS" exec "$hs_pod" -c headscale -- headscale nodes list -o json 2>/dev/null \
    | jq -r --arg prefix "$prefix" '.[] | select((.name // "") | startswith($prefix)) | .id' 2>/dev/null || true)
  while read -r id; do
    [[ -n "$id" ]] || continue
    kubectl -n "$HUB_NS" exec "$hs_pod" -c headscale -- headscale nodes delete -i "$id" --force >/dev/null 2>&1 || true
  done <<<"$ids"
}

cleanup() {
  if [[ -n "$monitor_pid" ]] && kill -0 "$monitor_pid" 2>/dev/null; then
    kill -TERM "$monitor_pid" 2>/dev/null || true
    wait "$monitor_pid" 2>/dev/null || true
  fi
  if [[ -n "$session_pid" ]] && kill -0 "$session_pid" 2>/dev/null; then
    kill -TERM -- "-$session_pid" 2>/dev/null || kill -TERM "$session_pid" 2>/dev/null || true
    sleep 1
    kill -KILL -- "-$session_pid" 2>/dev/null || true
  fi
  if [[ -n "$session_out" ]]; then rm -f "$session_out"; fi
  if [[ -n "$test_home" ]]; then rm -rf "$test_home"; fi
  cleanup_mesh_nodes "poddy-cli-$WORKSPACE"
  if [[ "$created_workspace" == "1" && -n "$WORKSPACE" ]]; then
    curl -fsS -X DELETE "$PORTAL_URL/api/workspaces/$WORKSPACE" -H "Authorization: Bearer $TOKEN" >/dev/null 2>&1 || true
    sleep 3
    cleanup_mesh_nodes "ws-$WORKSPACE"
  fi
}
trap cleanup EXIT

require() {
  command -v "$1" >/dev/null 2>&1 || { echo "missing required command: $1" >&2; exit 2; }
}
require kubectl
require curl
require jq
require ssh
require go

TOKEN=${PODDY_TOKEN:-}
if [[ -z "$TOKEN" ]]; then
  TOKEN=$(kubectl -n "$HUB_NS" get secret "${HUB_RELEASE}-auth" -o jsonpath='{.data.token}' 2>/dev/null | base64 -d || true)
fi
if [[ -z "$TOKEN" ]]; then
  echo "set PODDY_TOKEN or create the ${HUB_RELEASE}-auth Secret" >&2
  exit 2
fi

PORTAL_URL=${PODDY_PORTAL_URL:-}
if [[ -z "$PORTAL_URL" ]]; then
  node_ip=$(kubectl get nodes -o jsonpath='{.items[0].status.addresses[?(@.type=="InternalIP")].address}')
  node_port=$(kubectl -n "$HUB_NS" get svc "$HUB_RELEASE" -o jsonpath='{.spec.ports[0].nodePort}')
  PORTAL_URL="http://${node_ip}:${node_port}"
fi
export PODDY_PORTAL_URL="$PORTAL_URL"
export PODDY_TOKEN="$TOKEN"

info "building CLI"
(cd "$ROOT" && go build -o "$CLI" ./cmd/poddy) || exit 2

test_home=$(mktemp -d)
export XDG_CONFIG_HOME="$test_home/config"
export XDG_CACHE_HOME="$test_home/cache"
export PODDY_SSH_KEY="$test_home/id_ed25519"

info "checking lab topology"
portal_desired=$(kubectl -n "$HUB_NS" get deploy "$HUB_RELEASE" -o jsonpath='{.spec.replicas}')
portal_replicas=$(kubectl -n "$HUB_NS" get deploy "$HUB_RELEASE" -o jsonpath='{.status.readyReplicas}')
headscale_desired=$(kubectl -n "$HUB_NS" get deploy "${HUB_RELEASE}-headscale" -o jsonpath='{.spec.replicas}')
headscale_replicas=$(kubectl -n "$HUB_NS" get deploy "${HUB_RELEASE}-headscale" -o jsonpath='{.status.readyReplicas}')
if [[ "${portal_replicas:-0}" -lt 2 || "${portal_desired:-0}" -lt 2 ]]; then
  fails "portal has ${portal_replicas:-0}/${portal_desired:-0} ready/desired replicas (need >= 2)"
else
  pass "portal has $portal_desired replicas, $portal_replicas ready"
fi
if [[ "${headscale_desired:-0}" -ne 1 || "${headscale_replicas:-0}" -ne 1 ]]; then
  fails "Headscale has ${headscale_replicas:-0} ready / ${headscale_desired:-0} desired replicas (need exactly 1; multi-replica is unsafe)"
else
  pass "Headscale has one active replica"
fi

if [[ -z "$WORKSPACE" ]]; then
  create_region=${REGION_NAME:-eu}
  name="ha-e2e-$(date +%s)"
  info "creating workspace $name in region $create_region"
  resp=$(curl -fsS -X POST "$PORTAL_URL/api/workspaces" -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
    -d "{\"name\":\"$name\",\"template\":\"base\",\"region\":\"$create_region\"}") || { fails "create workspace"; exit 1; }
  WORKSPACE=$(jq -r '.name' <<<"$resp")
  ws_region=$create_region
  created_workspace=1
else
  ws_json=$(curl -fsS "$PORTAL_URL/api/workspaces" -H "Authorization: Bearer $TOKEN" 2>/dev/null \
    | jq -c --arg ws "$WORKSPACE" '.[] | select(.name == $ws)')
  if [[ -z "$ws_json" ]]; then
    fails "workspace $WORKSPACE not found"
    exit 1
  fi
  ws_region=$(jq -r '.region // ""' <<<"$ws_json")
fi
info "using workspace $WORKSPACE (region ${ws_region:-local})"

if [[ -z "$REGION_NAME" ]]; then REGION_NAME=$ws_region; fi
if [[ -n "$REGION_NAME" ]]; then
  REGION_NS=${REGION_NS:-poddy-$REGION_NAME}
  REGION_RELEASE=${REGION_RELEASE:-poddy-$REGION_NAME}
  WORKSPACE_NS=${WORKSPACE_NS:-poddy-$REGION_NAME-workspaces}
else
  WORKSPACE_NS=${WORKSPACE_NS:-poddy-workspaces}
fi

wait_pod_ready() {
  local ns=$1 pod=$2 timeout=${3:-180}
  kubectl -n "$ns" wait --for=condition=Ready "pod/$pod" --timeout="${timeout}s" >/dev/null 2>&1
}

deployment_ready() {
  local ns=$1 name=$2 want=$3
  local ready updated
  ready=$(kubectl -n "$ns" get deploy "$name" -o jsonpath='{.status.readyReplicas}' 2>/dev/null || true)
  updated=$(kubectl -n "$ns" get deploy "$name" -o jsonpath='{.status.updatedReplicas}' 2>/dev/null || true)
  [[ "${ready:-0}" -ge "$want" && "${updated:-0}" -ge "$want" ]]
}

wait_deployment_ready() {
  local ns=$1 name=$2 want=$3 timeout=${4:-180}
  local deadline=$((SECONDS + timeout))
  while (( SECONDS < deadline )); do
    deployment_ready "$ns" "$name" "$want" && return 0
    sleep 1
  done
  return 1
}

ws_pod="poddy-${WORKSPACE}-0"
info "waiting for workspace pod $ws_pod in $WORKSPACE_NS"
if ! wait_pod_ready "$WORKSPACE_NS" "$ws_pod" 180; then
  fails "workspace pod $ws_pod did not become Ready"
  exit 1
fi
pass "workspace pod $ws_pod is Ready"

wait_ssh() {
  local timeout_s=$1
  local deadline=$((SECONDS + timeout_s))
  while (( SECONDS < deadline )); do
    if timeout 60 "$CLI" ssh "$WORKSPACE" -- 'echo ok' >/dev/null 2>&1; then
      return 0
    fi
    sleep 2
  done
  return 1
}

info "waiting for SSH to $WORKSPACE"
if ! wait_ssh 180; then
  fails "workspace $WORKSPACE is not reachable over SSH"
  exit 1
fi
pass "workspace $WORKSPACE is reachable over SSH"

start_session() {
  local attempt session_cfg ticks
  for attempt in 1 2 3; do
    session_out=$(mktemp)
    session_cfg="$test_home/session-$(date +%s%N)-$attempt"
    mkdir -p "$session_cfg"
    XDG_CONFIG_HOME="$session_cfg" XDG_CACHE_HOME="$test_home/cache" \
      setsid "$CLI" ssh "$WORKSPACE" -- 'i=0; while :; do i=$((i+1)); echo "tick $i $(date +%s)"; sleep 1; done' >"$session_out" 2>&1 &
    session_pid=$!
    local deadline=$((SECONDS + 90))
    while (( SECONDS < deadline )); do
      ticks=$(grep -c '^tick' "$session_out" 2>/dev/null || true)
      if (( ticks >= 3 )); then
        sleep 1
        return 0
      fi
      if ! kill -0 "$session_pid" 2>/dev/null; then
        break
      fi
      sleep 1
    done
    if (( $(grep -c '^tick' "$session_out" 2>/dev/null || true) >= 3 )); then
      return 0
    fi
    echo "session start attempt $attempt failed:" >&2
    sed 's/^/  /' "$session_out" >&2 || true
    stop_session
    sleep 3
  done
  return 1
}

stop_session() {
  if [[ -n "$session_pid" ]] && kill -0 "$session_pid" 2>/dev/null; then
    kill -TERM -- "-$session_pid" 2>/dev/null || kill -TERM "$session_pid" 2>/dev/null || true
    wait "$session_pid" 2>/dev/null || true
  fi
  session_pid=""
  if [[ -n "$session_out" ]]; then rm -f "$session_out"; fi
  session_out=""
  sleep 2
}

max_tick_gap() {
  awk '/^tick / { if (prev && ($3 - prev) > max) max = $3 - prev; prev = $3 } END { print max + 0 }' "$session_out"
}

assert_session_alive() {
  local label=$1 allowed_gap=$2
  local before after gap
  before=$(grep -c '^tick' "$session_out" 2>/dev/null || true)
  sleep 12
  if ! kill -0 "$session_pid" 2>/dev/null; then
    fails "$label: SSH session exited"
    return 1
  fi
  after=$(grep -c '^tick' "$session_out" 2>/dev/null || true)
  if (( after <= before )); then
    fails "$label: SSH session stalled ($before -> $after ticks)"
    return 1
  fi
  gap=$(max_tick_gap)
  if (( gap > allowed_gap )); then
    fails "$label: SSH session stalled for ${gap}s (allowed ${allowed_gap}s)"
    return 1
  fi
  pass "$label: SSH session stayed active ($before -> $after ticks, max gap ${gap}s)"
  return 0
}

start_ready_monitor() {
  local ns=$1 name=$2 out=$3
  echo 999 >"$out"
  (
    while :; do
      ready=$(kubectl -n "$ns" get deploy "$name" -o jsonpath='{.status.readyReplicas}' 2>/dev/null || true)
      if [[ -n "$ready" ]]; then
        current=$(cat "$out" 2>/dev/null || echo 999)
        if (( ready < current )); then printf '%s\n' "$ready" >"$out"; fi
      fi
      sleep 0.5
    done
  ) &
  monitor_pid=$!
}

stop_ready_monitor() {
  if [[ -n "$monitor_pid" ]] && kill -0 "$monitor_pid" 2>/dev/null; then
    kill -TERM "$monitor_pid" 2>/dev/null || true
    wait "$monitor_pid" 2>/dev/null || true
  fi
  monitor_pid=""
}

run_with_session() {
  local label=$1 monitor_ns=$2 monitor_name=$3 min_ready=$4 allowed_gap=$5
  shift 5
  info "$label"
  if ! start_session; then
    fails "$label: could not start SSH session"
    stop_session
    return
  fi
  local monitor_out="" min_seen=999
  if [[ -n "$monitor_ns" ]]; then
    monitor_out=$(mktemp)
    start_ready_monitor "$monitor_ns" "$monitor_name" "$monitor_out"
  fi
  "$@"
  local action_status=$?
  if [[ -n "$monitor_out" ]]; then
    stop_ready_monitor
    min_seen=$(cat "$monitor_out" 2>/dev/null || echo 999)
    rm -f "$monitor_out"
  fi
  if (( action_status != 0 )); then
    fails "$label: action failed"
  else
    assert_session_alive "$label" "$allowed_gap"
    if [[ -n "$monitor_ns" ]] && (( min_seen < min_ready )); then
      fails "$label: readiness dropped to ${min_seen} (required >= ${min_ready})"
    fi
  fi
  stop_session
}

portal_rollout() {
  local desired
  desired=$(kubectl -n "$HUB_NS" get deploy "$HUB_RELEASE" -o jsonpath='{.spec.replicas}')
  kubectl -n "$HUB_NS" rollout restart deploy/"$HUB_RELEASE" >/dev/null || return 1
  kubectl -n "$HUB_NS" rollout status deploy/"$HUB_RELEASE" --timeout=240s >/dev/null || return 1
  wait_deployment_ready "$HUB_NS" "$HUB_RELEASE" "$desired" 180
}

portal_kill() {
  local desired pod pod_uid new_uids count
  desired=$(kubectl -n "$HUB_NS" get deploy "$HUB_RELEASE" -o jsonpath='{.spec.replicas}')
  pod=$(kubectl -n "$HUB_NS" get pods -l poddy.io/component=portal --field-selector=status.phase=Running \
    -o jsonpath='{.items[0].metadata.name}' 2>/dev/null)
  if [[ -z "$pod" ]]; then
    echo "no running portal pod found" >&2
    return 1
  fi
  if ! wait_pod_ready "$HUB_NS" "$pod" 30; then
    echo "portal pod $pod is not Ready before the kill" >&2
    return 1
  fi
  pod_uid=$(kubectl -n "$HUB_NS" get pod "$pod" -o jsonpath='{.metadata.uid}')
  echo "killing portal pod $pod (uid $pod_uid)" >&2
  kubectl -n "$HUB_NS" delete pod "$pod" --wait=false >/dev/null || return 1
  kubectl -n "$HUB_NS" wait --for=delete "pod/$pod" --timeout=60s >/dev/null 2>&1 || true
  if ! wait_deployment_ready "$HUB_NS" "$HUB_RELEASE" "$desired" 180; then
    echo "portal did not recover to $desired ready replicas" >&2
    return 1
  fi
  new_uids=$(kubectl -n "$HUB_NS" get pods -l poddy.io/component=portal -o jsonpath='{range .items[*]}{.metadata.uid}{"\n"}{end}')
  if grep -qx "$pod_uid" <<<"$new_uids"; then
    echo "killed portal pod uid is still present" >&2
    return 1
  fi
  count=$(kubectl -n "$HUB_NS" get pods -l poddy.io/component=portal --field-selector=status.phase=Running -o name | wc -l | tr -d ' ')
  if [[ "$count" -ne "$desired" ]]; then
    echo "expected $desired running portal pods, got $count" >&2
    return 1
  fi
}

headscale_restart() {
  kubectl -n "$HUB_NS" rollout restart deploy/"${HUB_RELEASE}-headscale" >/dev/null || return 1
  kubectl -n "$HUB_NS" rollout status deploy/"${HUB_RELEASE}-headscale" --timeout=240s >/dev/null || return 1
  wait_deployment_ready "$HUB_NS" "${HUB_RELEASE}-headscale" 1 120
}

region_rollout() {
  local desired
  desired=$(kubectl -n "$REGION_NS" get deploy "$REGION_RELEASE" -o jsonpath='{.spec.replicas}')
  kubectl -n "$REGION_NS" rollout restart deploy/"$REGION_RELEASE" >/dev/null || return 1
  kubectl -n "$REGION_NS" rollout status deploy/"$REGION_RELEASE" --timeout=240s >/dev/null || return 1
  wait_deployment_ready "$REGION_NS" "$REGION_RELEASE" "$desired" 180
}

run_with_session "portal rollout" "$HUB_NS" "$HUB_RELEASE" "$portal_desired" 5 portal_rollout
run_with_session "portal replica kill" "$HUB_NS" "$HUB_RELEASE" 1 5 portal_kill
run_with_session "Headscale restart" "" "" 0 10 headscale_restart
if [[ -n "$REGION_NAME" ]]; then
  run_with_session "region portal rollout" "" "" 0 5 region_rollout
else
  echo "SKIP  region portal rollout (hub-local workspace)"
fi

info "new SSH sessions during a portal rollout"
desired=$(kubectl -n "$HUB_NS" get deploy "$HUB_RELEASE" -o jsonpath='{.spec.replicas}')
new_cfg="$test_home/new-session"
mkdir -p "$new_cfg"
successes=0
failures=0
churn_attempts=0
churn_success=0
min_ready=999
kubectl -n "$HUB_NS" rollout restart deploy/"$HUB_RELEASE" >/dev/null || fails "could not start portal rollout"
deadline=$((SECONDS + 300))
while (( SECONDS < deadline )); do
  status=$(kubectl -n "$HUB_NS" get deploy "$HUB_RELEASE" -o jsonpath='{.status.readyReplicas} {.status.replicas} {.status.updatedReplicas}' 2>/dev/null || true)
  read -r ready total updated <<<"$status"
  ready=${ready:-0}; total=${total:-0}; updated=${updated:-0}
  if (( ready < min_ready )); then min_ready=$ready; fi
  churn=0
  if (( total > desired || updated < desired )); then churn=1; fi
  if (( churn )); then churn_attempts=$((churn_attempts + 1)); fi
  if XDG_CONFIG_HOME="$new_cfg" timeout 60 "$CLI" ssh "$WORKSPACE" -- 'echo ok' >/dev/null 2>&1; then
    successes=$((successes + 1))
    if (( churn )); then churn_success=$((churn_success + 1)); fi
  else
    failures=$((failures + 1))
  fi
  if (( total == desired && updated == desired && ready == desired )); then
    break
  fi
  sleep 1
done
kubectl -n "$HUB_NS" rollout status deploy/"$HUB_RELEASE" --timeout=240s >/dev/null 2>&1 || true
if ! wait_deployment_ready "$HUB_NS" "$HUB_RELEASE" "$desired" 180; then
  fails "portal did not recover after the new-session rollout"
fi
if (( failures > 0 )); then
  fails "new SSH sessions failed during churn ($successes ok, $failures failed)"
else
  pass "all new SSH attempts succeeded ($successes ok)"
fi
if (( churn_success == 0 )); then
  fails "no new SSH session succeeded while the rollout was churning ($churn_attempts attempts)"
else
  pass "new SSH sessions succeeded during the rollout ($churn_success/$churn_attempts churn attempts)"
fi
if (( min_ready < 1 )); then
  fails "portal readiness dropped to 0 during the rollout"
else
  pass "portal kept at least one ready replica during the rollout (min $min_ready)"
fi

echo
if (( fail != 0 )); then
  echo "HA lab test FAILED"
  exit 1
fi
echo "HA lab test PASSED"
