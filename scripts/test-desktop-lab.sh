#!/usr/bin/env bash
# Live desktop test for a multi-replica portal with region workspaces.
#
# This is the regression test for the "VS Code never connects" failure:
#   - the workspace is created in a region, not on the hub;
#   - the portal must return transport=portal, not the client-side mesh helper;
#   - every ready portal replica must be able to serve /api/desktop/ssh,
#     including replicas that do not own the region tunnel;
#   - the explicit SSH command must complete through the bundled poddy-connect
#     helper on each replica.
#
# A temporary workspace and SSH key are created and removed unless WORKSPACE
# names an existing workspace owned by the token.
#
# Requires: kubectl, curl, jq, ssh, ssh-keygen, go, python3.
set -uo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
HUB_NS=${HUB_NS:-poddy-system}
HUB_RELEASE=${HUB_RELEASE:-poddy}
REGION_NAME=${REGION_NAME:-eu}
WORKSPACE=${WORKSPACE:-}
WORKSPACE_NS=${WORKSPACE_NS:-}
KUBECONFIG=${KUBECONFIG:-/tmp/opencode/k3s.yaml}
export KUBECONFIG

fail=0
created_workspace=0
TOKEN=""
PORTAL_URL=""
WORKSPACE_NS_RESOLVED=""
FORWARD_PIDS=()
TEST_DIR=""
SSH_KEY_ID=""

pass() { printf 'PASS  %s\n' "$*"; }
fails() { printf 'FAIL  %s\n' "$*"; fail=1; }
info() { printf '==> %s\n' "$*"; }

require() {
  command -v "$1" >/dev/null 2>&1 || { echo "missing required command: $1" >&2; exit 2; }
}
require kubectl
require curl
require jq
require ssh
require ssh-keygen
require go
require python3

cleanup_forward() {
  local pid
  for pid in "${FORWARD_PIDS[@]:-}"; do
    [[ -n "$pid" ]] || continue
    kill "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  done
  FORWARD_PIDS=()
}

cleanup_mesh_node() {
  local name=$1 hs_pod id
  hs_pod=$(kubectl -n "$HUB_NS" get pods -l poddy.io/component=headscale -o name 2>/dev/null | head -1)
  [[ -n "$hs_pod" ]] || return 0
  ids=$(kubectl -n "$HUB_NS" exec "$hs_pod" -c headscale -- headscale nodes list -o json 2>/dev/null \
    | jq -r --arg name "$name" '.[] | select(.name == $name) | .id' 2>/dev/null || true)
  while read -r id; do
    [[ -n "$id" ]] || continue
    kubectl -n "$HUB_NS" exec "$hs_pod" -c headscale -- headscale nodes delete -i "$id" --force >/dev/null 2>&1 || true
  done <<<"$ids"
}

cleanup() {
  cleanup_forward
  if [[ -n "$SSH_KEY_ID" && -n "$TOKEN" && -n "$PORTAL_URL" ]]; then
    curl -fsS -X DELETE "$PORTAL_URL/api/me/ssh-keys/$SSH_KEY_ID" \
      -H "Authorization: Bearer $TOKEN" >/dev/null 2>&1 || true
  fi
  if [[ "$created_workspace" == "1" && -n "$WORKSPACE" && -n "$TOKEN" && -n "$PORTAL_URL" ]]; then
    curl -fsS -X DELETE "$PORTAL_URL/api/workspaces/$WORKSPACE" \
      -H "Authorization: Bearer $TOKEN" >/dev/null 2>&1 || true
    sleep 3
    cleanup_mesh_node "ws-$WORKSPACE"
  fi
  if [[ -n "$TEST_DIR" ]]; then rm -rf "$TEST_DIR"; fi
}
trap cleanup EXIT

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

TEST_DIR=$(mktemp -d)
SSH_KEY="$TEST_DIR/id_ed25519"
TICKET_FILE="$TEST_DIR/ticket"
CONNECT="$TEST_DIR/poddy-connect"
ssh-keygen -q -t ed25519 -N '' -f "$SSH_KEY"
PUBLIC_KEY=$(cat "$SSH_KEY.pub")

info "building poddy-connect"
(cd "$ROOT" && go build -o "$CONNECT" ./cmd/poddy-connect) || { echo "build failed" >&2; exit 2; }

info "checking portal replicas"
mapfile -t portal_pods < <(kubectl -n "$HUB_NS" get pods -l poddy.io/component=portal \
  -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}' | sed '/^$/d')
if (( ${#portal_pods[@]} < 2 )); then
  fails "portal has ${#portal_pods[@]} pod(s), need at least 2 for cross-replica routing"
else
  pass "portal has ${#portal_pods[@]} pods"
fi
headscale_desired=$(kubectl -n "$HUB_NS" get deploy "${HUB_RELEASE}-headscale" -o jsonpath='{.spec.replicas}' 2>/dev/null || true)
headscale_ready=$(kubectl -n "$HUB_NS" get deploy "${HUB_RELEASE}-headscale" -o jsonpath='{.status.readyReplicas}' 2>/dev/null || true)
if [[ "${headscale_desired:-0}" != "1" || "${headscale_ready:-0}" != "1" ]]; then
  fails "Headscale has ${headscale_ready:-0} ready / ${headscale_desired:-0} desired replicas; exactly one active replica is required"
else
  pass "Headscale has one active replica"
fi
container_port=$(kubectl -n "$HUB_NS" get deploy "$HUB_RELEASE" -o jsonpath='{.spec.template.spec.containers[0].ports[0].containerPort}' 2>/dev/null || true)
container_port=${container_port:-8080}

if [[ -z "$WORKSPACE" ]]; then
  name="desktop-e2e-$(date +%s)"
  info "creating workspace $name in region $REGION_NAME"
  resp=$(curl -fsS -X POST "$PORTAL_URL/api/workspaces" \
    -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
    -d "{\"name\":\"$name\",\"template\":\"base\",\"region\":\"$REGION_NAME\"}") \
    || { fails "create workspace"; exit 1; }
  WORKSPACE=$(jq -r '.name' <<<"$resp")
  created_workspace=1
else
  info "using existing workspace $WORKSPACE"
  resp=$(curl -fsS "$PORTAL_URL/api/workspaces" \
    -H "Authorization: Bearer $TOKEN" \
    | jq -c --arg ws "$WORKSPACE" '.[] | select(.name == $ws)') \
    || { fails "workspace $WORKSPACE is not accessible to the token"; exit 1; }
  [[ -n "$resp" ]] || { fails "workspace $WORKSPACE not found"; exit 1; }
fi

ws_region=$(jq -r '.region // ""' <<<"$resp")
ws_region=${ws_region:-$REGION_NAME}
if [[ -n "$WORKSPACE_NS" ]]; then
  WORKSPACE_NS_RESOLVED=$WORKSPACE_NS
elif [[ -n "$ws_region" ]]; then
  WORKSPACE_NS_RESOLVED="poddy-$ws_region-workspaces"
else
  WORKSPACE_NS_RESOLVED="poddy-workspaces"
fi
ws_pod="poddy-$WORKSPACE-0"
info "waiting for workspace pod $ws_pod in $WORKSPACE_NS_RESOLVED"
if ! kubectl -n "$WORKSPACE_NS_RESOLVED" wait --for=condition=Ready "pod/$ws_pod" --timeout=240s >/dev/null 2>&1; then
  fails "workspace pod $ws_pod did not become Ready"
  exit 1
fi
pass "workspace pod is Ready"

info "requesting the desktop connection"
desktop_resp=$(curl -fsS -X POST "$PORTAL_URL/api/workspaces/$WORKSPACE/desktop" \
  -H "Authorization: Bearer $TOKEN") || { fails "desktop request"; exit 1; }
url=$(jq -r '.url // empty' <<<"$desktop_resp")
[[ -n "$url" ]] || { fails "desktop response has no URL"; exit 1; }
payload_json=$(PAYLOAD_URL="$url" python3 - <<'PY'
import base64, json, os, urllib.parse
u = urllib.parse.urlparse(os.environ["PAYLOAD_URL"])
raw = urllib.parse.parse_qs(u.query)["payload"][0]
raw += "=" * (-len(raw) % 4)
print(json.dumps(json.loads(base64.urlsafe_b64decode(raw))))
PY
) || { fails "cannot decode desktop payload"; exit 1; }
ticket=$(jq -r '.ticket // empty' <<<"$payload_json")
transport=$(jq -r '.transport // ""' <<<"$payload_json")
[[ -n "$ticket" ]] || { fails "desktop payload has no ticket"; exit 1; }
if [[ "$transport" != "portal" ]]; then
  fails "desktop transport is ${transport:-<empty>}, want portal (client-side mesh is the regression)"
else
  pass "desktop transport is portal"
fi
printf '%s' "$ticket" >"$TICKET_FILE"

info "enrolling the temporary desktop key"
enroll_body=$(jq -n --arg ticket "$ticket" --arg pub "$PUBLIC_KEY" '{ticket:$ticket, publicKey:$pub}')
enroll_resp=$(curl -fsS -X POST "$PORTAL_URL/api/desktop/enroll" \
  -H 'Content-Type: application/json' -d "$enroll_body") \
  || { fails "desktop enroll"; exit 1; }
SSH_KEY_ID=$(jq -r '.id // empty' <<<"$enroll_resp")
cert=$(jq -r '.certificate // empty' <<<"$enroll_resp")
[[ -n "$cert" ]] || { fails "desktop enroll returned no certificate"; exit 1; }
printf '%s\n' "$cert" >"$SSH_KEY-cert.pub"
pass "desktop key enrolled"

wait_ssh_port() {
  local port=$1 deadline=$((SECONDS + 120))
  while (( SECONDS < deadline )); do
    if curl -fsS --max-time 1 "http://127.0.0.1:$port/healthz" >/dev/null 2>&1; then
      return 0
    fi
    sleep 0.2
  done
  return 1
}

start_forward() {
  local pod=$1 port=$2 log=$3
  kubectl -n "$HUB_NS" port-forward --address 127.0.0.1 "pod/$pod" "$port:$container_port" >"$log" 2>&1 &
  local pid=$!
  FORWARD_PIDS+=("$pid")
  if ! wait_ssh_port "$port"; then
    cat "$log" >&2 || true
    kill "$pid" 2>/dev/null || true
    return 1
  fi
  return 0
}

ssh_through_portal() {
  local port=$1
  local proxy="$CONNECT --portal http://127.0.0.1:$port --workspace $WORKSPACE --ticket-file $TICKET_FILE"
  timeout 60 ssh -F /dev/null -i "$SSH_KEY" \
    -o "CertificateFile=$SSH_KEY-cert.pub" \
    -o IdentitiesOnly=yes \
    -o StrictHostKeyChecking=no \
    -o UserKnownHostsFile=/dev/null \
    -o LogLevel=ERROR \
    -o "ProxyCommand=$proxy" \
    "dev@$WORKSPACE" 'printf DESKTOP_SSH_OK'
}

base_port=${DESKTOP_PORT_BASE:-18100}
tested=0
for pod in "${portal_pods[@]}"; do
  port=$base_port
  while (echo >/dev/tcp/127.0.0.1/"$port") 2>/dev/null; do
    port=$((port + 1))
  done
  base_port=$((port + 1))
  log="$TEST_DIR/port-forward-$pod.log"
  info "testing desktop SSH through $pod on port $port"
  if ! start_forward "$pod" "$port" "$log"; then
    fails "$pod: port-forward did not become ready"
    continue
  fi
  if out=$(ssh_through_portal "$port" 2>&1) && [[ "$out" == *DESKTOP_SSH_OK* ]]; then
    pass "$pod: desktop SSH reached the workspace"
    tested=$((tested + 1))
  else
    fails "$pod: desktop SSH failed: $out"
  fi
done

if (( tested < 2 )); then
  fails "desktop SSH succeeded through $tested replica(s), need at least 2"
fi

echo
if (( fail != 0 )); then
  echo "desktop lab test FAILED"
  exit 1
fi
echo "desktop lab test PASSED"
