---
title: "Architecture"
description: "How the portal, SSH, PostgreSQL control plane, workspace StatefulSets, and multi-region managers fit together."
---

poddy is a stateless Go portal plus a set of Kubernetes workspace StatefulSets.
The hub portal requires PostgreSQL for the control plane; region managers
call the hub instead and do not need database credentials. Kubernetes remains the
runtime source of truth for workspaces and PVCs.

## High-level view

```text
┌──────────┐   HTTPS   ┌──────────────────────────┐
│ Browser  │──────────►│        poddy portal      │
└──────────┘           │  HTTP API + embedded UI  │
                       └────────────┬─────────────┘
                                    │ Kubernetes API
                                    ▼
                       ┌──────────────────────────┐
                       │    workspace namespace   │
                       │ StatefulSets, PVCs, CM   │
                       └────────────▲─────────────┘
                                    │ port-forward
┌───────────────┐   SSH   ┌─────────┴─────────────┐
│ Desktop IDEs  │────────►│    portal (SSH)       │
└───────────────┘         │ SSH :2222 + broker    │
                          └───────────┬───────────┘
                                      │ outbound agent tunnel
                                      ▼
                          ┌───────────────────────┐
                          │ workspace pod         │
                          │ poddy-agent → sshd    │
                          └───────────────────────┘
```

The hub portal is one Deployment built from one container image. It serves the
web UI, the API, a private agent listener on `:8091`, and SSH on `:2222`.
Workspace pods run `poddy-agent` inside the main workspace container. It
connects outbound to the portal and forwards only to the workspace's loopback
SSH port. The agent and `sshd` share the workspace cgroup. To keep `sshd` alive
under memory pressure, `poddy-ssh-start` routes SSH sessions through
`poddy-shell`, which raises their OOM score to 1000. `sshd` and the in-workspace
agent keep the lower score. When the container has `CAP_SYS_RESOURCE` (trusted
template), the start script lowers both to -1000. SSH sessions are not resumable
and reconnect after the workspace recovers. The portal falls back to Kubernetes
port-forward only when `ssh.requireAgent=false`. Region SSH goes through the
region manager's outbound tunnel, and the region manager reaches the workspace
through its agent tunnel, falling back to port-forward only when the agent is
down. The region manager's agent broker also refreshes workspace credentials.

## Multi-region

A central portal can front one or more regions. Each region runs the same image
in region-manager mode (`-region-mode`) with no SSH listener, but it still runs
the workspace agent broker so regional workspaces can refresh credentials
locally and the region manager can reach workspace SSH without a Kubernetes
port-forward per workspace. The central portal keeps auth, RBAC, users,
templates, metadata, and
the UI; regions keep workspace StatefulSets, PVCs, and local state. The hub
reaches region workspaces for HTTP and SSH through the region's outbound
tunnel.

The central portal calls a region manager with an HMAC-signed identity header
(`X-Poddy-Region-Identity`) that expires after two minutes. Region managers
accept only that header in region mode; they do not trust cookies or bearer
tokens. Workspace names are globally unique across regions. The hub checks
every region before creating a workspace, proxies lifecycle, logs, terminal,
browser VS Code, and desktop requests to the owning region, and aggregates
topology (with server-side pagination, search, and region filtering),
per-region workspace/user counts, and SSH key state. The UI includes a World
map view that plots each region from its configured `lat`/`lon` and shows
workspace and user counts, with pan and zoom.

Self-service SSH keys are pushed to every region on change and periodically.
External-auth tokens are created by the central portal and sent with remote
creates; starting a stopped remote workspace refreshes them through an
internal region-authenticated endpoint.

A region can advertise a public `edgeUrl`. In that case the hub redirects
browser IDE, terminal, port, and desktop requests with a `307` and a
workspace-scoped signed ticket. The edge verifies the ticket locally, promotes
it to an HttpOnly `poddy_edge_*` cookie for normal HTTP requests, and talks to
the workspace without sending bytes back through the hub. Regions without
`edgeUrl` keep the tunnel fallback, so the hub remains the only required public
control-plane endpoint.

## Components

| Component | Responsibility | Where it runs |
|-----------|----------------|---------------|
| Portal | HTTP API, auth, RBAC, workspace lifecycle, embedded UI, terminal WebSocket | Deployment in the control namespace |
| SSH listener | Accepts user SSH connections, verifies keys or short-lived certificates, and multiplexes streams to workspace agents or region tunnels | In-process in the portal Deployment, port `2222` |
| Workspace agent | Outbound WebSocket client that forwards portal streams to `127.0.0.1:22` | In the workspace container |
| Workspace StatefulSets | One StatefulSet per workspace, scaled 0/1; pod `poddy-<name>-0` runs `sshd`, a non-root `dev` user, tools, and the user's home volume | Workspace namespace |
| Templates | YAML contract for pod spec, parameters, image, links, and external auth | ConfigMaps or a local directory |
| RBAC store | Admins, teams, template access, and quotas | PostgreSQL; ConfigMap mirror |
| Workspace state | Rendered pod template, schedule, and stopped state | Workspace StatefulSet |
| User directory | OIDC identities seen by the portal | PostgreSQL; ConfigMap mirror |
| Self-service SSH keys | Public keys bound to signed-in identities | ConfigMap `poddy-user-ssh-keys` |
| External auth store | Encrypted OAuth2 tokens per user and provider | PostgreSQL; Secret migration source |
| Control plane | RBAC, users, quotas, access, shares, tokens, environment variables, and append-only audit events | PostgreSQL |

## Request flows

### Create a workspace

1. The browser calls `POST /api/workspaces` on the portal.
2. The portal authenticates the request, checks template access, and prefixes
   the name with the authenticated username when authentication is enabled.
3. It renders the template's `pod.yaml` with the chosen parameters and computes
   the requested CPU, memory, and storage.
4. It resolves the user's effective quota from PostgreSQL and checks projected
   usage across all of the user's workspaces. A violation returns `409` before
   any Kubernetes object is created.
5. It resolves environment variables for the owner, template, teams, and
   workspace. Secrets are written to the per-workspace `pd-env-<workspace>`
   Secret; plain values go on the container.
6. It creates the StatefulSet and, when requested, a PVC in the workspace
   namespace.
7. The owner is written to the `poddy.io/owner` annotation.
8. The portal mirrors the workspace snapshot and records a `workspace.create`
   audit event in PostgreSQL.
9. The portal watches pods and reports their phase to the UI.

### SSH access

1. The user connects to the portal with an SSH key or a short-lived
   certificate issued by `POST /api/me/ssh-certificate`.
2. The portal verifies the key or certificate, resolves the target workspace
   from the `direct-tcpip` host, and checks that the workspace is running.
3. The portal authorizes the connection against the workspace owner, or
   against the certificate's owner and optional workspace scope.
4. If the workspace agent is connected, the portal opens a multiplexed stream
   to `127.0.0.1:22` inside the workspace. Otherwise it uses Kubernetes
   port-forward unless `ssh.requireAgent=true`.
5. The workspace `sshd` authenticates the user again with the same key or
   certificate. Workspace `authorized_keys` trusts the CA line for certificate
   authentication.

See [SSH access](ssh.md) for the certificate flow and Helm values.

### Workspace details and startup logs

1. Clicking a workspace card or name opens the details dialog.
2. The portal checks authentication and workspace ownership, then reads the pod.
3. The dialog shows metadata, the effective environment grouped by winning
   scope, the owner's quota with per-field sources and usage, and fetches startup
   output for init containers and regular containers through the Kubernetes
   `pods/log` subresource.
4. A container that is waiting or has no output reports its state and error
   inline; a stopped workspace asks the user to start it first.

### Admin workspace manifests

Administrators can inspect the rendered Pod and PVC definitions from the
workspace details dialog without cluster access. `GET
/api/workspaces/<name>/manifests` is admin-only and proxies to the owning
region. It reads the live pod when the workspace is running or the saved spec
when it is stopped, removes runtime-only metadata, and redacts sensitive
environment values. The action is audited as `workspace.manifests.view`.

### Audit trail

1. An admin or an identity in `rbac.auditors` opens the **Audit** page.
2. The portal calls `GET /api/audit`, which reads `poddy.audit_events` from PostgreSQL with optional action, outcome, actor, workspace, date, and text filters.
3. The portal returns a paginated, read-only view. Reading the trail is itself audited as `audit.view`.
4. Audit events are append-only and never used for access decisions. Region managers proxy audit reads through the hub.

### Quota enforcement

The portal resolves the effective quota when a workspace is created. Team
quotas are defaults; a user override wins field by field, and multiple teams
contribute the most permissive value per field. Admins bypass quotas.

In multi-region mode the central hub lists the user's workspaces from every
region, adds the rendered resource request for the new workspace, and rejects
the create before calling the region. Region managers do not enforce quotas
locally, so direct region creates bypass quota checks.

### Browser terminal

1. The browser opens a WebSocket to the portal.
2. The portal checks authentication and workspace ownership.
3. It uses the Kubernetes exec API to start a shell in the workspace pod.
4. Terminal I/O is streamed through the WebSocket.
5. The portal records `workspace.terminal.open` in PostgreSQL.

### SSH and desktop IDEs

1. The user adds a public key under **SSH keys**, or an administrator puts an
   admin-managed key in `ssh.authorizedKeys`.
2. Self-service keys are bound to the authenticated identity server-side.
   Administrator-managed keys are mapped to an owner by their comment
   (`alice@example.com` or `user:alice`).
3. The user connects to the portal SSH Service. The portal checks that the
   key's owner matches the target workspace.
4. It forwards to the workspace agent, or port-forwards to the pod's port 22
   through the Kubernetes API. Workspace
   pods receive their owner's keys through a read-only Secret mounted at
   `/etc/poddy/ssh/authorized_keys`.
5. The portal records `ssh.connect` in PostgreSQL.
6. The Poddy extension follows the transport in the signed desktop payload. It opens an authenticated WebSocket to `/api/desktop/ssh`, and the portal reaches the workspace through the Kubernetes port-forward API or the regional tunnel. When the region advertises `edgeUrl`, the extension connects directly to that regional edge. PyCharm uses JetBrains Gateway with the generated portal SSH config.

### Browser VS Code

1. Poddy's pod defaults add an optional `code-server` sidecar when
   `browserVSCode` is `"true"`; it binds to `127.0.0.1:3000`.
2. The browser opens `/api/workspaces/<name>/code/`.
3. The portal authenticates the user, checks workspace ownership, and
   port-forwards to port 3000 through the Kubernetes API.
4. The portal reverse-proxies HTTP and WebSocket traffic, preserving the
   OpenVSCode base path.

In local mode, the portal process can start the SSH server in-process on
`-ssh-addr`. Helm deployments run it as a separate Deployment.

Keys commented `admin` or `*` are break-glass keys. Unmapped keys are denied by
default.

## Portal internals

poddy ships two Go binaries from one module:

- `poddy` (`main.go`) runs the portal, embeds the web UI, and serves SSH when
  `-ssh-addr` is set plus the workspace agent broker when `-agent-addr` is set.
  Region managers use the agent broker without an SSH listener. This is what the
  Helm chart deploys.
- `poddy-bastion` (`cmd/poddy-bastion`) is a legacy standalone entry point; the
  chart no longer deploys it.

| Package | Role |
|---------|------|
| `internal/config` | Flags and environment configuration |
| `internal/server` | HTTP API, auth, RBAC checks, terminal WebSocket, desktop IDE launch |
| `internal/k8s` | Workspace lifecycle, pod rendering, PVCs, state ConfigMap, port-forward |
| `internal/templates` | Template catalog, validation, rendering, hot reload |
| `internal/rbac` | Admins, teams, and template access |
| `internal/auth` | OIDC authorization code + PKCE, sessions |
| `internal/externalauth` | OAuth2 providers, encrypted token store, refresh |
| `internal/userstore` | OIDC user directory |
| `internal/bastion` | SSH server, owner checks, and peer/region stream forwarding |
| `internal/sshkeys` | `authorized_keys` parsing and key-to-owner mapping |
| `internal/links` | Template link validation |
| `internal/local` | Local SSH config, port-forward, VS Code/Cursor launch |
| `internal/metadata` | PostgreSQL control-plane stores, migrations, and audit writer |
| `cmd/poddy-bastion` | Legacy standalone entry point |

## State and storage

Kubernetes is the runtime source of truth for workspaces, while PostgreSQL is
the control plane:

- **Workspaces** are StatefulSets with `app.kubernetes.io/name=poddy`, one pod each, scaled 0/1.
- **Ownership** is the `poddy.io/owner` annotation.
- **Stopped workspace specs** live in the workspace StatefulSet template; the legacy `poddy-state` ConfigMap is read at startup to migrate stopped workspaces.
- **Templates** are ConfigMaps labeled `poddy.io/template=true`.
- **RBAC** is authoritative in PostgreSQL, with `poddy-rbac` as a materialized mirror.
- **OIDC users** are authoritative in PostgreSQL, with `poddy-users` as a materialized mirror.
- **External auth tokens** are AES-GCM encrypted in PostgreSQL; `poddy-external-auth` is a migration source.
- **Share links** are hashed and encrypted in PostgreSQL; `poddy-shares` is a migration source.
- **Environment variables** live in PostgreSQL; secret values are AES-GCM encrypted and injected through a per-workspace Kubernetes Secret.
- **Dotfiles** preferences live in PostgreSQL and are injected into workspaces at create/start.
- **Persistent data** lives in one PVC per persistent workspace.

PostgreSQL stores RBAC, OIDC users, external auth tokens, share links,
team/user quotas, access state, templates, workspaces, environment variables,
dotfiles, and audit events. The portal syncs templates and workspaces as a
mirror while Kubernetes remains their runtime source. The portal syncs metadata at startup
and after writes; the portal writes `ssh.connect` audit events. PVC contents are
not stored in PostgreSQL. Use volume snapshots or the built-in
[S3 volume backups](volumes.md). See [PostgreSQL schema](postgres-schema.md)
and [Data model](data-model.md) for the object-level details.

### Cluster loss

Losing the cluster loses ConfigMaps, Secrets, and PVCs. A PostgreSQL backup can
restore metadata, but workspace files are only recoverable from PVC snapshots,
the built-in [S3 volume backups](volumes.md), or another storage backup. Test
both restore paths independently.

## Scaling and availability

The portal scales horizontally:

- **Portal** (`replicaCount`) is stateless and can run multiple replicas behind a
  Service or LoadBalancer. Session cookies are signed. On shutdown it fails
  readiness, rejects new requests during `portal.shutdownDrainDelay`, then
  closes the HTTP listener.
- **SSH and agents** scale with the portal. Replicas publish Kubernetes Leases
  for the workspace agents and region tunnels they own; a replica that receives
  a session for another replica forwards the raw stream over `/api/internal/dial`
  on the internal agent port.
- **Stable keys** must be shared by every replica: OIDC session key, desktop
  ticket key (`desktop.existingSecret`), SSH host key
  (`ssh.existingHostKeySecret`), SSH CA (`ssh.ca.existingSecret`), and the agent
  HMAC key Secret created by the chart. SSH rejects new connections immediately
  on shutdown and drains existing sessions for `ssh.drainTimeout`.
- **Regions** scale the same way. Each region manager replica opens its own
  outbound tunnel; the hub routes a request to a live tunnel owner and other hub
  replicas forward to that owner through the Lease. No regional load balancer or
  sticky ingress is required for the control plane.
- **PDBs** are created automatically when `replicaCount` is above one, and a
  hostname topology spread is added when none is configured.
- **PostgreSQL** is not made highly available by the chart. Use a managed
  database or an operator with backups and failover; hub replicas only provide
  application HA.
- **Local mode** runs the portal and SSH in one process, which is convenient for
  development.

Workspace pods are independent. The portal's Kubernetes Role is scoped to the
workspace namespace and also covers Leases in the release namespace.

## Observability

The portal exposes Prometheus metrics on a separate listener (`-metrics-addr`,
`PODDY_METRICS_ADDR`, Helm `metrics.*`). The listener is never routed through the
portal Ingress. Metrics cover HTTP requests and latency, workspace lifecycle
operations and create latency, authentication outcomes, template reloads, and a
scrape-time gauge of workspaces by phase and template, plus standard Go and
process metrics. When the Prometheus Operator is installed, the Helm chart can
render a ServiceMonitor. See [deployment metrics](deploy.md#prometheus-metrics).

## Security boundaries

- The portal runs as non-root with a read-only root filesystem and dropped
  capabilities.
- The portal ServiceAccount is scoped to the workspace namespace plus Leases in
  the release namespace for tunnel presence.
- Workspace containers run `sshd` as root only to bind port 22 and switch to the
  `dev` user. Workspace containers are not granted extra capabilities.
- SSH keys are scoped to workspace owners. Template access controls who can
  create a workspace, not who can SSH into an existing one.
- For hard tenant isolation, use separate namespaces or separate releases.
- Use HTTPS in production; the session cookie is marked `Secure` when TLS is
  detected.
