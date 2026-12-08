# Full-experience demo

Two ways to run the complete demo:

- **Multi-region kind** (recommended for testing regions and edges):
  one hub cluster plus `eu` and `us` region clusters.
- **Single cluster k3s**: everything on one node.

Both modes deploy Dex for OIDC, PostgreSQL for metadata, MinIO for volume
backups, Gitea for external OAuth2 credentials, and a `gitea` workspace
template. Gitea is also an OIDC client of Dex, so its login page offers
**Sign in with dex**.

This is a demo environment. It uses known passwords, `auth.tokenAdmin=true`,
and local-path storage. Do not expose it as-is.

## Multi-region kind

One command:

```bash
make demo-multi-region
# or
./deploy/demo/multi-region.sh
```

The script is idempotent. It reuses the kind clusters `poddy-hub`, `poddy-eu`,
and `poddy-us` when they already exist, builds `poddy:local`, loads it into all
three clusters, creates the required Secrets, applies Dex/PostgreSQL/MinIO/Gitea
on the hub, creates the Gitea OAuth2 application, installs metrics-server for
live FinOps data, installs the templates and Helm releases, and verifies
`/readyz` plus both region tunnels.

Default endpoints:

| Service | URL | Credentials |
|---------|-----|-------------|
| poddy hub | `http://<host>:30080` | Dex users below, or the token in the env file |
| Dex | `http://<host>:31556/dex` | `admin@example.com` / `admin`, `dev@example.com` / `poddy`, `alice@example.com` / `alice`, `ops@example.com` / `ops`, `bob@example.com` / `bob`, `carol@example.com` / `carol`, `dave@example.com` / `dave`, `erin@example.com` / `erin` |
| Gitea | `http://<host>:31300` | `poddy` / `poddy-demo`, or **Sign in with dex** using any Dex user |
| MinIO console | `http://<host>:31901` | `minioadmin` / `minioadmin` |
| Region `eu` edge | `http://<host>:30082` | signed edge ticket from the hub |
| Region `us` edge | `http://<host>:30084` | signed edge ticket from the hub |
| SSH | `<host>:31223` | SSH certificate from the portal |

The hub kind cluster is created with host port mappings for the portal, SSH,
Dex, Gitea, and MinIO. The extra services use host ports `31556`, `31300`,
`31900` (MinIO API, used by region backups), `31901` (MinIO console), and
`31223` to avoid clashing with an existing k3s cluster that already owns the
default NodePorts. Override `DEX_PORT`, `GITEA_PORT`,
`MINIO_CONSOLE_PORT`, or `SSH_PORT` if these are already taken.

The script writes the generated token and service URLs to
`/tmp/opencode/poddy-full-multi-region.env`.

Useful overrides:

```bash
SKIP_BUILD=1 ./deploy/demo/multi-region.sh
DEMO_HOST=192.168.1.50 ./deploy/demo/multi-region.sh
CREATE_WORKSPACES=1 ./deploy/demo/multi-region.sh
RECREATE=1 ./deploy/demo/multi-region.sh
RESET_RBAC=0 ./deploy/demo/multi-region.sh
METRICS_SERVER_VERSION=v0.9.1 ./deploy/demo/multi-region.sh
```

- `SKIP_BUILD=1` assumes `poddy:local` is already built and loaded or loadable.
- `DEMO_HOST` defaults to the source address of the default route.
- `CREATE_WORKSPACES=1` creates one `base` workspace in `eu` and one in `us`.
- `RECREATE=1` deletes and recreates the three kind clusters.
- `RESET_RBAC=0` preserves the live `poddy-rbac` ConfigMap instead of seeding
  the demo users and teams.
- `METRICS_SERVER_VERSION` selects the metrics-server release installed in the
  kind clusters for live CPU and memory data.

Cleanup:

```bash
CLEANUP=1 ./deploy/demo/multi-region.sh
CLEANUP=1 DELETE_CLUSTERS=1 ./deploy/demo/multi-region.sh
```

## Single-cluster k3s

```bash
./deploy/demo/demo.sh
```

The script builds the portal image, imports it into k3s, creates the required
Secrets, applies Dex/PostgreSQL/MinIO/Gitea, creates a Gitea admin and OAuth2
application, and installs the Helm releases.

Useful overrides:

```bash
DEMO_HOST=192.168.1.50 ./deploy/demo/demo.sh
IMAGE_TAG=demo-8268d99 SKIP_BUILD=1 ./deploy/demo/demo.sh
PODDY_KUBECONFIG=/path/to/kubeconfig ./deploy/demo/demo.sh
```

`SKIP_BUILD=1` assumes `ghcr.io/slimaineb/poddy:$IMAGE_TAG` is already imported
into the k3s containerd image store.

Default endpoints:

| Service | URL | Credentials |
|---------|-----|-------------|
| poddy | `http://<host>:30081` | Dex users below, or the shared token |
| Dex | `http://<host>:30556/dex` | `admin@example.com` / `admin`, `dev@example.com` / `poddy`, `alice@example.com` / `alice`, `ops@example.com` / `ops`, `bob@example.com` / `bob`, `carol@example.com` / `carol`, `dave@example.com` / `dave`, `erin@example.com` / `erin` |
| Gitea | `http://<host>:30300` | `poddy` / `poddy-demo`, or **Sign in with dex** using any Dex user |
| MinIO console | `http://<host>:30901` | `minioadmin` / `minioadmin` |

The generated environment file is `/tmp/opencode/poddy-demo.env`.

Gitea SSO uses the Dex authentication source `dex`. The first SSO login creates
a Gitea account from the Dex email, and members of the Dex `admins` group become
Gitea admins. The local `poddy` admin remains available as a fallback.

## Verify

For the multi-region demo:

```bash
DEMO_ENV=/tmp/opencode/poddy-full-multi-region.env \
PODDY_KUBECONFIG=$HOME/.kube/config \
PODDY_KUBE_CONTEXT=kind-poddy-eu \
PODDY_WORKSPACE_NAMESPACE=poddy-eu-workspaces \
DEMO_REGION=eu \
./deploy/demo/verify.py
```

For the single-cluster demo:

```bash
./deploy/demo/verify.py
```

The verification script:

1. Starts the portal-to-Gitea OAuth2 flow and signs in to Gitea.
2. Authorizes the poddy OAuth2 application and completes the callback.
3. Checks that the portal reports `gitea` as authenticated.
4. Creates a workspace from the `gitea` template and checks that
   `GITEA_TOKEN` and `PODDY_EXTERNAL_AUTH_GITEA_TOKEN` are injected.
5. Uses the workspace agent token to fetch a refreshed Gitea token from the portal.
6. Writes a proof file, stops the workspace, backs it up to MinIO, deletes the
   file, restores the backup, and checks the file content.
7. Deletes the verification workspace unless `KEEP_DEMO_WORKSPACE=1` is set.

For multi-region, `multi-region.sh` verifies hub readiness and both region
tunnels. Set `CREATE_WORKSPACES=1` to also prove workspace creation in each
region.

## Files

| File | Purpose |
|------|---------|
| `multi-region.sh` | Full demo across kind hub/eu/us clusters |
| `demo.sh` | Full demo on one k3s cluster |
| `verify.py` | End-to-end proof of external auth and backup/restore |
| `values.yaml` | poddy Helm values with OIDC, backup, and external auth |
| `templates-values.yaml` | Adds the `gitea` workspace template |
| `dex.yaml` | Dex config and Deployment/Service |
| `postgres.yaml` | PostgreSQL StatefulSet/Service |
| `minio.yaml` | MinIO Deployment/Service and PVC |
| `gitea.yaml` | Gitea Deployment/Service and PVC |

## Cleanup

Single-cluster:

```bash
helm -n poddy-system uninstall poddy
helm -n poddy-workspaces uninstall poddy-templates
kubectl delete -f deploy/demo/gitea.yaml -f deploy/demo/minio.yaml \
  -f deploy/demo/postgres.yaml -f deploy/demo/dex.yaml
kubectl delete pvc -n poddy-system minio-data gitea-data data-poddy-postgres-0
```

The demo keeps MinIO backups on the `minio-data` PVC. Remove that PVC to delete
them.
