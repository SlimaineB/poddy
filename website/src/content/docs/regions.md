---
title: "Regions"
description: "Run a central hub with isolated region managers connected by outbound tunnels."
---

A multi-region deployment uses one central hub and one region manager per
Kubernetes cluster. The hub owns authentication, RBAC, users, templates, the
workspace list, the UI, and external auth tokens. Each region manager owns the
Kubernetes API connection, workspace StatefulSets, PVCs, legacy stopped-state ConfigMap,
terminal and desktop IDE proxying, and the outbound region tunnel.

```text
Browser ──► central hub ── signed identity ──► region tunnel (eu) ──► region manager ──► pods
                       ├─ signed identity ──► region tunnel (us) ──► region manager ──► pods
                       └─ 307 + signed ticket ──► edge (eu) ──► region manager ──► pods

region manager ── outbound WSS ──► central hub
```

Each region manager opens an outbound WebSocket tunnel to the hub, so the hub
does not need inbound access to the region cluster and no VPN peering is
required. The hub sends `X-Poddy-Region-Identity`, an HMAC-signed short-lived
identity (2 minutes) containing the user and admin flag. Region managers reject
every untrusted request, including direct browser requests without the
signature. Workspace operations, logs, SSH details, desktop tickets, and
external-auth workspace callbacks are routed by the hub, and SSH public keys are
replicated from the hub registry to every region.

For low-latency browser IDE, terminal, port, and desktop traffic, configure a
public `edgeUrl` on the region. The hub still owns login, authorization, the
workspace list, and ticket issuance. It redirects the user to the regional edge
with a signed, short-lived, workspace-scoped ticket. The edge verifies that
ticket locally and talks to the workspace without relaying bytes through the
hub. Regions without `edgeUrl` keep using the tunnel fallback.

## What lives where

| Component | Central hub | Region manager |
|-----------|-------------|----------------|
| OIDC login, sessions, RBAC, teams, users | Yes | No |
| Template catalog and access rules | Yes | No |
| Workspace list and UI | Yes | No |
| Workspace pods, PVCs, stopped state | No | Yes |
| SSH endpoint | Yes (in the portal) | No |
| PostgreSQL control plane and audit | Yes | No (uses hub) |
| Access grants, presence, and quotas | Yes (PostgreSQL) | Proxied to hub |
| Region key and signed identity | Verifies region keys | Trusts hub signature |
| Outbound tunnel to hub | Accepts | Opens |
| Public regional edge (optional) | Issues edge tickets | Serves IDE/terminal/ports/desktop |

Region managers do not need OIDC. They only accept requests signed by the hub,
or a signed workspace-scoped edge ticket on the data-plane paths. Do not expose
the region manager control-plane API without protection; the hub is the only
public control-plane entry point. When using a regional edge, expose only the
dedicated edge hostname and restrict it to `/ws` and the workspace data-plane
paths from your ingress if possible.

### Network requirements

- Hub ingress: HTTPS/WSS `443` from users and from region managers. The ingress
  must forward WebSocket upgrades for `/api/internal/region/tunnel`.
- Region manager egress: HTTPS/WSS to `regionManager.hubUrl`.
- Optional regional edge ingress: HTTPS/WSS `443` from users for `/ws` and
  `/api/workspaces/*`. The ingress must forward WebSocket upgrades for `/ws`.
- No hub-to-region inbound path and no VPN peering are required.
- No region SSH endpoint, load balancer, peering, or inbound firewall rule is
  required. Users connect to the hub SSH endpoint for every workspace.

Tunnel sessions live in the hub process. With multiple hub replicas, each owner
publishes a Kubernetes Lease and other replicas forward SSH and API streams to
it over the internal agent port, so no sticky routing is required.

## High availability

The hub and the region managers can both run multiple replicas. The hub is
stateless apart from signed cookies, signed tickets, tunnel ownership, and
PostgreSQL. Region managers are stateless apart from their outbound tunnel
sessions; workspaces, PVCs, and their pods are owned by Kubernetes.

- **Hub replicas**: set `replicaCount` above one. The chart adds a
  `topologySpreadConstraints` entry when none is configured, creates the portal
  PDB, and routes SSH and region API traffic to the replica that owns the
  tunnel.
- **Stable keys**: every hub replica must use the same OIDC session key,
  desktop ticket key, SSH host key, SSH CA, and agent HMAC key. Use Secrets
  (`oidc.existingSecret`, `desktop.existingSecret`,
  `ssh.existingHostKeySecret`, `ssh.ca.existingSecret`) instead of generated
  values when you scale. The agent key Secret is created once by the chart and
  reused by all replicas.
- **Region replicas**: set `replicaCount` above one on the region release too.
  Each replica opens its own outbound tunnel. The hub picks a live session and
  forwards region requests to the tunnel owner, so no sticky load balancer is
  needed. For workspace SSH, the tunnel owner forwards the stream to the
  replica that owns the workspace agent session through the internal agent
  port; port-forward is only a fallback when the agent is down.
- **Shared SSH CA**: the hub and every region must mount the same
  `ssh.ca.existingSecret`. Otherwise the hub signs a certificate that the
  region workspace does not trust.
- **Shared agent key**: the hub and every region must use the same
  `ssh.agent.existingSecret` (key `agent-key`). Region managers sign workspace
  agent tokens; the hub verifies them when the CLI refreshes credentials.
- **PostgreSQL**: the chart does not make PostgreSQL highly available. Use a
  managed database or a PostgreSQL operator with backups and failover; the hub
  replicas only provide application HA.
- **Edge**: a regional edge removes the hub from browser IDE, terminal, port,
  and desktop data paths. There is no automatic edge failover. To force the
  tunnel path during an edge outage, remove `edgeUrl` from the region entry
  and restart the hub.

With `replicaCount: 3` and a region entry, create the hub and at least one
region in the same kind lab described below to test Leases, cross-replica
forwarding, and the edge redirect.

## Add a region

The example adds a region named `eu` in its own Kubernetes cluster or namespace.
Use a unique region name, a unique shared key, and a dedicated workspace
namespace.

### 1. Create namespaces

```bash
kubectl create namespace poddy-eu
kubectl create namespace poddy-eu-workspaces
```

The region manager release lives in `poddy-eu`; workspaces live in
`poddy-eu-workspaces`. Set `createWorkspaceNamespace: false` and create the
workspace namespace yourself so `helm uninstall` cannot delete it.

### 2. Generate the shared region key

The same key must exist in the hub region entry and in the region manager
Secret. Generate one key per region:

```bash
REGION_KEY="$(openssl rand -hex 32)"

kubectl -n poddy-eu create secret generic poddy-eu-region-key \
  --from-literal=region-key="$REGION_KEY"
```

Keep `$REGION_KEY` for the hub step. Do not reuse a key across regions.

### 3. Create the region manager values

Save as `values-eu.yaml`. Replace the image tag, hub URL, and public SSH
endpoint with your values.

```yaml
fullnameOverride: poddy-eu
replicaCount: 1

image:
  repository: ghcr.io/slimaineb/poddy
  tag: sha-269a643
  pullPolicy: IfNotPresent

# Region managers do not use this token for user login. The chart still
# requires an auth token or an existing secret when OIDC is disabled.
auth:
  token: region-internal
  tokenAdmin: false

regionManager:
  enabled: true
  name: eu
  # Public hub URL. The region manager opens an outbound WSS tunnel to it.
  hubUrl: https://poddy.example.com
  existingSecret: poddy-eu-region-key
  keyKey: region-key

workspaceNamespace: poddy-eu-workspaces
createWorkspaceNamespace: false

rbac:
  create: true
  createConfigMap: false
  # Required by workspace schedules in current charts, which update the
  # schedule annotation on the workspace Pod. Remove this once the chart Role
  # includes pods update/patch.
  extraRules:
    - apiGroups: [""]
      resources: ["pods"]
      verbs: ["update", "patch"]

defaultTemplate: base

ssh:
  # The hub terminates SSH for every workspace. Keep this enabled in regions so
  # the shared CA is mounted, the workspace agent listener runs, and workspace
  # authorized_keys trusts hub-issued certificates. The chart does not create an
  # SSH Service or listener in a region manager, but it does expose the agent
  # Service. The region manager uses the agent tunnel for workspace SSH and
  # falls back to port-forward when the agent is down.
  enabled: true
  publicHost: ssh.hub.example.com
  publicPort: 2222
  agent:
    # Same HMAC key as the hub, so regional workspace agent tokens are accepted
    # by the central portal.
    existingSecret: poddy-agent-key
  ca:
    existingSecret: poddy-ssh-ca

# The hub uses the outbound tunnel. This Service is local to the region.
# To serve a regional edge, expose this Service (or an ingress in front of it)
# at the hostname used by the hub region entry's edgeUrl. There is no separate
# edge component to deploy.
http:
  service:
    type: ClusterIP
    port: 80

ingress:
  enabled: false

metrics:
  enabled: false
```

`hubUrl` must be reachable from the region manager over outbound HTTPS/WSS. In
the same cluster it can be the hub ClusterIP Service; across clusters use the
public hub URL. The hub's `ssh.publicHost` and `ssh.publicPort` must point to
the endpoint users can reach, not to the internal `http` Service. On k3s, use
the node IP and the hub SSH NodePort. Set `replicaCount > 1` for region-manager HA; each
replica opens its own tunnel and the hub routes region requests to a live
tunnel owner, with Lease-based forwarding from other hub replicas.

### 4. Install the region manager

```bash
helm upgrade --install poddy-eu oci://ghcr.io/slimaineb/charts/poddy \
  --version 0.1.10 \
  -n poddy-eu \
  -f values-eu.yaml \
  --wait
```

The region manager Service is named `poddy-eu` by default when
`fullnameOverride: poddy-eu` is set. It does not need to be reachable from the
hub; the region manager connects outbound to `regionManager.hubUrl`.

### 5. Register the region on the hub

The hub reads a `regions.yaml` file from a Secret. The recommended production
setup uses `regionsExistingSecret`:

```bash
kubectl -n poddy-system create secret generic poddy-regions \
  --from-file=regions.yaml=regions.yaml
```

`regions.yaml`:

```yaml
regions:
  - name: eu
    displayName: Europe
    # Must match regionManager.key in the eu region.
    key: <REGION_KEY>
    # Optional regional edge for browser IDE, terminal, ports, and desktop.
    edgeUrl: https://edge.eu.example.com
    # Legacy sshHost/sshPort fields are ignored; SSH always uses the hub.
    lat: 50.1109
    lon: 8.6821
    default: true
```

`lat` and `lon` are optional coordinates for the World map view. Regions
without them fall back to coordinates based on the region name, then to
`0, 0`. Set `default: true` on exactly one region; it is used when the UI or API
does not specify a region.

Hub values:

```yaml
database:
  existingSecret: poddy-database
  urlKey: database-url
  autoMigrate: true

regionsExistingSecret: poddy-regions
regionsKey: regions.yaml
```

The hub needs PostgreSQL; create `poddy-database` in the hub namespace. Region
managers do not need database credentials and use the hub control plane.

If the hub also hosts local workspaces (no regions), add the same
`rbac.extraRules` shown in the region values so schedules can update Pod
annotations.

If you manage regions directly in Helm values instead, set `regions` and let
the chart create the Secret:

```yaml
regions:
  - name: eu
    displayName: Europe
    key: <REGION_KEY>
    edgeUrl: https://edge.eu.example.com
    lat: 50.1109
    lon: 8.6821
    default: true
```

`url` is optional. Omit it for tunnel-only routing. If set, the hub falls back
to direct HTTP when the tunnel is down; that fallback still requires a network
path from the hub to the region.

### 6. Upgrade the hub

```bash
helm upgrade --install poddy oci://ghcr.io/slimaineb/charts/poddy \
  --version 0.1.10 \
  -n poddy-system \
  -f values-hub.yaml \
  --wait
```

When using `regions` values, the chart adds a checksum annotation and the hub
rolls automatically. When using `regionsExistingSecret`, the Secret is mounted
as a file and is not checksummed; restart the hub after changing it:

```bash
kubectl -n poddy-system rollout restart deployment/poddy
```

### 7. Verify

```bash
kubectl -n poddy-eu get pods
kubectl -n poddy-system logs deployment/poddy --tail=50
```

The hub logs `central hub configured with N regions` and
`region tunnel connected: eu` when the region connects. Check the API:

```bash
curl -fsS http://<hub>/api/regions
```

The new region must show `"available": true`. In the UI, the region filter and
World map should list it. Create a workspace with that region selected and
confirm the pod appears in the region workspace namespace.

## Add a second region

Repeat the steps with a new name, namespace, key, SSH endpoint, and workspace
namespace. Keep the region names unique. For example, a local k3s deployment
can simulate two regions on one node:

| Region | Release | Region namespace | Workspace namespace | SSH endpoint (hub) |
|--------|---------|------------------|---------------------|---------------------|
| `eu` | `poddy-eu` | `poddy-eu` | `poddy-eu-workspaces` | `172.29.74.141:30223` |
| `us` | `poddy-us` | `poddy-us` | `poddy-us-workspaces` | `172.29.74.141:30223` |

The hub remains exposed on its own NodePort or ingress, for example
`http://172.29.74.141:30081`. Region portal Services stay `ClusterIP`; the hub
SSH NodePort or load balancer is the only SSH endpoint.

## Test HA and regions locally with kind

One kind cluster is enough to exercise the real routing model: a three-replica
hub, one region manager, PostgreSQL, and an optional edge. It tests application
replicas, Leases, cross-replica forwarding, stable tickets, and the edge
redirect. It does not test node loss or PostgreSQL failover.

Prerequisites: Docker, kind, kubectl, helm, Go, jq, curl, openssl, and
`ssh-keygen`.

### Cluster, images, and namespaces

```bash
export KUBECONFIG=/tmp/poddy-ha-kind.kubeconfig
export CLUSTER=poddy-ha-lab
export HUB=http://127.0.0.1:30080
export EDGE=http://127.0.0.1:30082

kind create cluster --name "$CLUSTER" --kubeconfig "$KUBECONFIG" --wait 300s

docker build -t poddy:lab .
docker pull ghcr.io/slimaineb/poddy-workspace-base:latest
docker pull docker.io/library/postgres:16-alpine
kind load docker-image --name "$CLUSTER" \
  poddy:lab \
  ghcr.io/slimaineb/poddy-workspace-base:latest \
  docker.io/library/postgres:16-alpine

kubectl create namespace poddy-system
kubectl create namespace poddy-workspaces
kubectl create namespace poddy-eu
kubectl create namespace poddy-eu-workspaces
```

Check that the cluster has a default StorageClass, because the PostgreSQL and
workspace PVCs depend on it. If it does not, install a provisioner such as
local-path before continuing.

### Secrets, including a shared SSH CA

```bash
export TOKEN="$(openssl rand -hex 32)"
export PGPASSWORD="$(openssl rand -hex 16)"
export REGION_KEY="$(openssl rand -hex 32)"
export AGENT_KEY="$(openssl rand -hex 32)"

kubectl -n poddy-system create secret generic poddy-auth \
  --from-literal=token="$TOKEN"
kubectl -n poddy-system create secret generic poddy-postgres \
  --from-literal=password="$PGPASSWORD"
kubectl -n poddy-system create secret generic poddy-database \
  --from-literal=database-url="postgres://poddy:${PGPASSWORD}@poddy-postgres:5432/poddy?sslmode=disable"
kubectl -n poddy-system create secret generic poddy-desktop \
  --from-literal=desktop-secret="$(openssl rand -hex 32)"
kubectl -n poddy-eu create secret generic poddy-eu-region-key \
  --from-literal=region-key="$REGION_KEY"

ssh-keygen -q -t ed25519 -N '' -f /tmp/poddy-ha-ca
ssh-keygen -q -t ed25519 -N '' -f /tmp/poddy-ha-host-key
for ns in poddy-system poddy-eu; do
  kubectl -n "$ns" create secret generic poddy-ssh-ca \
    --from-file=ssh-ca-key=/tmp/poddy-ha-ca
  kubectl -n "$ns" create secret generic poddy-agent-key \
    --from-literal=agent-key="$AGENT_KEY"
done
kubectl -n poddy-system create secret generic poddy-host-key \
  --from-file=ssh_host_ed25519_key=/tmp/poddy-ha-host-key
```

### PostgreSQL, templates, and the HA hub

```bash
kubectl apply -f deploy/demo/postgres.yaml
kubectl -n poddy-system rollout status statefulset/poddy-postgres --timeout=300s

helm upgrade --install poddy-templates deploy/helm/poddy-templates \
  -n poddy-eu-workspaces --wait --timeout 5m

helm upgrade --install poddy deploy/helm/poddy -n poddy-system \
  --set image.repository=poddy \
  --set image.tag=lab \
  --set image.pullPolicy=IfNotPresent \
  --set auth.existingSecret=poddy-auth \
  --set auth.tokenAdmin=true \
  --set database.existingSecret=poddy-database \
  --set replicaCount=3 \
  --set desktop.existingSecret=poddy-desktop \
  --set ssh.enabled=true \
  --set ssh.publicHost=127.0.0.1 \
  --set ssh.publicPort=30022 \
  --set ssh.existingHostKeySecret=poddy-host-key \
  --set ssh.ca.existingSecret=poddy-ssh-ca \
  --set ssh.agent.existingSecret=poddy-agent-key \
  --set workspaceNamespace=poddy-workspaces \
  --set createWorkspaceNamespace=false \
  --set-string regions[0].name=eu \
  --set-string regions[0].displayName=Europe \
  --set-string regions[0].key="$REGION_KEY" \
  --set-string regions[0].edgeUrl="$EDGE" \
  --set regions[0].default=true \
  --set regions[0].lat=50.1109 \
  --set regions[0].lon=8.6821 \
  --wait --timeout 10m
```

### Region manager and local ports

```bash
helm upgrade --install poddy-eu deploy/helm/poddy -n poddy-eu \
  --set fullnameOverride=poddy-eu \
  --set image.repository=poddy \
  --set image.tag=lab \
  --set image.pullPolicy=IfNotPresent \
  --set auth.token=region-internal \
  --set regionManager.enabled=true \
  --set regionManager.name=eu \
  --set regionManager.hubUrl=http://poddy.poddy-system.svc.cluster.local \
  --set regionManager.existingSecret=poddy-eu-region-key \
  --set workspaceNamespace=poddy-eu-workspaces \
  --set createWorkspaceNamespace=false \
  --set ssh.enabled=true \
  --set ssh.publicHost=127.0.0.1 \
  --set ssh.publicPort=30022 \
  --set ssh.ca.existingSecret=poddy-ssh-ca \
  --set ssh.agent.existingSecret=poddy-agent-key \
  --wait --timeout 10m
```

Run these in separate terminals:

```bash
kubectl -n poddy-system port-forward --address 127.0.0.1 svc/poddy 30080:80
kubectl -n poddy-eu port-forward --address 127.0.0.1 svc/poddy-eu 30082:80
kubectl -n poddy-system port-forward --address 127.0.0.1 svc/poddy-ssh 30022:2222
```

### Validate the control plane, tunnel, and HA

```bash
curl -fsS "$HUB/healthz"
curl -fsS -H "Authorization: Bearer $TOKEN" "$HUB/api/regions" | jq

curl -fsS -X POST "$HUB/api/workspaces" \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"name":"edge-lab","template":"base","region":"eu"}' | jq
kubectl -n poddy-eu-workspaces wait --for=condition=Ready \
  pod/poddy-edge-lab-0 --timeout=300s

KUBECONFIG="$KUBECONFIG" \
PODDY_PORTAL_URL="$HUB" \
PODDY_TOKEN="$TOKEN" \
REGION_NAME=eu \
./scripts/test-desktop-lab.sh
```

`test-desktop-lab.sh` creates a temporary workspace, requests a desktop
ticket, and tests desktop SSH through every hub replica, including replicas
that do not own the region tunnel.

Delete one portal pod and rerun the script to check that Leases and
cross-replica forwarding recover:

```bash
kubectl -n poddy-system delete pod \
  "$(kubectl -n poddy-system get pods -l poddy.io/component=portal \
     -o jsonpath='{.items[0].metadata.name}')"
kubectl -n poddy-system rollout status deploy/poddy --timeout=300s
```

### Validate the regional edge

```bash
curl -sS -D /tmp/poddy-edge-headers -o /dev/null \
  -H "Authorization: Bearer $TOKEN" \
  "$HUB/api/workspaces/edge-lab/code/"
grep -i '^HTTP/\|^location:' /tmp/poddy-edge-headers

curl -sS -L \
  -c /tmp/poddy-edge.cookies -b /tmp/poddy-edge.cookies \
  -H "Authorization: Bearer $TOKEN" \
  -o /tmp/poddy-edge.html \
  -w 'edge HTTP %{http_code}\n' \
  "$HUB/api/workspaces/edge-lab/code/"
```

The first request returns `307` with a `Location` on `$EDGE`. Following it
returns `200` and stores a `poddy_edge_code` cookie. The desktop payload should
also advertise the edge:

```bash
curl -fsS -X POST "$HUB/api/workspaces/edge-lab/desktop" \
  -H "Authorization: Bearer $TOKEN" > /tmp/poddy-desktop.json
python3 - <<'PY'
import base64, json, urllib.parse
url = json.load(open('/tmp/poddy-desktop.json'))['url']
raw = urllib.parse.parse_qs(urllib.parse.urlparse(url).query)['payload'][0]
raw += '=' * (-len(raw) % 4)
payload = json.loads(base64.urlsafe_b64decode(raw))
print(payload.get('transport'), payload.get('connectApi'))
print('connectTicket:', 'present' if payload.get('connectTicket') else 'missing')
PY
```

Expected: `portal http://127.0.0.1:30082` and `connectTicket: present`.
Remove `edgeUrl` from the region entry and restart the hub to test the tunnel
fallback; the payload then has an empty `connectApi`.

### Cleanup

```bash
helm uninstall poddy-eu -n poddy-eu
helm uninstall poddy -n poddy-system
helm uninstall poddy-templates -n poddy-eu-workspaces
kubectl delete -f deploy/demo/postgres.yaml
kind delete cluster --name "$CLUSTER"
rm -f "$KUBECONFIG" /tmp/poddy-ha-ca /tmp/poddy-ha-ca.pub \
  /tmp/poddy-ha-host-key /tmp/poddy-ha-host-key.pub
```

For a detailed internal runbook with troubleshooting, see
[`docs/internal/RUNBOOK-ha-multi-region-kind.md`](https://github.com/slimaineb/poddy/blob/main/docs/internal/RUNBOOK-ha-multi-region-kind.md).

## Rotate or remove a region

To rotate a region key:

1. Generate a new key and update the region Secret.
2. Update the hub `regions.yaml` entry with the same key.
3. Restart the region Deployment and the hub Deployment.

To remove a region, delete its entry from `regions.yaml`, restart the hub, then
uninstall the region release. Delete the region workspace namespace only after
you have deleted or migrated its workspaces. There is no automatic failover of
an existing workspace between regions; cross-region placement is explicit at
creation time.

## Troubleshooting

| Symptom | Check |
|---------|-------|
| `"available": false` | Region Service name, `url` in `regions.yaml`, NetworkPolicy, and hub logs. |
| `502` for a workspace | The owning region is unreachable or the region key does not match. |
| `403` from a region | `regionManager.key` and the hub region `key` differ, or the request did not come through the hub. |
| SSH connects to the wrong host | `ssh.publicHost`/`ssh.publicPort` on the hub must be the user-facing SSH endpoint, not the internal `http` Service. Region `sshHost`/`sshPort` fields are ignored. |
| Edge redirects to the wrong URL or port | `regions[].edgeUrl` must be reachable from the browser, not only from inside the cluster. |
| Edge returns `401` | The edge ticket expired, the region key differs, or the ticket is for another workspace/route. Reload the hub URL to get a new redirect. |
| Hub does not see a new region | Restart the hub after editing `regionsExistingSecret`; values-based `regions` roll automatically. |
| Region workspaces missing from PostgreSQL | The PostgreSQL mirror is configured on the hub only. Region managers own their workspace objects; use the hub API or region namespace for live state. |
