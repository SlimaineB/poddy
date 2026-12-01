---
title: "Headscale mesh"
description: "Replace the SSH bastion with a self-hosted WireGuard tailnet and DERP relays."
---

Poddy can run its SSH data plane on a WireGuard tailnet instead of a central
SSH bastion. Workspace agents join a self-hosted [Headscale](https://headscale.net/)
control server, users join the same tailnet, and SSH goes directly to
`ws-<workspace>` over WireGuard. When a direct path is unavailable, tsnet falls
back to DERP relays.

```text
laptop ──WireGuard/DERP──► poddy-agent (ws-demo) ──► 127.0.0.1:22
                                                workspace sshd
```

The portal is still the control plane: it stores users, keys and access rules,
but it no longer listens on port 2222 and the chart does not create an SSH
Service when `mesh.enabled=true`. The browser terminal continues to use the
Kubernetes/region API and is unaffected.

The desktop extension prefers the authenticated portal WebSocket
(`/api/desktop/ssh`) whenever the portal can dial the workspace. The portal
uses the region tunnel or Kubernetes port-forward, so remote clients do not
need to join the tailnet and avoid stale client-side netmaps. The extension
uses mesh only when the portal has no desktop dialer. Both modes use the same
VSIX; the portal selects the transport and the extension follows it.

## Install Headscale through the chart

Managed Headscale always uses PostgreSQL and mounts its key files from a Secret.
There is no SQLite or PVC mode. The chart also runs the Headscale embedded DERP
relay by default, so no Tailscale DERP service or external DERP container is
required. Tailscale's public DERP map is not loaded by default.

```yaml
mesh:
  headscale:
    enabled: true
    host: mesh.example.com
    ingressClassName: traefik
    tlsSecret: mesh-example-tls
    annotations:
      cert-manager.io/cluster-issuer: letsencrypt
    keys:
      existingSecret: poddy-headscale-keys
    database:
      host: postgres.example.internal
      port: 5432
      name: headscale
      user: headscale
      ssl: require
      existingSecret: poddy-headscale-db
  derp:
    embedded: true
    stunPort: 30347
    service:
      stunNodePort: 30347
  dex:
    enabled: true
    users:
      - email: admin@example.com
        password: change-me
```

Headscale must be reachable over HTTPS by workspaces and user laptops. Finish
the ingress/TLS setup before enabling the mesh data plane. The embedded DERP
TCP endpoint is served on the same HTTPS host; expose the STUN UDP port through
a LoadBalancer or a NodePort whose number equals `mesh.derp.stunPort`.

With `mesh.dex.enabled=true`, Dex runs in the same chart and is exposed under
`https://<mesh.headscale.host>/dex`. Headscale OIDC is configured automatically,
so there is no external identity-provider dependency. Prefer `passwordHash`
(bcrypt) over `password` for production; Helm can generate one locally:

```bash
htpasswd -bnBC 10 "" 'change-me' | tr -d ':\n'
```

## PostgreSQL-backed control plane

Managed Headscale always uses an external PostgreSQL database and mounts its key
files from a Secret. The chart never deploys PostgreSQL and never creates a
Headscale PVC or ReadWriteMany volume. Point `mesh.headscale.database` at
RDS/Cloud SQL in production, or an in-cluster PostgreSQL Service in the lab, and
set `mesh.headscale.keys.existingSecret`.

Headscale 0.29 keeps its node and IP allocation cache in memory. Running more
than one active replica against the same PostgreSQL database is not safe: each
replica allocates its own addresses, so nodes register with conflicting IPs and
the views diverge. The chart therefore runs exactly one Headscale pod and
rejects `mesh.headscale.replicas` values above `1`. PostgreSQL is the HA layer,
not multiple Headscale replicas.

For the portal, use two or more replicas. Portal HA is what keeps SSH and
terminal/WebSocket connections available during pod restarts; the mesh data
plane is peer-to-peer and does not need the control plane for established
sessions.

Before debugging a client that reports `peer offline`, verify the lab or
deployment really has one active Headscale:

```bash
kubectl -n poddy-system get deploy poddy-headscale \
  -o jsonpath='{.spec.replicas} {.status.readyReplicas}{"\n"}'
```

It must print `1 1`. A manual `kubectl scale` to `2` bypasses the chart guard;
both replicas then allocate different node addresses and return divergent node
lists, so clients can see the workspace as offline even while its agent is
connected. Scale back to `1` and restart the remaining pod before debugging the
mesh client.

```yaml
mesh:
  enabled: true
  derp:
    embedded: true
    stunPort: 30347
    service:
      stunNodePort: 30347
  headscale:
    host: mesh.example.com
    ingressClassName: nginx
    tlsSecret: mesh-example-tls
    keys:
      existingSecret: poddy-headscale-keys
    database:
      host: headscale-db.internal
      port: 5432
      name: headscale
      user: headscale
      ssl: verify-full
      existingSecret: poddy-headscale-db
      passwordKey: password
```

Generate two distinct key files once, create the Secret, and keep the files out
of version control:

```bash
docker run --rm ghcr.io/juanfont/headscale:v0.29.8 \
  generate private-key > noise_private.key
docker run --rm ghcr.io/juanfont/headscale:v0.29.8 \
  generate private-key > derp_server_private.key
kubectl -n poddy-system create secret generic poddy-headscale-keys \
  --from-file=noise_private.key \
  --from-file=derp_server_private.key
```

The chart always requires PostgreSQL and `mesh.headscale.keys.existingSecret`.
The bootstrap sidecar elects a leader through a Kubernetes Lease and creates
reusable preauth keys when `mesh.existingSecret` is empty, so it is safe and
idempotent. The chart refuses to render when the embedded DERP relay is disabled
and `mesh.derpUrls` is empty. The keys Secret must be in the release namespace
and is not managed by Helm, so create it out-of-band (or with your GitOps secret
tooling).

If you are moving an existing install from the old SQLite/PVC chart, copy the
existing key files out of the claim instead of generating new ones, otherwise
every node identity is invalidated:

```bash
kubectl -n poddy-system exec deploy/poddy-headscale -- \
  cat /var/lib/headscale/noise_private.key > noise_private.key
kubectl -n poddy-system exec deploy/poddy-headscale -- \
  cat /var/lib/headscale/derp_server_private.key > derp_server_private.key
kubectl -n poddy-system create secret generic poddy-headscale-keys \
  --from-file=noise_private.key \
  --from-file=derp_server_private.key
```

The chart no longer supports SQLite, a Headscale PVC, or ReadWriteMany storage,
and it does not convert SQLite data to PostgreSQL. Plan a maintenance window and
re-enroll nodes, or migrate the database with your own tooling. Do not run two
Headscale replicas to avoid the maintenance window; that corrupts IP
allocation.

Create the mesh preauth keys once if you disable the bootstrap sidecar and store
them in `mesh.existingSecret`:

```bash
kubectl -n poddy-system exec deploy/poddy-headscale -- headscale users create poddy
USER_ID=$(kubectl -n poddy-system exec deploy/poddy-headscale -- \
  headscale users list --name poddy -o json | jq -r '.[0].id')
kubectl -n poddy-system exec deploy/poddy-headscale -- \
  headscale preauthkeys create --user "$USER_ID" --reusable --expiration 720h
kubectl -n poddy-system create secret generic poddy-mesh \
  --from-literal=auth-key='hskey-auth-...' \
  --from-literal=client-auth-key='hskey-auth-...'
```

The Secret must contain `noise_private.key` and, when the embedded DERP relay is
enabled, `derp_server_private.key`. Back up PostgreSQL and the keys Secret
together.

### Surviving control-plane restarts

A Headscale restart briefly interrupts new node enrollment, but established
WireGuard paths and existing SSH sessions keep working. The embedded DERP relay
shares the Headscale pod, so a restart drops DERP-relayed connections; use an
external DERP relay for production (`mesh.derp.embedded=false` plus
`mesh.derpUrls`) if you need relayed sessions to survive a control-plane
restart.

Workspace agents keep their tsnet identity on the workspace volume
(`/var/lib/poddy-mesh/.poddy/tsnet`, or `<workspace>/.poddy/tsnet` without a
sidecar), so a restarted pod re-enrolls as the same Headscale node instead of
leaving a dead duplicate. A lost control-plane connection no longer kills live
sessions immediately: the agent waits `mesh.agentUnhealthyTimeout` (default
`10m`) before it exits and lets Kubernetes restart it.

## Create the workspace auth key

```bash
kubectl -n poddy-system exec deploy/poddy-headscale -- \
  headscale users create poddy
USER_ID=$(kubectl -n poddy-system exec deploy/poddy-headscale -- \
  headscale users list --name poddy -o json | jq -r '.[0].id')
kubectl -n poddy-system exec deploy/poddy-headscale -- \
  headscale preauthkeys create --user "$USER_ID" --reusable --expiration 720h
```

Enable the mesh with that key:

```bash
helm upgrade poddy ./deploy/helm/poddy -n poddy-system \
  --reuse-values \
  --set mesh.enabled=true \
  --set mesh.authKey=hskey-auth-...
```

By default `poddy-agent` runs in the workspace container. Set
`mesh.agent.sidecar=true` to keep it isolated; custom workspace images must
include `/usr/local/bin/poddy-agent` for the default mode.

When a region uses the hub's Headscale, set `mesh.controlNamespace` to the hub
namespace so workspace egress can reach the control plane:

```bash
helm upgrade poddy-eu ./deploy/helm/poddy -n poddy-eu \
  --reuse-values \
  --set mesh.controlNamespace=poddy-system
```

Existing workspaces must be stopped and started so their workspace container
receives the new `PODDY_MESH_*` environment variables.

## Join users

Desktop VS Code and Cursor do not require users to install Tailscale. When the
portal can dial the workspace, the Poddy VSIX uses the authenticated portal
WebSocket as `ProxyCommand`; the portal reaches the workspace through the
region tunnel or Kubernetes port-forward. When the portal advertises
`transport: mesh` (no portal dialer), the bundled `poddy-connect` helper joins
the Headscale/Tailscale tailnet directly with a mesh key and dials the workspace
over WireGuard. The helper keeps a per-workspace `state-v2` directory and
allows a cold workspace up to four minutes to accept SSH. It resolves the
online `ws-<workspace>` peer by prefix, so Headscale hostname suffixes do not
break the connection. `poddy ssh`, `poddy cp`, and `poddy port-forward` use the
same mesh helper.

Users do not choose a transport; the same extension release supports both.

Users who want a standalone `ws-<workspace>` SSH session can still join the same
control server once with Tailscale. The browser opens the in-chart Dex login
page:

```bash
tailscale up --login-server=https://mesh.example.com
```

For automated onboarding without the browser flow, create a short-lived user
key:

```bash
USER_ID=$(kubectl -n poddy-system exec deploy/poddy-headscale -- \
  headscale users list --name alice -o json | jq -r '.[0].id')
kubectl -n poddy-system exec deploy/poddy-headscale -- \
  headscale preauthkeys create --user "$USER_ID" --expiration 24h
tailscale up --login-server=https://mesh.example.com --authkey=hskey-auth-...
```

Add Dex users under `mesh.dex.users`; each entry needs `email` and either
`passwordHash` or `password`. To federate an existing IdP later, use Dex
connectors or set `mesh.headscale.oidc` to an external issuer instead of
`mesh.dex.enabled`.

## ACLs

Restrict user devices to the workspace SSH port. With a tagged workspace key
(`--tags tag:poddy-workspace`), a minimal Headscale policy looks like:

```json
{
  "tagOwners": {
    "tag:poddy-workspace": ["autogroup:admin"]
  },
  "acls": [
    {
      "action": "accept",
      "src": ["autogroup:member"],
      "dst": ["tag:poddy-workspace:22"]
    }
  ]
}
```

Apply it with `headscale policy set -f policy.json` from the Headscale pod (or
through the Headscale API). The agent only forwards mesh port 22 to the local
sshd, so SSH key authorization is still enforced inside the workspace.

## Network policy

The workspace NetworkPolicy automatically allows the WireGuard/DERP traffic
when `networkPolicy.enabled=true`:

- UDP 41641 for direct WireGuard paths.
- TCP 443 for DERP over the Headscale ingress.
- UDP `mesh.derp.stunPort` (3478 by default) for STUN and UDP 41641 for direct
  WireGuard paths. Workspace mesh agents bind UDP 41641 so the workspace
  NetworkPolicy can allow direct peer traffic on a predictable port.
- TCP 8080 to the in-cluster Headscale pod.

If you use an external control server or a custom DERP server on non-standard
ports, add the endpoints to `networkPolicy.workspace.egress.allowedCIDRs`.

## Air-gapped operation

The mesh path makes no runtime calls to Tailscale, an external IdP, or public
DERP servers. Prepare the following before installing:

- Mirror the Poddy, Headscale, Dex, workspace template, PostgreSQL, and demo
  images into the internal registry and set `image.repository`,
  `imagePullSecrets`, and `workspace.imageRegistry`/`imageRegistryMap`.
- Use an internal DNS name and TLS Secret for `mesh.headscale.host`; set
  `mesh.headscale.tlsSecret` or `mesh.headscale.ingressClassName`.
- Leave `mesh.derpUrls` empty. The chart starts the embedded DERP server and
  sets `disable_check_updates: true`.
- Keep `mesh.headscale.nameservers` empty, or set it to DNS servers reachable
  by user devices. Poddy does not inject `1.1.1.1` or any public resolver.
- Open TCP 443 to the ingress and UDP `mesh.derp.stunPort` to the Headscale
  Service. Direct WireGuard uses UDP 41641.

For a fully offline demo, use HTTP with `mesh.headscale.serverUrl` set to the
internal URL and disable the ingress TLS requirement. This works for in-cluster
direct paths. Tailscale clients outside the cluster need the HTTPS ingress:
the embedded DERP server only serves relay traffic over TLS, so an HTTP-only
Headscale cannot relay a laptop connection to a workspace.

## Multi-region demo

`deploy/demo/demo.sh` installs the single-region demo. To add a hub with mesh
SSH plus two regions on one k3s cluster:

```bash
DEMO_MESH=1 DEMO_REGIONS="eu us" deploy/demo/demo.sh
```

The script installs Headscale and Dex in `poddy-system`, creates the workspace
preauth key, enables mesh SSH on the hub, then installs `poddy-eu` and
`poddy-us` with the same control URL and key. Workspaces in every region run
the mesh agent in the workspace container and appear as `ws-<workspace>` on the
tailnet.

VPC peering is not required for the portal relay: each region portal connects
outbound to the hub over its region tunnel. The mesh control plane must still be
reachable from every region and client, but the WireGuard data plane uses direct
paths or the embedded DERP relay, so cross-region mesh works without peering.
