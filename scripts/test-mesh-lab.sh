#!/usr/bin/env bash
# Live mesh test with a fresh client state.
#
# This is the regression test for the Headscale path:
#   - exactly one Headscale replica must be active; two replicas diverge and
#     clients see stale "peer offline" views;
#   - the portal must return a usable mesh configuration;
#   - a new client with no cached tsnet state must join the tailnet and reach a
#     workspace in a region over mesh, without the portal relay;
#   - the workspace node must be online in Headscale.
#
# A temporary workspace and user key are created and removed unless WORKSPACE
# names an existing workspace owned by the token.
#
# Requires: kubectl, curl, jq, ssh, ssh-keygen, go.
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
TEST_DIR=""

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

cleanup_mesh_nodes() {
  local selector=$1 hs_pod ids id
  hs_pod=$(kubectl -n "$HUB_NS" get pods -l poddy.io/component=headscale -o name 2>/dev/null | head -1)
  [[ -n "$hs_pod" ]] || return 0
  ids=$(kubectl -n "$HUB_NS" exec "$hs_pod" -c headscale -- headscale nodes list -o json 2>/dev/null \
    | jq -r --arg selector "$selector" '.[] | select(.name | contains($selector)) | .id' 2>/dev/null || true)
  while read -r id; do
    [[ -n "$id" ]] || continue
    kubectl -n "$HUB_NS" exec "$hs_pod" -c headscale -- headscale nodes delete -i "$id" --force >/dev/null 2>&1 || true
  done <<<"$ids"
}

cleanup() {
  if [[ "$created_workspace" == "1" && -n "$WORKSPACE" && -n "$TOKEN" && -n "$PORTAL_URL" ]]; then
    curl -fsS -X DELETE "$PORTAL_URL/api/workspaces/$WORKSPACE" \
      -H "Authorization: Bearer $TOKEN" >/dev/null 2>&1 || true
    sleep 3
    cleanup_mesh_nodes "ws-$WORKSPACE"
    cleanup_mesh_nodes "poddy-cli-$WORKSPACE"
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

info "checking Headscale single-active"
headscale_desired=$(kubectl -n "$HUB_NS" get deploy "${HUB_RELEASE}-headscale" -o jsonpath='{.spec.replicas}' 2>/dev/null || true)
headscale_ready=$(kubectl -n "$HUB_NS" get deploy "${HUB_RELEASE}-headscale" -o jsonpath='{.status.readyReplicas}' 2>/dev/null || true)
if [[ "${headscale_desired:-0}" != "1" || "${headscale_ready:-0}" != "1" ]]; then
  fails "Headscale has ${headscale_ready:-0} ready / ${headscale_desired:-0} desired replicas; exactly one active replica is required"
  exit 1
fi
pass "Headscale has one active replica"

if [[ -z "$WORKSPACE" ]]; then
  name="mesh-e2e-$(date +%s)"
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
  ws_namespace=$WORKSPACE_NS
elif [[ -n "$ws_region" ]]; then
  ws_namespace="poddy-$ws_region-workspaces"
else
  ws_namespace="poddy-workspaces"
fi
ws_pod="poddy-$WORKSPACE-0"
info "waiting for workspace pod $ws_pod in $ws_namespace"
if ! kubectl -n "$ws_namespace" wait --for=condition=Ready "pod/$ws_pod" --timeout=240s >/dev/null 2>&1; then
  fails "workspace pod $ws_pod did not become Ready"
  exit 1
fi
pass "workspace pod is Ready"

info "checking the portal mesh configuration"
mesh_cfg=$(curl -fsS "$PORTAL_URL/api/me/mesh?workspace=$WORKSPACE" \
  -H "Authorization: Bearer $TOKEN") || { fails "mesh configuration request"; exit 1; }
control_url=$(jq -r '.controlUrl // empty' <<<"$mesh_cfg")
auth_key=$(jq -r '.authKey // empty' <<<"$mesh_cfg")
if [[ -z "$control_url" || -z "$auth_key" ]]; then
  fails "portal returned an incomplete mesh configuration"
  exit 1
fi
pass "portal returned a mesh configuration"

hs_pod=$(kubectl -n "$HUB_NS" get pods -l poddy.io/component=headscale -o name 2>/dev/null | head -1)
if [[ -z "$hs_pod" ]]; then
  fails "Headscale pod not found"
  exit 1
fi
node_json=$(kubectl -n "$HUB_NS" exec "$hs_pod" -c headscale -- headscale nodes list -o json 2>/dev/null) \
  || { fails "cannot read Headscale nodes"; exit 1; }
node_count=$(jq -r --arg name "ws-$WORKSPACE" '[.[] | select(.name == $name)] | length' <<<"$node_json")
node_online=$(jq -r --arg name "ws-$WORKSPACE" '.[] | select(.name == $name) | (.online // false)' <<<"$node_json")
if (( node_count != 1 )); then
  fails "Headscale has $node_count node(s) named ws-$WORKSPACE, want exactly 1"
elif [[ "$node_online" != "true" ]]; then
  fails "Headscale reports ws-$WORKSPACE as offline"
else
  pass "Headscale reports ws-$WORKSPACE online"
fi

TEST_DIR=$(mktemp -d)
CLI="$TEST_DIR/poddy-cli"
SSH_KEY="$TEST_DIR/id_ed25519"
OUT="$TEST_DIR/ssh.out"
info "building the CLI"
(cd "$ROOT" && go build -o "$CLI" ./cmd/poddy) || { echo "build failed" >&2; exit 2; }
ssh-keygen -q -t ed25519 -N '' -f "$SSH_KEY"

info "running a fresh mesh client to $WORKSPACE"
if PODDY_TOKEN="$TOKEN" \
  PODDY_PORTAL_URL="$PORTAL_URL" PODDY_SSH_KEY="$SSH_KEY" \
  PODDY_MESH_DEBUG=1 \
  XDG_CONFIG_HOME="$TEST_DIR/config" XDG_CACHE_HOME="$TEST_DIR/cache" \
  timeout 180 "$CLI" ssh "$WORKSPACE" -- 'echo MESH_OK; hostname' >"$OUT" 2>&1; then
  if grep -q 'tsnet starting with hostname' "$OUT"; then
    pass "SSH used the mesh transport"
  else
    fails "SSH did not use the mesh transport"
  fi
  if grep -q 'MESH_OK' "$OUT"; then
    pass "fresh mesh client reached $WORKSPACE"
  else
    fails "fresh mesh client did not reach $WORKSPACE"
  fi
else
  fails "fresh mesh client failed"
fi

if (( fail != 0 )); then
  echo "--- mesh client output (tail) ---"
  tail -n 80 "$OUT" 2>/dev/null || true
fi

echo
if (( fail != 0 )); then
  echo "mesh lab test FAILED"
  exit 1
fi
echo "mesh lab test PASSED"
