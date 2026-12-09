---
title: "Creating templates and images"
description: "Create workspace templates with images, parameters, sidecars, ports, links, and external auth."
---

## How templates work

A **template** is a pair of files:

```
my-template/
├── template.yaml   # metadata, parameters, default image
└── pod.yaml        # Go template → partial Pod overlay
```

Templates are not embedded in the portal. The portal loads them from these sources (later sources override earlier ones with the same name):

1. **Local directory** given by `-templates-dir` (or `PODDY_TEMPLATES_DIR`). It accepts either subdirectories (`node/template.yaml`, `node/pod.yaml`) or flat files (`node.template.yaml`, `node.pod.yaml`). The portal watches the directory and reloads on change.
2. **Kubernetes ConfigMaps** labeled `poddy.io/template=true` in the workspace namespace. Each ConfigMap contains `template.yaml` and `pod.yaml`. The portal watches them and reloads in place, so templates can be pushed at any time without restarting the portal.

The **default** `base`, `go`, `node` and `python` templates ship in the separate `poddy-templates` Helm chart, which deploys them as labeled ConfigMaps. The portal starts without templates and stays not ready (`/readyz` returns 503) until the configured `defaultTemplate` is loaded; install the templates chart or apply labeled ConfigMaps to finish the rollout.

For ConfigMaps, the template name comes from the `poddy.io/template-name` label, or from the ConfigMap name when the label is absent. It must match `name` in `template.yaml`.

ConfigMaps can also carry `poddy.io/template-version` and `poddy.io/template-active=true`. This lets several versions of the same template coexist; the portal serves the active one. See [Versioning and rollback](#versioning-and-rollback).

## Quick start: your first template

Templates are cluster objects, not forms in the portal, so there is no **New
template** button. The fastest path is a labeled ConfigMap in the workspace
namespace; the portal watches it and reloads the catalog within seconds.

1. **Pick an image.** Start with a published one, for example
   `ghcr.io/slimaineb/poddy-workspace-base:latest`.

2. **Write `hello-template.yaml`:**

   ```yaml
   apiVersion: v1
   kind: ConfigMap
   metadata:
     name: hello-template
     namespace: poddy-workspaces        # your workspaceNamespace
     labels:
       poddy.io/template: "true"
       poddy.io/template-name: hello
   data:
     template.yaml: |
       name: hello
       displayName: Hello
       description: My first Poddy template
       image: ghcr.io/slimaineb/poddy-workspace-base:latest
       parameters:
         - name: cpu
           default: "500m"
         - name: memory
           default: 1Gi
         - name: storage
           default: 500Mi
     pod.yaml: |
       apiVersion: v1
       kind: Pod
       spec: {}
   ```

3. **Apply it:**

   ```bash
   kubectl -n poddy-workspaces apply -f hello-template.yaml
   ```

4. **Check the portal.** Open **Templates**. `Hello` appears within a few
   seconds. If it does not, check the portal logs:

   ```bash
   kubectl -n poddy-system logs deploy/poddy --tail=100
   ```

5. **Create a workspace** from the **Workspaces** page and choose `Hello`. Open
   it in VS Code or the browser.

6. **Iterate.** Edit the ConfigMap and `kubectl apply` again; the catalog
   hot-reloads. Existing workspaces keep their spec until you apply a new
   version; use [versioning](#versioning-and-rollback) to ship changes to them.

To customize a template, change `image`, declare parameters, and extend
`pod.yaml`. The [template.yaml schema](#templateyaml-schema) and
[pod.yaml contract](#podyaml-contract) below describe every field.

> **Tip:** when templates live in Git, let Argo CD or Flux apply the same
> ConfigMap. Poddy needs no restart and no API call.

## Security and trust

A template's `pod.yaml` is merged into the final Pod. Poddy rejects unsafe
overlays before creating the workspace, but template ConfigMaps still deserve
the same protection as other cluster configuration.

- Only trusted operators and CI pipelines should have write access to the
  template ConfigMaps (Kubernetes RBAC). Template `owners` in poddy RBAC manage
  who can use a template, not its content.
- A per-team GitOps repository that renders templates needs deploy credentials:
  protect it like any other path to cluster-admin.
- Poddy rejects host networking/PID/IPC, host ports, sysctls, and unconfined
  seccomp profiles.
- A template may set `serviceAccountName` and
  `automountServiceAccountToken: true` in `pod.yaml`. This is how a workspace
  can use IRSA, EKS Pod Identity, GKE Workload Identity, or Azure Workload
  Identity. The service account must exist in the workspace namespace; the pod
  cannot be moved to another namespace.
- Volume sources are not restricted: templates can use `hostPath`, `projected`,
  `nfs`, `csi`, `ephemeral`, and any other volume type Kubernetes accepts. Mount
  paths are also template-defined. Restrict template ConfigMap write access
  accordingly.
- Reading Secrets through `env`/`envFrom` is still rejected. Set
  `allowedSecrets` in `template.yaml` to restrict Secret volumes to named
  Secrets; an empty list denies all Secret volumes. Omitting the field allows
  any Secret volume.
- Privileged workspace containers and added capabilities are rejected unless
  the template explicitly sets `allowPrivileged: true`. This is a trusted
  operator escape hatch; it does not allow host namespaces.
- PVC volumes may use the workspace's own claim (`poddy-<name>`) or a custom
  claim whose name does not start with `poddy-`. This prevents a workspace from
  mounting another workspace's claim, including for ephemeral workspaces.
- These checks are defense in depth, not a replacement for Kubernetes RBAC,
  NetworkPolicy, or admission policies.

## template.yaml schema

```yaml
name: node                    # required; must match directory/key/ConfigMap name
displayName: Node.js          # optional; defaults to name
description: Node workspace   # optional
image: ghcr.io/org/poddy-workspace-node:latest  # required
version: "1.2.0"              # optional; ConfigMap label overrides it
workspacePath: /home/dev      # optional; rendered with parameters and identity
homePath: /home/dev           # optional alias; must match workspacePath if both set
workspaceUser: dev            # optional Linux/SSH user (default dev)
workspaceUID: 1000            # optional UID owned by the workspace user
workspaceGID: 1000            # optional primary GID
fsGroup: 1000                 # optional pod fsGroup
supplementalGroups: []        # optional numeric supplemental GIDs
labels:                       # optional extra pod/workspace labels
  example.com/team: platform
allowedSecrets: [workspace-secret]  # optional; restrict mounted Secret names
allowPrivileged: false        # optional; trusted templates only
parameters:                   # optional list
  - name: cpu
    displayName: CPU
    type: string              # string (default), number, or boolean/bool
    description: CPU request
    default: "1"
    required: false
    options:                  # optional; renders a dropdown instead of a free field
      - label: 1 CPU
        value: "1"
      - label: 2 CPUs
        value: "2"
  - name: memory
    description: Memory request
    default: 2Gi
    options:
      - label: 2 GiB
        value: 2Gi
      - label: 4 GiB
        value: 4Gi
  - name: gpu
    displayName: GPU
    description: Number of NVIDIA GPUs
    default: "0"
    options:
      - label: No GPU
        value: "0"
      - label: 1 GPU
        value: "1"
      - label: 2 GPUs
        value: "2"
  - name: storage
    description: PVC size
    default: 500Mi
    options:
      - label: Ephemeral (no persistence)
        value: ""
      - label: 200 MiB
        value: 200Mi
      - label: 500 MiB
        value: 500Mi
      - label: 1 GiB
        value: 1Gi
      - label: 10 GiB
        value: 10Gi
  - name: storageClass
    description: StorageClass name (empty = default)
    default: ""
  - name: browserVSCode
    description: Run VS Code in the browser
    type: boolean
    default: "true"
  - name: jupyterLab
    description: Run JupyterLab on port 8888
    type: boolean
    default: "false"
links:                        # optional list; rendered on workspace cards
  - name: Cursor
    url: "cursor://vscode-remote/ssh-remote+{alias}/home/dev"
    icon: cursor
  - name: PyCharm
    url: "jetbrains-gateway://connect#type=ssh&host={alias}&port=22&user=dev&projectPath=/home/dev"
    icon: pycharm
  - name: JupyterLab
    url: "/api/workspaces/{name}/lab/"
    icon: jupyterlab
    newTab: true
  - name: Docs
    url: "https://docs.example.com/{name}"
    icon: external
    newTab: true
externalAuth:                 # optional; connect external OAuth2 accounts
  - id: github                # provider ID configured on the portal
    env: [GITHUB_TOKEN, GH_TOKEN]  # optional override
  - id: gitlab
    optional: true            # workspace can start without a connection
```

**Reserved parameter names**: `name`, `template`. Using them will fail validation.

All parameter values are strings. The portal passes them to the pod template as `.Parameters.<name>`. If a parameter has `required: true` and the user doesn't provide a value, creation fails.

`workspacePath` is optional and defaults to `/home/dev`. `homePath` is an alias for template authors that prefer that name; when both are set they must be identical. The path is rendered as a Go template with resolved parameters and the owner identity, so a template can derive a per-user home without a Poddy-specific identity provider:

```yaml
workspacePath: "/home/{{ .Username }}"
workspaceUser: alice          # static; must match the SSH login principal
parameters:
  - name: LDAP_USER
    description: LDAP username
    required: true
# Example with a parameter instead of identity:
# workspacePath: "/home/{{ .Parameters.LDAP_USER }}"
```

The result must be a clean absolute path without spaces or `..` components. It is exposed to `pod.yaml` as `.WorkspacePath` and `.HomePath`, and is used by the defaults, sidecars, SSH/IDE links, and the desktop extension.

`workspaceUser`, `workspaceUID`, `workspaceGID`, `fsGroup`, and
`supplementalGroups` are optional. They default to `dev`, `1000`, `1000`,
`1000`, and no extra groups. The portal passes them to `poddy-ssh-start`, which
creates or updates the Linux user at container start, updates its home and login
shell, and allows it in `sshd`. `workspaceUser` is intentionally static (not a
Go template) so the SSH certificate principal is known before rendering. It
must be a lowercase Linux user name other than `root`; the UID and GID must be
positive. `Labels` are merged into the workspace pod and API response; keys under
`poddy.io/` and `app.kubernetes.io/` are reserved.

`allowPrivileged` defaults to `false`. Setting it to `true` allows `privileged: true`, added capabilities, `procMount`, and unconfined container seccomp profiles in that template. Only trusted operators should write such templates. A trusted template can add `SYS_RESOURCE` so `poddy-ssh-start` lowers `sshd` and the agent to OOM score -1000; without it, SSH sessions are raised to 1000 instead.

`type` accepts `string` (default), `number`, or `boolean` (alias `bool`). The portal validates `number` and `boolean` values. When `options` is set, the creation form renders a dropdown; each option needs a `label` and a `value`, values must be unique, and `default` must match one of them.

`links` are validated with the template and versioned with it. See [links.md](links.md) for placeholders, icons, and security rules.

## External auth

Templates can require external OAuth2 accounts (GitHub, GitLab, Gitea, Azure DevOps, Bitbucket, or generic OIDC) with `externalAuth`:

```yaml
externalAuth:
  - id: github
    env: [GITHUB_TOKEN, GH_TOKEN]  # optional override of provider defaults
  - id: gitlab
    optional: true
```

- `id` must match a provider configured on the portal.
- Required providers block workspace creation/start with HTTP `409` until the user connects them in **Connections**.
- Optional providers are skipped when not connected.
- The portal injects the access token under the provider's default env names, plus `PODDY_EXTERNAL_AUTH_<ID>_TOKEN`.
- It also sets `PODDY_PORTAL_URL`, `PODDY_WORKSPACE_NAME`, `PODDY_EXTERNAL_AUTH_IDS`, `GIT_ASKPASS`, and `GIT_TERMINAL_PROMPT=0`. Every workspace also receives a short-lived `PODDY_AGENT_TOKEN` credential.
- Use `poddy external-auth status` / `poddy external-auth login <id>` / `poddy external-auth token <id>` in the workspace. Git uses the askpass helper automatically.

See [external-auth.md](external-auth.md) for provider configuration, Helm values, API endpoints, and troubleshooting.

## Service accounts and cloud identity

`pod.yaml` may select a service account from the workspace namespace and opt in
to its token. This keeps identity integration provider-neutral: IRSA, EKS Pod
Identity, GKE Workload Identity, and Azure Workload Identity all use the same
Kubernetes fields.

```yaml
serviceAccountName: "{{ .Parameters.serviceAccount }}"
automountServiceAccountToken: true
```

Define `serviceAccount` as a normal template parameter when each workspace
should choose its own account. The service account and its cloud-role binding
must already exist in the workspace namespace. Poddy does not create or modify
service accounts, and it does not allow the pod namespace to be overridden.

## LDAP/SSSD identity

The base image includes the SSSD LDAP client (`sssd-common`, `sssd-ldap`,
`libnss-sss`, and `libpam-sss`) and configures `passwd`, `group`, and `shadow`
in `/etc/nsswitch.conf` to use `files sss`. Mount an SSSD configuration at
`/etc/poddy/sssd/sssd.conf` and `poddy-ssh-start` copies it to
`/etc/sssd/sssd.conf` with mode `0600` before starting SSSD. If no source file
is mounted, SSSD is not started. Set `PODDY_SSSD_CONF` to use a different source
path.

```yaml
spec:
  containers:
    - name: workspace
      env:
        - name: PODDY_SSSD_CONF
          value: /etc/poddy/sssd/sssd.conf
      volumeMounts:
        - name: sssd-config
          mountPath: /etc/poddy/sssd
          readOnly: true
  volumes:
    - name: sssd-config
      secret:
        secretName: workspace-sssd
```

If the template uses a Secret volume, add the Secret name to
`allowedSecrets` in `template.yaml`. Do not put an LDAP bind password in a
ConfigMap.

Minimal OpenLDAP configuration with StartTLS:

```ini
[sssd]
config_file_version = 2
services = nss, pam
domains = example

[nss]
filter_users = root
filter_groups = root

[pam]

[domain/example]
id_provider = ldap
auth_provider = ldap
ldap_uri = ldap://ldap.example.com
ldap_search_base = dc=example,dc=com
ldap_schema = rfc2307
ldap_id_use_start_tls = true
ldap_tls_reqcert = demand
ldap_default_bind_dn = cn=svc-poddy,ou=services,dc=example,dc=com
ldap_default_authtok = change-me
ldap_user_search_base = ou=people,dc=example,dc=com
ldap_user_object_class = inetOrgPerson
ldap_user_name = uid
ldap_user_uid_number = uidNumber
ldap_user_gid_number = gidNumber
ldap_group_search_base = ou=groups,dc=example,dc=com
ldap_group_object_class = posixGroup
ldap_group_name = cn
ldap_group_gid_number = gidNumber
ldap_group_member = memberUid
cache_credentials = true
```

SSSD requires TLS for LDAP authentication (`auth_provider = ldap`). Use
`ldaps://` or `ldap_id_use_start_tls = true` with a trusted CA. Setting
`ldap_id_use_start_tls = false` only disables encryption for identity lookups
and is not recommended unless the network is trusted.

SSH login remains public-key only because the base image sets `UsePAM no`. SSSD
users are available to `getent`, `id`, and applications that call PAM directly;
enabling SSH password login for LDAP users requires a template-specific sshd
change and is outside the default security policy.

Run the integration test with:

```bash
./scripts/test-ldap-sssd.sh
```

It builds the base image if needed, starts OpenLDAP with TLS, verifies `getent
passwd`, `id`, SSSD config permissions, and PAM authentication with a correct
and incorrect password.

## pod.yaml contract

`pod.yaml` is a Go `text/template` rendered into a partial `corev1.Pod`. Poddy then merges that partial pod over an internal default pod. The template is therefore a customization overlay, not a full pod definition.

The portal calls `template.Render(Data)` where `Data` contains:

| Field | Type | Description |
|-------|------|-------------|
| `.Name` | string | Workspace name (user-provided) |
| `.Namespace` | string | Workspace namespace |
| `.PodName` | string | `poddy-<name>-0` |
| `.PVCName` | string | `poddy-<name>` (PVC name if created) |
| `.Image` | string | Template image (or request override) |
| `.Parameters` | map[string]string | Resolved parameters (defaults + user input) |
| `.Storage` | string | Same as `.Parameters["storage"]` |
| `.AuthorizedKeys` | string | Newline-separated SSH public keys for the workspace owner plus admin keys (never the full global key set) |
| `.SSHCommand` | string | `/usr/local/bin/poddy-ssh-start` |
| `.WorkspacePath` | string | Resolved `workspacePath` (default `/home/dev`) |
| `.HomePath` | string | Alias for `.WorkspacePath` |
| `.WorkspaceUser` | string | Effective Linux/SSH user (default `dev`) |
| `.WorkspaceUID` | int64 | Effective UID (default `1000`) |
| `.WorkspaceGID` | int64 | Effective primary GID (default `1000`) |
| `.FSGroup` | int64 | Effective pod `fsGroup` (default `1000`) |
| `.SupplementalGroups` | []int64 | Numeric supplemental groups |
| `.WorkspaceGroups` | string | Comma-separated supplemental groups for env use |
| `.Owner` | string | Authenticated owner (usually an email address) |
| `.Username` | string | Authenticated username when the identity provider supplies one |
| `.Email` | string | Authenticated email when available |
| `.Region` | string | Region name, empty on a standalone portal |
| `.Labels` | map[string]string | Template labels merged with request labels |
| `.AllowedSecrets` | []string | Secret names the pod may mount; empty denies all |
| `.Param` | method | `Data.Param("cpu")` — same as `.Parameters.cpu` |
| `quote` | func | Quote any value, including int64 — use for env values and paths |

**Defaults injected when missing:**
- The `workspace` container with the template image, `IfNotPresent`, SSH command, `SSH_AUTHORIZED_KEY`, `PODDY_WORKSPACE_USER`, `PODDY_WORKSPACE_UID`, `PODDY_WORKSPACE_GID`, `PODDY_WORKSPACE_GROUPS`, working directory `.WorkspacePath`, port 22, CPU/memory requests from the `cpu`/`memory` parameters, and the workspace mount.
- `automountServiceAccountToken: false` by default, and pod `securityContext.fsGroup` from the template (default `1000`), plus `supplementalGroups` when configured.
- The `workspace` volume: PVC when `storage` is non-empty, `emptyDir` otherwise.
- The `code-server` sidecar when `browserVSCode` is `"true"`; it opens `.WorkspacePath`.
- The portal sets `metadata.name`, `metadata.namespace`, labels (`app.kubernetes.io/name=poddy`, `poddy.io/workspace=<name>`, `poddy.io/template=<template>`), and `restartPolicy: Always` when empty.
- External auth env vars are added after rendering and recorded in the `poddy.io/external-auth-env` annotation so tokens are stripped from stopped StatefulSet templates.

**Customization and merge rules:**
- Any field present in `pod.yaml` wins over the default.
- Scalars replace the default value.
- Lists merge with the usual Kubernetes keys: containers by `name`, env by `name`, ports by `containerPort`, and volume mounts by `mountPath`.
- A volume defined in `pod.yaml` with the same name as a default volume replaces that default volume.
- Use the standard `$patch: replace` or `$patch: delete` directives when a list must be replaced or removed instead of merged.
- Templates can add mounts, environment variables, containers, and init containers; the defaults only fill what is missing. Additional volumes are restricted to the workspace PVC, custom PVCs, `emptyDir`, `configMap`, and `secret`.
- Define a `code-server` container to customize the IDE image, arguments, resources, or mounts. Set `browserVSCode: "false"` to omit the default sidecar.
- The final pod must still contain a container named `workspace`; the defaults provide one if the template does not.

**Example (minimal):**
```yaml
apiVersion: v1
kind: Pod
spec: {}
```

**Example (add environment without repeating defaults):**
```yaml
apiVersion: v1
kind: Pod
spec:
  containers:
    - name: workspace
      env:
        - name: GOPATH
          value: "{{ .WorkspacePath }}/go"
```

## Default templates

These are shipped by the `poddy-templates` chart, not by the portal. Install the
chart (or apply equivalent ConfigMaps) to use them.

| Name | Image | Parameters | Notes |
|------|-------|------------|-------|
| `base` | `ghcr.io/slimaineb/poddy-workspace-base:latest` | cpu, memory, gpu, storage, storageClass, browserVSCode | Debian 12, Git, curl, sudo, SSH, SSSD LDAP client |
| `go` | `ghcr.io/slimaineb/poddy-workspace:latest` | cpu, memory, gpu, storage, storageClass, browserVSCode | Go 1.25.5, `GOPATH=<workspacePath>/go`, larger defaults |
| `node` | `ghcr.io/slimaineb/poddy-workspace-node:latest` | cpu, memory, gpu, storage, storageClass, browserVSCode | Node.js 22, npm, pnpm, Yarn, TypeScript, tsx |
| `python` | `ghcr.io/slimaineb/poddy-workspace-python:latest` | cpu, memory, gpu, storage, storageClass, browserVSCode | Python 3.11, pip, venv, uv, build tools |

All four rely on the pod defaults for SSH, the workspace home volume, security
context, resources, and the `code-server` sidecar. Their `pod.yaml` only adds
the template-specific environment (`GOPATH`, `NODE_ENV`/`NPM_CONFIG_PREFIX`, or
`PYTHONUNBUFFERED`), which keeps them easy to read and override. Set
`browserVSCode: "false"` to disable the sidecar.

The built-in `gpu` parameter renders an `nvidia.com/gpu` limit when its value is
greater than zero. GPU nodes need the NVIDIA device plugin and the
`nvidia.com/gpu` resource advertised by the cluster. Templates for another
vendor can request its resource name (for example `amd.com/gpu`) directly in
their `pod.yaml`; Poddy counts any resource whose name contains `gpu` toward the
GPU quota.

The images point at the upstream GHCR namespace; forks should override the
`image` field with their own published images.

## Adding a template

You do **not** need to clone the repository or rebuild the portal. The simplest
way is to push a labeled ConfigMap to the workspace namespace:

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: my-template
  namespace: poddy-workspaces   # your workspaceNamespace
  labels:
    poddy.io/template: "true"
    poddy.io/template-name: my-template
    poddy.io/template-active: "true"
data:
  template.yaml: |
    name: my-template
    displayName: My template
    image: ghcr.io/my-org/my-workspace:latest
    parameters:
      - name: cpu
        default: "500m"
      - name: memory
        default: 1Gi
  pod.yaml: |
    apiVersion: v1
    kind: Pod
    spec: {}
```

```bash
kubectl -n poddy-workspaces apply -f my-template.yaml
```

The portal reloads within a few seconds and the template appears on the
**Templates** page. A template without an RBAC entry is public. To remove it:

```bash
kubectl -n poddy-workspaces delete configmap my-template
```

No portal restart or `helm upgrade` is required. If the workspace image is
private, add `imagePullSecrets` to the `pod.yaml` spec; the chart's top-level
`imagePullSecrets` only covers the portal pods.

## GitOps and one repository per team

Because templates are ordinary labeled ConfigMaps, a team can keep them in its
own repository and sync them with Argo CD or Flux into the workspace namespace.
The portal hot-reloads the catalog; no portal restart is needed.

- Keep one active ConfigMap per logical `poddy.io/template-name` in a namespace.
  Duplicates make the catalog ambiguous and the reload is rejected.
- Team releases of the `poddy-templates` chart should set
  `builtins.enabled=false` and use a distinct release name.
- Prefer Kustomize or a small Helm release when the team repository cannot run
  the main chart. Removing a template from Git deletes its ConfigMap and the
  portal drops it; existing workspaces keep their spec.
- See `deploy/helm/poddy-templates/README.md` for the multi-team rules and an
  example values file.

## Versioning and rollback

A template version is a labeled ConfigMap. To keep history, create one ConfigMap per version with the same `poddy.io/template-name` and a distinct `poddy.io/template-version`. Mark exactly one as active:

```yaml
metadata:
  name: node-2.0.0
  labels:
    poddy.io/template: "true"
    poddy.io/template-name: node
    poddy.io/template-version: "2.0.0"
    poddy.io/template-active: "true"
```

Rules:

- One active version per template. The portal rejects multiple active versions or multiple versions with none active, keeping the previous catalog.
- A single unversioned ConfigMap per template still works, so existing deployments keep working.
- The Templates page shows the version history and marks the active version; search also matches the version.
- The create dialog defaults to the active version but lets you start a workspace on any version still in the catalog. The API accepts `templateVersion` in `POST /api/workspaces`; omitting it uses the active version.
- Rollback does not need a portal restart.

Rollback with the Helm chart: keep both versions under `templates.<name>.versions`, then change `active`:

```bash
helm upgrade poddy-templates deploy/helm/poddy-templates -n poddy-workspaces \
  -f templates-values.yaml --set-string templates.node.active=1.0.0
```

Rollback with raw ConfigMaps: move the label to the old version:

```bash
kubectl -n poddy-workspaces label configmap node-1.0.0 poddy.io/template-active=true --overwrite
kubectl -n poddy-workspaces label configmap node-2.0.0 poddy.io/template-active-
```

The portal picks up the change through the watch. Old ConfigMaps can stay for history or be deleted once no longer needed. Existing workspaces keep their rendered spec until you upgrade or roll them back from the workspace **Version** row.

### Workspace upgrades and rollback

Open a workspace and use the **Version** row:

- The current version, the active version, and the full version history are shown.
- **Apply version** upgrades or rolls back that workspace to any version still present in the catalog.
- Parameters that no longer exist in the target version are dropped; missing required parameters fail the update instead of creating a broken workspace.
- Storage, owner, apps, schedule, and portal URL are preserved.
- A running workspace is recreated automatically; a stopped workspace is updated in place and keeps its volume.
- To change individual template parameters without switching versions, use **Details → Custom fields**. Storage, storage class, and app sidecars remain managed by their own controls.

The VS Code extension also reads the version from the connection payload. When the workspace is behind the active version, it shows an **Update now** notification after connecting and applies the update before opening the folder.

### Operator checklist

1. Build and push the workspace image, or reuse a published image such as `ghcr.io/slimaineb/poddy-workspace-base:latest`.
2. Add the template to the separate `poddy-templates` release, or `kubectl apply` a labeled ConfigMap. Use `poddy.io/template-version` and `poddy.io/template-active` to keep versions for rollback.
3. Check the portal logs:
   ```bash
   kubectl -n poddy-system logs deploy/poddy --tail=100
   ```
4. Open **Templates** in the portal, search for the new name, and set access if needed. A template with no RBAC entry is public.

No portal restart or `helm upgrade` of the portal is required. If the workspace image is private, add `imagePullSecrets` inside the template's `pod` spec; the portal chart's top-level `imagePullSecrets` only applies to the portal pods.

**ConfigMap size limit**: 1 MiB per ConfigMap. Templates are small; split large templates into separate ConfigMaps or bake them into a custom portal image.

## Building custom workspace images

### Base image contract

`ghcr.io/slimaineb/poddy-workspace-base` provides:
- OpenSSH server on port 22
- `dev` user (UID 1000), passwordless sudo
- `/home/dev` default home directory owned by `dev:dev` (templates may use another `workspacePath`, `workspaceUser`, UID, GID, or `fsGroup`)
- `/usr/local/bin/poddy-ssh-start` — writes `SSH_AUTHORIZED_KEY` to the workspace home's `.ssh/authorized_keys`, starts SSSD when configured, and starts `sshd`
- `/usr/local/bin/poddy-sssd-start` — installs `/etc/poddy/sssd/sssd.conf` and starts SSSD when the file is present
- `/usr/local/bin/poddy-shell` — login-shell wrapper that raises SSH session OOM scores so `sshd` survives memory pressure
- `/usr/local/bin/poddy` and `/usr/local/bin/poddy-agent` — the workspace CLI helpers and outbound agent
- `CMD ["/usr/sbin/sshd", "-D", "-e"]` (overridden by pod `command`)

The workspace binaries live in `/usr/local/bin`, not in the workspace home. The
Go template uses `<workspacePath>/go` only as `GOPATH`; the Go toolchain is
installed in `/usr/local/go`.

The pod defaults run `command: [{{ .SSHCommand | quote }}]`; a template can override it.
If you override the command, you are responsible for preparing
`authorized_keys` and starting `sshd`.

The default Helm configuration runs `poddy-agent` in the workspace container,
so custom workspace images must include `/usr/local/bin/poddy-agent`;
`poddy-ssh-start` starts it before `sshd`. The bundled workspace images already
include it.

The base image sets `dev`'s login shell to `poddy-shell`. It raises SSH session
OOM scores to 1000, so the kernel prefers killing user workloads over `sshd` and
the agent. If the workspace container has `CAP_SYS_RESOURCE` (a trusted template
can add it with `allowPrivileged: true`), `poddy-ssh-start` also lowers both to
-1000. Custom images should install `poddy-shell` and set it as the login shell
at build time when `/etc` is read-only; `poddy-ssh-start` otherwise updates
`/etc/passwd` at runtime.

The persistent home volume is mounted at the template's `workspacePath`
(`/home/dev` by default). It shadows the image's home directory, so put shell
defaults in `/etc/skel` (seeded on first start) or `/etc/profile.d`.
`poddy-ssh-start` copies `.bashrc`, `.profile`, and `.bash_logout` from
`/etc/skel` when they are missing. It also receives `PODDY_WORKSPACE_PATH`,
`PODDY_WORKSPACE_USER`, `PODDY_WORKSPACE_UID`, `PODDY_WORKSPACE_GID`, and
`PODDY_WORKSPACE_GROUPS`, creates or updates the user and its home, updates
`AllowUsers` in `sshd_config.d`, and writes keys under that path. Custom images
must include `shadow-utils` (`useradd`/`usermod`/`groupadd`) when they use a
workspace user that is not already baked into the image. Images that do not
start as root must prepare the user and home themselves.

The repository uses these Dockerfiles:

| Image | Dockerfile |
|-------|------------|
| Portal | `Dockerfile` |
| Workspace base | `docker/workspace/base/Dockerfile` |
| Go workspace | `docker/workspace/go/Dockerfile` |
| Node.js workspace | `docker/workspace/node/Dockerfile` |
| Python workspace | `docker/workspace/python/Dockerfile` |

### Dockerfile pattern

```dockerfile
ARG BASE_IMAGE=ghcr.io/your-org/poddy-workspace-base:latest
FROM ${BASE_IMAGE}

# Install your toolchain
RUN curl -fsSL https://deb.nodesource.com/setup_22.x | bash - \
 && apt-get install -y --no-install-recommends nodejs \
 && rm -rf /var/lib/apt/lists/*

WORKDIR /home/dev
EXPOSE 22
CMD ["/usr/sbin/sshd", "-D", "-e"]
```

**Build & publish (custom images only):**
```bash
docker build -f docker/workspace/base/Dockerfile -t ghcr.io/your-org/poddy-workspace-base:1 .
docker push ghcr.io/your-org/poddy-workspace-base:1

docker build -f examples/workspaces/node/Dockerfile \
  --build-arg BASE_IMAGE=ghcr.io/your-org/poddy-workspace-base:1 \
  -t ghcr.io/your-org/poddy-workspace-node:1 .
docker push ghcr.io/your-org/poddy-workspace-node:1
```

### Test locally

```bash
docker run --rm -p 2222:22 \
  -e SSH_AUTHORIZED_KEY="$(cat ~/.ssh/id_ed25519.pub)" \
  --entrypoint /usr/local/bin/poddy-ssh-start \
  ghcr.io/your-org/poddy-workspace-node:1

ssh -p 2222 dev@127.0.0.1
```

### VS Code in the browser

Poddy's defaults inject an
[OpenVSCode Server](https://github.com/gitpod-io/openvscode-server) sidecar when
the `browserVSCode` parameter is `"true"` (the built-in default). When the
sidecar is present, the workspace card shows a **VS Code Web** button that opens
a new browser tab. The portal authenticates the request, checks workspace
ownership, port-forwards to the sidecar, and proxies HTTP and WebSocket traffic.

The sidecar binds to `127.0.0.1:3000`, so it is only reachable through the
portal's port-forward, not from other pods or the internet. Set
`browserVSCode: "false"` to omit it. The container name must stay `code-server`;
the portal uses that name to decide whether to show the button, and the
`--server-base-path` value must match the portal path for the workspace.

Templates can override any part of the sidecar by defining a `code-server`
container. Only the fields they set replace the defaults:

```yaml
spec:
  containers:
    - name: code-server
      image: registry.example.com/mirror/openvscode-server:1
      resources:
        limits:
          memory: 2Gi
```

The default image comes from Docker Hub. If your cluster blocks Docker Hub,
mirror `gitpod/openvscode-server` to your registry and override the image as
above, or set `browserVSCode` to `"false"` to skip the sidecar. OpenVSCode
Server is MIT-licensed; the Gitpod image is only a published build, so mirroring
it under your own registry does not change the license.

### Image pull secrets

If your registry is private, add `imagePullSecrets` in the pod template:
```yaml
spec:
  imagePullSecrets:
    - name: my-registry-secret
  containers:
    ...
```
The Helm chart's top-level `imagePullSecrets` applies only to the portal pods. Use `workspace.imagePullSecrets` for every workspace pod, or add `imagePullSecrets` in the pod template for per-template credentials.

## Parameter handling details

- The UI sends `parameters` from the create dialog (only declared parameters).
- Deprecated API fields `cpu`, `memory`, `storage` in `CreateRequest` override parameters of the same name (for backward compatibility).
- `storage` and `storageClass` are special: if `storage` is non-empty, the portal creates a PVC named `poddy-<workspace>` in the workspace namespace using the given `storageClass` (or default). The defaults mount it at the template's `workspacePath` (`/home/dev` by default); a template can override the `workspace` volume or mount. Set `workspace.storageClass` in the Helm chart (or `PODDY_STORAGE_CLASS`) to apply a default when the template omits the parameter or leaves it empty.
- Set `workspace.imageRegistry` in the Helm chart (or `PODDY_IMAGE_REGISTRY`) as a global fallback for workspace and sidecar images. Set `workspace.imagePullSecrets` (or `PODDY_WORKSPACE_IMAGE_PULL_SECRETS`) for a private mirror; the Secrets must exist in the workspace namespace.
- Set `workspace.imageRegistryMap` (or `PODDY_IMAGE_REGISTRY_MAP`) for per-host mirrors. Keys are source hosts (`ghcr.io`, `docker.io`, `localhost:5000`) or `*`; values are target prefixes. Exact host wins, then `*`, then `imageRegistry`. An empty target leaves that host untouched. Poddy replaces the source host and keeps the repository path; already-rewritten images are left unchanged. Example:

  ```yaml
  workspace:
    imageRegistry: mirror.example.com/cache
    imageRegistryMap:
      ghcr.io: mirror.example.com/ghcr
      docker.io: mirror.example.com/docker
      "*": mirror.example.com/cache
  ```
- If you don't want a PVC, set `storage` default to `""` in your template. The defaults then use an `emptyDir`; a template can still define additional custom PVCs and Secret volumes.

## Validation & debugging

- `go test ./...` runs template validation tests.
- Start the portal with your `-templates-dir`; invalid templates log errors at startup.
- Create a workspace via the UI; check `kubectl -n <ns> get pods` and `kubectl -n <ns> logs poddy-<name>-0`.
- The pod template is rendered server-side; if rendering fails, the API returns 400 with the error.

## Example: Node.js workspace

The `poddy-templates` chart ships a default `node` template using `ghcr.io/slimaineb/poddy-workspace-node:latest`.
The files in `examples/templates/node/` and `examples/workspaces/node/` show how
to override it with a private image.

See `examples/templates/node/` and `examples/workspaces/node/`:
- `template.yaml` declares `cpu`, `memory`, `storage`, `storageClass`, `browserVSCode`.
- `pod.yaml` adds `NODE_ENV=development`.
- `Dockerfile` layers Node.js 22 on `poddy-workspace-base`.

To use it:
```bash
./poddy -templates-dir ./examples/templates ...
```
Or push it as a labeled ConfigMap / add it to the `poddy-templates` chart.
