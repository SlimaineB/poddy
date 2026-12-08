#!/usr/bin/env bash
# Full-experience poddy demo across three kind clusters: hub, eu, us.
#
# One command:
#   ./deploy/demo/multi-region.sh
#
# It is idempotent and reuses existing kind clusters and Secrets. Override the
# defaults with environment variables, for example:
#   SKIP_BUILD=1 ./deploy/demo/multi-region.sh
#   DEMO_HOST=192.168.1.50 ./deploy/demo/multi-region.sh
#   CREATE_WORKSPACES=1 ./deploy/demo/multi-region.sh
#   CLEANUP=1 ./deploy/demo/multi-region.sh
set -Eeuo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
STATE_DIR="${STATE_DIR:-/tmp/opencode}"
TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT

HUB_CLUSTER="${HUB_CLUSTER:-poddy-hub}"
EU_CLUSTER="${EU_CLUSTER:-poddy-eu}"
US_CLUSTER="${US_CLUSTER:-poddy-us}"
HUB_CONTEXT="${HUB_CONTEXT:-kind-${HUB_CLUSTER}}"
EU_CONTEXT="${EU_CONTEXT:-kind-${EU_CLUSTER}}"
US_CONTEXT="${US_CONTEXT:-kind-${US_CLUSTER}}"

HUB_NS="${HUB_NS:-poddy-system}"
EU_NS="${EU_NS:-poddy-eu}"
US_NS="${US_NS:-poddy-us}"
EU_WS_NS="${EU_WS_NS:-poddy-eu-workspaces}"
US_WS_NS="${US_WS_NS:-poddy-us-workspaces}"

HUB_PORT="${HUB_PORT:-30080}"
EU_PORT="${EU_PORT:-30082}"
US_PORT="${US_PORT:-30084}"
SSH_PORT="${SSH_PORT:-31223}"
DEX_PORT="${DEX_PORT:-31556}"
GITEA_PORT="${GITEA_PORT:-31300}"
MINIO_PORT="${MINIO_PORT:-31900}"
MINIO_CONSOLE_PORT="${MINIO_CONSOLE_PORT:-31901}"
METRICS_SERVER_VERSION="${METRICS_SERVER_VERSION:-v0.9.1}"

IMAGE_REPO="${IMAGE_REPO:-poddy}"
IMAGE_TAG="${IMAGE_TAG:-local}"
IMAGE="${IMAGE_REPO}:${IMAGE_TAG}"

SKIP_BUILD="${SKIP_BUILD:-0}"
RECREATE="${RECREATE:-0}"
RESET_RBAC="${RESET_RBAC:-1}"
VERIFY="${VERIFY:-1}"
CREATE_WORKSPACES="${CREATE_WORKSPACES:-0}"
CLEANUP="${CLEANUP:-0}"
DELETE_CLUSTERS="${DELETE_CLUSTERS:-0}"

GITEA_ADMIN_USER="${GITEA_ADMIN_USER:-poddy}"
GITEA_ADMIN_PASSWORD="${GITEA_ADMIN_PASSWORD:-poddy-demo}"
GITEA_ADMIN_EMAIL="${GITEA_ADMIN_EMAIL:-poddy@example.com}"

HOST="${DEMO_HOST:-$(ip route get 1.1.1.1 2>/dev/null | awk '{for (i=1;i<=NF;i++) if ($i=="src") {print $(i+1); exit}}')}"
HOST="${HOST:-$(hostname -I 2>/dev/null | awk '{print $1}')}"
HOST="${HOST:-127.0.0.1}"

log() { printf '==> %s\n' "$*"; }
fail() { printf 'ERROR: %s\n' "$*" >&2; exit 1; }

need() {
  command -v "$1" >/dev/null 2>&1 || fail "missing required command: $1"
}

secret_exists() {
  local ctx="$1" ns="$2" name="$3"
  kubectl --context "$ctx" -n "$ns" get secret "$name" >/dev/null 2>&1
}

secret_value() {
  local ctx="$1" ns="$2" name="$3" key="$4"
  kubectl --context "$ctx" -n "$ns" get secret "$name" -o jsonpath="{.data.${key}}" 2>/dev/null | base64 -d 2>/dev/null
}

ensure_namespace() {
  local ctx="$1" ns="$2"
  kubectl --context "$ctx" create namespace "$ns" --dry-run=client -o yaml | \
    kubectl --context "$ctx" apply -f - >/dev/null
}

ensure_cluster() {
  local name="$1" mapping host_port container_port config
  shift
  if [ "$RECREATE" = "1" ]; then
    kind delete cluster --name "$name" >/dev/null 2>&1 || true
  fi
  if ! kind get clusters 2>/dev/null | grep -qx "$name"; then
    config="$TMP/kind-${name}.yaml"
    {
      printf 'kind: Cluster\napiVersion: kind.x-k8s.io/v1alpha4\nnodes:\n- role: control-plane\n  extraPortMappings:\n'
      for mapping in "$@"; do
        host_port="${mapping%%:*}"
        container_port="${mapping#*:}"
        printf '  - containerPort: %s\n    hostPort: %s\n    protocol: TCP\n' "$container_port" "$host_port"
      done
    } >"$config"
    log "creating kind cluster $name (ports: $*)"
    kind create cluster --name "$name" --config "$config" --wait 300s
  else
    log "reusing kind cluster $name"
    for mapping in "$@"; do
      host_port="${mapping%%:*}"
      if ! docker port "${name}-control-plane" 2>/dev/null | grep -qE "(:|\])${host_port}$"; then
        fail "kind cluster $name is missing host port ${host_port}; delete the cluster or run RECREATE=1"
      fi
    done
  fi
  kind export kubeconfig --name "$name" >/dev/null
}

ensure_metrics_server() {
  local ctx="$1" manifest="$TMP/metrics-server.yaml"
  if [ ! -f "$manifest" ]; then
    log "fetching metrics-server ${METRICS_SERVER_VERSION}"
    curl -fsSL "https://github.com/kubernetes-sigs/metrics-server/releases/download/${METRICS_SERVER_VERSION}/components.yaml" -o "$manifest"
    sed -i '/- --kubelet-use-node-status-port/a\        - --kubelet-insecure-tls' "$manifest"
  fi
  log "installing metrics-server in ${ctx}"
  kubectl --context "$ctx" apply -f "$manifest" >/dev/null
  kubectl --context "$ctx" -n kube-system rollout status deploy/metrics-server --timeout=180s >/dev/null
}

ensure_secret_random() {
  local ctx="$1" ns="$2" name="$3" key="$4" value
  if ! secret_exists "$ctx" "$ns" "$name"; then
    value="$(openssl rand -hex 32)"
    kubectl --context "$ctx" -n "$ns" create secret generic "$name" \
      --from-literal="${key}=${value}" >/dev/null
  fi
}

helm_adopt_secret() {
  local ctx="$1" ns="$2" release="$3" name="$4"
  secret_exists "$ctx" "$ns" "$name" || return 0
  kubectl --context "$ctx" -n "$ns" label secret "$name" \
    app.kubernetes.io/managed-by=Helm --overwrite >/dev/null
  kubectl --context "$ctx" -n "$ns" annotate secret "$name" \
    meta.helm.sh/release-name="$release" \
    meta.helm.sh/release-namespace="$ns" --overwrite >/dev/null
}

apply_hub() { kubectl --context "$HUB_CONTEXT" -n "$HUB_NS" "$@"; }
helm_hub() { helm --kube-context "$HUB_CONTEXT" "$@"; }
helm_eu() { helm --kube-context "$EU_CONTEXT" "$@"; }
helm_us() { helm --kube-context "$US_CONTEXT" "$@"; }

ensure_gitea_dex_auth() {
  local config="/data/gitea/conf/app.ini"
  local id
  id="$(apply_hub exec deploy/gitea -- su-exec git gitea admin auth list --config "$config" 2>/dev/null | awk -v name="dex" 'NR > 1 && $2 == name { print $1; exit }')"
  local args=(
    --name dex
    --provider openidConnect
    --key gitea
    --secret gitea-secret
    --auto-discover-url "http://${HOST}:${DEX_PORT}/dex/.well-known/openid-configuration"
    --scopes openid --scopes email --scopes profile --scopes groups
    --group-claim-name groups
    --admin-group admins
    --config "$config"
  )
  if [ -n "$id" ]; then
    apply_hub exec deploy/gitea -- su-exec git gitea admin auth update-oauth --id "$id" "${args[@]}" >/dev/null
  else
    apply_hub exec deploy/gitea -- su-exec git gitea admin auth add-oauth "${args[@]}" >/dev/null
  fi
}

cleanup() {
  log "removing demo releases and workloads"
  for ctx_ns in "${HUB_CONTEXT}:${HUB_NS}" "${EU_CONTEXT}:${EU_NS}" "${US_CONTEXT}:${US_NS}"; do
    ctx="${ctx_ns%%:*}"; ns="${ctx_ns#*:}"
    helm --kube-context "$ctx" uninstall poddy poddy-eu poddy-us -n "$ns" >/dev/null 2>&1 || true
  done
  for ctx_ns in "${HUB_CONTEXT}:${HUB_NS}" "${EU_CONTEXT}:${EU_WS_NS}" "${US_CONTEXT}:${US_WS_NS}"; do
    ctx="${ctx_ns%%:*}"; ns="${ctx_ns#*:}"
    helm --kube-context "$ctx" uninstall poddy-templates -n "$ns" >/dev/null 2>&1 || true
  done
  kubectl --context "$HUB_CONTEXT" -n "$HUB_NS" delete -f "$ROOT/deploy/demo/gitea.yaml" \
    -f "$ROOT/deploy/demo/minio.yaml" -f "$ROOT/deploy/demo/dex.yaml" --ignore-not-found >/dev/null 2>&1 || true
  if [ "$DELETE_CLUSTERS" = "1" ]; then
    for cluster in "$HUB_CLUSTER" "$EU_CLUSTER" "$US_CLUSTER"; do
      kind delete cluster --name "$cluster" >/dev/null 2>&1 || true
    done
  fi
  log "cleanup complete"
}

if [ "$CLEANUP" = "1" ]; then
  cleanup
  exit 0
fi

for cmd in kind kubectl helm jq curl openssl ssh-keygen; do
  need "$cmd"
done
[ "$SKIP_BUILD" = "1" ] || need docker

log "host ${HOST}, hub ${HUB_CONTEXT}:${HUB_PORT}, eu ${EU_CONTEXT}:${EU_PORT}, us ${US_CONTEXT}:${US_PORT}"

ensure_cluster "$HUB_CLUSTER" \
  "${HUB_PORT}:${HUB_PORT}" "${SSH_PORT}:${SSH_PORT}" \
  "${DEX_PORT}:30556" "${GITEA_PORT}:30300" "${MINIO_PORT}:30900" "${MINIO_CONSOLE_PORT}:30901"
ensure_cluster "$EU_CLUSTER" "${EU_PORT}:${EU_PORT}"
ensure_cluster "$US_CLUSTER" "${US_PORT}:${US_PORT}"

for ctx in "$HUB_CONTEXT" "$EU_CONTEXT" "$US_CONTEXT"; do
  kubectl config get-contexts -o name | grep -qx "$ctx" || fail "kube context not found: $ctx"
  ensure_metrics_server "$ctx"
done

if [ "$SKIP_BUILD" != "1" ]; then
  log "building ${IMAGE}"
  LOCAL_IMAGE_REPO="$IMAGE_REPO" LOCAL_IMAGE_TAG="$IMAGE_TAG" make -C "$ROOT" local-image
fi
docker image inspect "$IMAGE" >/dev/null 2>&1 || fail "image not found: ${IMAGE} (use SKIP_BUILD=0)"

for cluster in "$HUB_CLUSTER" "$EU_CLUSTER" "$US_CLUSTER"; do
  log "loading ${IMAGE} into ${cluster}"
  kind load docker-image --name "$cluster" "$IMAGE" >/dev/null
done

log "namespaces and secrets"
ensure_namespace "$HUB_CONTEXT" "$HUB_NS"
ensure_namespace "$EU_CONTEXT" "$EU_NS"
ensure_namespace "$EU_CONTEXT" "$EU_WS_NS"
ensure_namespace "$US_CONTEXT" "$US_NS"
ensure_namespace "$US_CONTEXT" "$US_WS_NS"

ensure_secret_random "$HUB_CONTEXT" "$HUB_NS" poddy-auth token
TOKEN="$(secret_value "$HUB_CONTEXT" "$HUB_NS" poddy-auth token)"
[ -n "$TOKEN" ] || fail "could not read poddy-auth token"

if ! secret_exists "$HUB_CONTEXT" "$HUB_NS" poddy-postgres; then
  kubectl --context "$HUB_CONTEXT" -n "$HUB_NS" create secret generic poddy-postgres \
    --from-literal=password="$(openssl rand -hex 16)" >/dev/null
fi
PGPASSWORD="$(secret_value "$HUB_CONTEXT" "$HUB_NS" poddy-postgres password)"

NEED_POSTGRES=0
if secret_exists "$HUB_CONTEXT" "$HUB_NS" poddy-database; then
  DATABASE_URL="$(secret_value "$HUB_CONTEXT" "$HUB_NS" poddy-database database-url)"
else
  DATABASE_URL="postgres://poddy:${PGPASSWORD}@poddy-postgres:5432/poddy?sslmode=disable"
  kubectl --context "$HUB_CONTEXT" -n "$HUB_NS" create secret generic poddy-database \
    --from-literal=database-url="$DATABASE_URL" >/dev/null
  NEED_POSTGRES=1
fi
[ -n "$DATABASE_URL" ] || fail "could not read database URL"
helm_adopt_secret "$HUB_CONTEXT" "$HUB_NS" poddy poddy-database

if [ "$NEED_POSTGRES" = "1" ]; then
  log "PostgreSQL"
  apply_hub apply -f "$ROOT/deploy/demo/postgres.yaml" >/dev/null
  apply_hub rollout status statefulset/poddy-postgres --timeout=300s
fi

if ! secret_exists "$HUB_CONTEXT" "$HUB_NS" poddy-ssh-ca; then
  ssh-keygen -q -t ed25519 -N "" -C poddy-demo-ca -f "$TMP/ca"
  kubectl --context "$HUB_CONTEXT" -n "$HUB_NS" create secret generic poddy-ssh-ca \
    --from-file=ssh-ca-key="$TMP/ca" >/dev/null
fi
CA_KEY="$(secret_value "$HUB_CONTEXT" "$HUB_NS" poddy-ssh-ca ssh-ca-key)"
[ -n "$CA_KEY" ] || fail "could not read SSH CA"
helm_adopt_secret "$HUB_CONTEXT" "$HUB_NS" poddy poddy-ssh-ca

if ! secret_exists "$HUB_CONTEXT" "$HUB_NS" poddy-ssh-host-key; then
  ssh-keygen -q -t ed25519 -N "" -C poddy-demo-host -f "$TMP/host_key"
  kubectl --context "$HUB_CONTEXT" -n "$HUB_NS" create secret generic poddy-ssh-host-key \
    --from-file=ssh_host_ed25519_key="$TMP/host_key" >/dev/null
fi
helm_adopt_secret "$HUB_CONTEXT" "$HUB_NS" poddy poddy-ssh-host-key

OIDC_SESSION_KEY="$(secret_value "$HUB_CONTEXT" "$HUB_NS" poddy-oidc oidc-session-key || true)"
[ -n "$OIDC_SESSION_KEY" ] || OIDC_SESSION_KEY="$(openssl rand -hex 32)"
kubectl --context "$HUB_CONTEXT" -n "$HUB_NS" create secret generic poddy-oidc \
  --from-literal=oidc-client-id=poddy \
  --from-literal=oidc-client-secret=poddy-secret \
  --from-literal=oidc-session-key="$OIDC_SESSION_KEY" \
  --dry-run=client -o yaml | apply_hub apply -f - >/dev/null

EXTERNAL_AUTH_KEY="$(secret_value "$HUB_CONTEXT" "$HUB_NS" poddy-external-auth-config external-auth-key || true)"
[ -n "$EXTERNAL_AUTH_KEY" ] || EXTERNAL_AUTH_KEY="$(openssl rand -hex 32)"
kubectl --context "$HUB_CONTEXT" -n "$HUB_NS" create secret generic poddy-external-auth-config \
  --from-literal=external-auth-key="$EXTERNAL_AUTH_KEY" \
  --dry-run=client -o yaml | apply_hub apply -f - >/dev/null

# One agent signing key for every cluster so a workspace in any region can call
# the hub with its short-lived workspace credential.
AGENT_KEY="$(secret_value "$HUB_CONTEXT" "$HUB_NS" poddy-agent agent-key || true)"
[ -n "$AGENT_KEY" ] || AGENT_KEY="$(openssl rand -hex 32)"

if ! secret_exists "$HUB_CONTEXT" "$HUB_NS" poddy-desktop; then
  kubectl --context "$HUB_CONTEXT" -n "$HUB_NS" create secret generic poddy-desktop \
    --from-literal=desktop-secret="$(openssl rand -hex 32)" >/dev/null
fi

if ! secret_exists "$HUB_CONTEXT" "$HUB_NS" minio-credentials; then
  kubectl --context "$HUB_CONTEXT" -n "$HUB_NS" create secret generic minio-credentials \
    --from-literal=root-user=minioadmin \
    --from-literal=root-password=minioadmin >/dev/null
fi
MINIO_USER="$(secret_value "$HUB_CONTEXT" "$HUB_NS" minio-credentials root-user)"
MINIO_PASSWORD="$(secret_value "$HUB_CONTEXT" "$HUB_NS" minio-credentials root-password)"
kubectl --context "$HUB_CONTEXT" -n "$HUB_NS" create secret generic poddy-backup \
  --from-literal=access-key="$MINIO_USER" \
  --from-literal=secret-key="$MINIO_PASSWORD" \
  --dry-run=client -o yaml | apply_hub apply -f - >/dev/null

EU_REGION_KEY="$(secret_value "$EU_CONTEXT" "$EU_NS" poddy-eu-region-key region-key || true)"
US_REGION_KEY="$(secret_value "$US_CONTEXT" "$US_NS" poddy-us-region-key region-key || true)"
[ -n "$EU_REGION_KEY" ] || EU_REGION_KEY="$(openssl rand -hex 32)"
[ -n "$US_REGION_KEY" ] || US_REGION_KEY="$(openssl rand -hex 32)"
helm_adopt_secret "$EU_CONTEXT" "$EU_NS" poddy-eu poddy-eu-region-key
helm_adopt_secret "$US_CONTEXT" "$US_NS" poddy-us poddy-us-region-key

for ctx_ns in "${EU_CONTEXT}:${EU_NS}" "${US_CONTEXT}:${US_NS}"; do
  ctx="${ctx_ns%%:*}"; ns="${ctx_ns#*:}"
  kubectl --context "$ctx" -n "$ns" create secret generic poddy-ssh-ca \
    --from-literal=ssh-ca-key="$CA_KEY" \
    --dry-run=client -o yaml | kubectl --context "$ctx" -n "$ns" apply -f - >/dev/null
done

log "Dex, MinIO and Gitea"
sed -e "s/__DEMO_HOST__/${HOST}/g" -e "s/__PORTAL_PORT__/${HUB_PORT}/g" -e "s/__DEX_PORT__/${DEX_PORT}/g" -e "s/__GITEA_PORT__/${GITEA_PORT}/g" \
  "$ROOT/deploy/demo/dex.yaml" | apply_hub apply -f - >/dev/null
apply_hub rollout restart deploy/dex >/dev/null
apply_hub apply -f "$ROOT/deploy/demo/minio.yaml" >/dev/null
sed -e "s/__DEMO_HOST__/${HOST}/g" -e "s/__GITEA_PORT__/${GITEA_PORT}/g" "$ROOT/deploy/demo/gitea.yaml" | apply_hub apply -f - >/dev/null
apply_hub rollout status deploy/dex --timeout=180s
apply_hub rollout status deploy/minio --timeout=300s
apply_hub rollout status deploy/gitea --timeout=300s

for i in $(seq 1 60); do
  curl -fsS "http://${HOST}:${GITEA_PORT}/api/healthz" >/dev/null 2>&1 && break
  [ "$i" = "60" ] && fail "Gitea did not become reachable on ${HOST}:${GITEA_PORT}"
  sleep 2
done

if ! apply_hub exec deploy/gitea -- su-exec git gitea admin user list --config /data/gitea/conf/app.ini 2>/dev/null | grep -q "${GITEA_ADMIN_USER}"; then
  apply_hub exec deploy/gitea -- su-exec git gitea admin user create --admin \
    --username "$GITEA_ADMIN_USER" \
    --password "$GITEA_ADMIN_PASSWORD" \
    --email "$GITEA_ADMIN_EMAIL" \
    --must-change-password=false \
    --config /data/gitea/conf/app.ini >/dev/null
fi

ensure_gitea_dex_auth

GITEA_API="http://${HOST}:${GITEA_PORT}/api/v1"
EXISTING_APP_ID="$(curl -fsS -u "${GITEA_ADMIN_USER}:${GITEA_ADMIN_PASSWORD}" \
  "${GITEA_API}/user/applications/oauth2" | jq -r '.[]? | select(.name == "poddy") | .id' | head -n1 || true)"
if [ -n "$EXISTING_APP_ID" ]; then
  curl -fsS -u "${GITEA_ADMIN_USER}:${GITEA_ADMIN_PASSWORD}" \
    -X DELETE "${GITEA_API}/user/applications/oauth2/${EXISTING_APP_ID}" >/dev/null || true
fi
APP_JSON="$(curl -fsS -u "${GITEA_ADMIN_USER}:${GITEA_ADMIN_PASSWORD}" \
  -H 'Content-Type: application/json' \
  -X POST "${GITEA_API}/user/applications/oauth2" \
  -d "{\"name\":\"poddy\",\"redirect_uris\":[\"http://${HOST}:${HUB_PORT}/external-auth/gitea/callback\"],\"confidential_client\":true}")"
GITEA_CLIENT_ID="$(jq -r '.client_id' <<<"$APP_JSON")"
GITEA_CLIENT_SECRET="$(jq -r '.client_secret' <<<"$APP_JSON")"
if [ -z "$GITEA_CLIENT_ID" ] || [ "$GITEA_CLIENT_ID" = "null" ] || \
   [ -z "$GITEA_CLIENT_SECRET" ] || [ "$GITEA_CLIENT_SECRET" = "null" ]; then
  fail "could not create Gitea OAuth2 application: $APP_JSON"
fi
kubectl --context "$HUB_CONTEXT" -n "$HUB_NS" create secret generic poddy-external-auth-config \
  --from-literal=external-auth-key="$EXTERNAL_AUTH_KEY" \
  --from-literal=provider-gitea-client-secret="$GITEA_CLIENT_SECRET" \
  --dry-run=client -o yaml | apply_hub apply -f - >/dev/null

log "workspace templates"
helm_hub upgrade --install poddy-templates "$ROOT/deploy/helm/poddy-templates" \
  -n "$HUB_NS" -f "$ROOT/deploy/demo/templates-values.yaml" --wait --timeout 5m
helm_eu upgrade --install poddy-templates "$ROOT/deploy/helm/poddy-templates" \
  -n "$EU_WS_NS" -f "$ROOT/deploy/demo/templates-values.yaml" --wait --timeout 5m
helm_us upgrade --install poddy-templates "$ROOT/deploy/helm/poddy-templates" \
  -n "$US_WS_NS" -f "$ROOT/deploy/demo/templates-values.yaml" --wait --timeout 5m

if [ "$RESET_RBAC" = "1" ]; then
  apply_hub delete configmap poddy-rbac --ignore-not-found >/dev/null
fi

HUB_VALUES="$TMP/hub-values.yaml"
cat > "$HUB_VALUES" <<EOF
auth:
  token: "${TOKEN}"
  tokenAdmin: true
bastion:
  enabled: true
backup:
  enabled: true
  helperImage: docker.io/library/busybox:1.36
  s3:
    endpoint: minio.poddy-system.svc.cluster.local:9000
    region: us-east-1
    bucket: poddy-backups
    prefix: poddy-backups
    useSSL: false
    existingSecret: poddy-backup
    accessKeyKey: access-key
    secretKeyKey: secret-key
createWorkspaceNamespace: false
database:
  autoMigrate: true
  url: "${DATABASE_URL}"
defaultTemplate: base
desktop:
  existingSecret: poddy-desktop
externalAuth:
  url: http://poddy.poddy-system.svc.cluster.local
  redirectBase: http://${HOST}:${HUB_PORT}
  existingSecret: poddy-external-auth-config
  keyKey: external-auth-key
  providers:
    - id: gitea
      type: gitea
      displayName: Gitea
      clientId: "${GITEA_CLIENT_ID}"
      existingSecret: poddy-external-auth-config
      clientSecretKey: provider-gitea-client-secret
      authUrl: http://${HOST}:${GITEA_PORT}/login/oauth/authorize
      tokenUrl: http://gitea-http.poddy-system.svc.cluster.local:3000/login/oauth/access_token
      regex: '^(https?://)?${HOST}:${GITEA_PORT}(/.*)?'
      scopes: [read:user, write:repository]
      env: [GITEA_TOKEN]
fullnameOverride: poddy
http:
  service:
    nodePort: ${HUB_PORT}
    port: 80
    type: NodePort
image:
  pullPolicy: IfNotPresent
  repository: ${IMAGE_REPO}
  tag: ${IMAGE_TAG}
metrics:
  enabled: true
oidc:
  emailClaim: email
  enabled: true
  existingSecret: poddy-oidc
  groupsClaim: groups
  issuer: http://${HOST}:${DEX_PORT}/dex
  redirectUrl: http://${HOST}:${HUB_PORT}/oidc/callback
  scopes: openid,profile,email,groups
  sessionTtl: 12h
  usernameClaim: preferred_username
rbac:
  admins:
    - admin@example.com
    - ops@example.com
  create: true
  createConfigMap: true
  extraRules:
    - apiGroups:
        - ""
      resources:
        - pods
      verbs:
        - update
        - patch
  teams:
    backend:
      members:
        - alice@example.com
        - bob@example.com
    frontend:
      members:
        - carol@example.com
  templates:
    go:
      owners:
        - dev@example.com
      teams: []
      users:
        - dave@example.com
    gitea:
      teams: []
      users:
        - admin@example.com
        - ops@example.com
        - dev@example.com
        - alice@example.com
        - bob@example.com
        - carol@example.com
        - dave@example.com
        - erin@example.com
regions:
  - default: true
    displayName: Europe
    edgeUrl: http://${HOST}:${EU_PORT}
    key: ${EU_REGION_KEY}
    lat: 50.1109
    lon: 8.6821
    name: eu
  - displayName: United States
    edgeUrl: http://${HOST}:${US_PORT}
    key: ${US_REGION_KEY}
    lat: 39.0438
    lon: -77.4874
    name: us
replicaCount: 1
ssh:
  agent:
    key: ${AGENT_KEY}
  enabled: true
  hostKeySecretKey: ssh_host_ed25519_key
  publicHost: ${HOST}
  publicPort: ${SSH_PORT}
  requireAgent: false
  service:
    nodePort: ${SSH_PORT}
    port: 2222
    type: NodePort
workspaceNamespace: ${HUB_NS}
EOF

log "hub"
HUB_STATUS="$(helm_hub status poddy -n "$HUB_NS" 2>/dev/null | awk '/^STATUS:/ {print $2}' || true)"
case "$HUB_STATUS" in
  pending-*) helm_hub rollback poddy -n "$HUB_NS" >/dev/null 2>&1 || true ;;
esac
helm_hub upgrade --install poddy "$ROOT/deploy/helm/poddy" \
  -n "$HUB_NS" -f "$HUB_VALUES" --wait --timeout 10m
apply_hub rollout status deploy/poddy --timeout=300s

for region in eu us; do
  if [ "$region" = "eu" ]; then
    ctx="$EU_CONTEXT"; ns="$EU_NS"; ws_ns="$EU_WS_NS"; port="$EU_PORT"; key_value="$EU_REGION_KEY"
  else
    ctx="$US_CONTEXT"; ns="$US_NS"; ws_ns="$US_WS_NS"; port="$US_PORT"; key_value="$US_REGION_KEY"
  fi
  VALUES="$TMP/${region}-values.yaml"
  cat > "$VALUES" <<EOF
auth:
  token: region-internal
  tokenAdmin: false
createWorkspaceNamespace: false
defaultTemplate: base
fullnameOverride: poddy-${region}
http:
  service:
    nodePort: ${port}
    type: NodePort
image:
  pullPolicy: IfNotPresent
  repository: ${IMAGE_REPO}
  tag: ${IMAGE_TAG}
backup:
  enabled: true
  helperImage: docker.io/library/busybox:1.36
  s3:
    endpoint: ${HOST}:${MINIO_PORT}
    region: us-east-1
    bucket: poddy-backups
    prefix: poddy-backups
    useSSL: false
    existingSecret: poddy-backup
    accessKeyKey: access-key
    secretKeyKey: secret-key
networkPolicy:
  workspace:
    egress:
      allowedCIDRs:
        - ${HOST}/32
regionManager:
  enabled: true
  hubUrl: http://${HOST}:${HUB_PORT}
  key: ${key_value}
  name: ${region}
replicaCount: 1
ssh:
  agent:
    key: ${AGENT_KEY}
  ca:
    existingSecret: poddy-ssh-ca
  enabled: true
  publicHost: ${HOST}
  publicPort: ${SSH_PORT}
  service:
    type: ClusterIP
workspaceNamespace: ${ws_ns}
EOF
  kubectl --context "$ctx" -n "$ns" create secret generic poddy-backup \
    --from-literal=access-key="$MINIO_USER" \
    --from-literal=secret-key="$MINIO_PASSWORD" \
    --dry-run=client -o yaml | kubectl --context "$ctx" -n "$ns" apply -f - >/dev/null
  log "region ${region}"
  helm --kube-context "$ctx" upgrade --install "poddy-${region}" "$ROOT/deploy/helm/poddy" \
    -n "$ns" -f "$VALUES" --wait --timeout 10m
  kubectl --context "$ctx" -n "$ns" rollout status "deploy/poddy-${region}" --timeout=300s
done

if [ "$VERIFY" = "1" ]; then
  log "waiting for /readyz"
  READY=0
  for _ in $(seq 1 120); do
    if [ "$(curl -sS -o /dev/null -w '%{http_code}' "http://${HOST}:${HUB_PORT}/readyz" 2>/dev/null || true)" = "200" ]; then
      READY=1
      break
    fi
    sleep 2
  done
  [ "$READY" = "1" ] || fail "hub /readyz did not become ready"
  curl -fsS "http://${HOST}:${HUB_PORT}/readyz" >/dev/null

  log "waiting for region tunnels"
  REGIONS_JSON=""
  for _ in $(seq 1 120); do
    REGIONS_JSON="$(curl -fsS -H "Authorization: Bearer ${TOKEN}" "http://${HOST}:${HUB_PORT}/api/regions" 2>/dev/null || true)"
    if [ -n "$REGIONS_JSON" ] && jq -e 'length >= 2 and (map(select(.available == true)) | length) >= 2' <<<"$REGIONS_JSON" >/dev/null 2>&1; then
      break
    fi
    sleep 2
  done
  jq -e 'length >= 2 and (map(select(.available == true)) | length) >= 2' <<<"$REGIONS_JSON" >/dev/null 2>&1 || {
    echo "$REGIONS_JSON" >&2
    fail "regions did not become available"
  }
  echo "$REGIONS_JSON" | jq -c '.[] | {name, available, edgeUrl}'

  if [ "$CREATE_WORKSPACES" = "1" ]; then
    STAMP="$(date +%H%M%S)"
    for region in eu us; do
      requested="full-${region}-${STAMP}"
      log "creating workspace ${requested} in ${region}"
      created="$(curl -fsS -X POST "http://${HOST}:${HUB_PORT}/api/workspaces" \
        -H "Authorization: Bearer ${TOKEN}" \
        -H 'Content-Type: application/json' \
        -d "{\"name\":\"${requested}\",\"template\":\"base\",\"region\":\"${region}\"}")"
      ws="$(jq -r '.name // empty' <<<"$created")"
      [ -n "$ws" ] || fail "workspace create response has no name: $created"
      for _ in $(seq 1 150); do
        phase="$(curl -fsS -H "Authorization: Bearer ${TOKEN}" \
          "http://${HOST}:${HUB_PORT}/api/workspaces/${ws}" 2>/dev/null | jq -r '.phase // empty' || true)"
        [ "$phase" = "Running" ] && break
        [ "$phase" = "Failed" ] && fail "workspace ${ws} failed"
        sleep 2
      done
      [ "$phase" = "Running" ] || fail "workspace ${ws} did not reach Running"
    done
  fi
fi

ENV_FILE="${STATE_DIR}/poddy-full-multi-region.env"
mkdir -p "$STATE_DIR"
cat > "$ENV_FILE" <<EOF
DEMO_HOST=${HOST}
PORTAL_URL=http://${HOST}:${HUB_PORT}
PORTAL_TOKEN=${TOKEN}
DEX_URL=http://${HOST}:${DEX_PORT}/dex
GITEA_URL=http://${HOST}:${GITEA_PORT}
GITEA_ADMIN_USER=${GITEA_ADMIN_USER}
GITEA_ADMIN_PASSWORD=${GITEA_ADMIN_PASSWORD}
MINIO_URL=http://${HOST}:${MINIO_CONSOLE_PORT}
MINIO_USER=${MINIO_USER}
MINIO_PASSWORD=${MINIO_PASSWORD}
EU_EDGE_URL=http://${HOST}:${EU_PORT}
US_EDGE_URL=http://${HOST}:${US_PORT}
SSH_HOST=${HOST}
SSH_PORT=${SSH_PORT}
EOF

cat <<EOF

Full-experience multi-region demo is ready.

  Portal:        http://${HOST}:${HUB_PORT}
  Dex:           http://${HOST}:${DEX_PORT}/dex
  Gitea:         http://${HOST}:${GITEA_PORT}
  MinIO console: http://${HOST}:${MINIO_CONSOLE_PORT}
  Region eu:     http://${HOST}:${EU_PORT}
  Region us:     http://${HOST}:${US_PORT}
  SSH:           ${HOST}:${SSH_PORT}

  Dex users:     admin/admin, dev/poddy, alice/alice, ops/ops,
                 bob/bob, carol/carol, dave/dave, erin/erin
  Gitea admin:   ${GITEA_ADMIN_USER} / ${GITEA_ADMIN_PASSWORD}
  MinIO console: ${MINIO_USER} / ${MINIO_PASSWORD}
  Portal token:  ${ENV_FILE}

  Cleanup:       CLEANUP=1 ./deploy/demo/multi-region.sh
                 CLEANUP=1 DELETE_CLUSTERS=1 ./deploy/demo/multi-region.sh

EOF
