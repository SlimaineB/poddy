{{- define "poddy.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "poddy.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "poddy.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "poddy.selectorLabels" -}}
app.kubernetes.io/name: {{ printf "%s-portal" (include "poddy.name" .) | trunc 63 | trimSuffix "-" }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "poddy.labels" -}}
helm.sh/chart: {{ include "poddy.chart" . }}
{{ include "poddy.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{- define "poddy.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
{{- default (include "poddy.fullname" .) .Values.serviceAccount.name -}}
{{- else -}}
{{- required "serviceAccount.name is required when serviceAccount.create=false" .Values.serviceAccount.name -}}
{{- end -}}
{{- end -}}

{{- define "poddy.workspaceNamespace" -}}
{{- .Values.workspaceNamespace | default .Release.Namespace -}}
{{- end -}}

{{- define "poddy.tokenSecretName" -}}
{{- if .Values.auth.existingSecret -}}
{{- .Values.auth.existingSecret -}}
{{- else -}}
{{- printf "%s-token" (include "poddy.fullname" .) -}}
{{- end -}}
{{- end -}}

{{- define "poddy.sshKeysName" -}}
{{- if .Values.ssh.existingKeysSecret -}}
{{- .Values.ssh.existingKeysSecret -}}
{{- else -}}
{{- printf "%s-ssh-keys" (include "poddy.fullname" .) -}}
{{- end -}}
{{- end -}}

{{/*
RBAC ConfigMap name used by the portal.
*/}}
{{- define "poddy.rbacConfigMapName" -}}
{{- if .Values.rbac.configMapName -}}
{{- .Values.rbac.configMapName -}}
{{- else -}}
{{- printf "%s-rbac" (include "poddy.fullname" .) -}}
{{- end -}}
{{- end -}}

{{/*
Workspace state ConfigMap name.
*/}}
{{- define "poddy.stateConfigMapName" -}}
{{- if .Values.workspaceState.configMapName -}}
{{- .Values.workspaceState.configMapName -}}
{{- else -}}
{{- printf "%s-state" (include "poddy.fullname" .) -}}
{{- end -}}
{{- end -}}

{{/*
Secret holding external auth configuration (encryption key and inline provider
client secrets). The portal stores per-user tokens in a different Secret.
*/}}
{{- define "poddy.externalAuthConfigSecretName" -}}
{{- printf "%s-external-auth-config" (include "poddy.fullname" .) -}}
{{- end -}}

{{/*
Secret where the portal stores encrypted per-user external auth tokens.
*/}}
{{- define "poddy.externalAuthTokenSecretName" -}}
{{- if .Values.externalAuth.tokenSecretName -}}
{{- .Values.externalAuth.tokenSecretName -}}
{{- else -}}
{{- printf "%s-external-auth" (include "poddy.fullname" .) -}}
{{- end -}}
{{- end -}}

{{/*
Secret holding the optional PostgreSQL connection string.
*/}}
{{- define "poddy.databaseSecretName" -}}
{{- if .Values.database.existingSecret -}}
{{- .Values.database.existingSecret -}}
{{- else -}}
{{- printf "%s-database" (include "poddy.fullname" .) -}}
{{- end -}}
{{- end -}}

{{- define "poddy.regionsSecretName" -}}
{{- if .Values.regionsExistingSecret -}}
{{- .Values.regionsExistingSecret -}}
{{- else -}}
{{- printf "%s-regions" (include "poddy.fullname" .) -}}
{{- end -}}
{{- end -}}

{{- define "poddy.regionKeySecretName" -}}
{{- if .Values.regionManager.existingSecret -}}
{{- .Values.regionManager.existingSecret -}}
{{- else -}}
{{- printf "%s-region-key" (include "poddy.fullname" .) -}}
{{- end -}}
{{- end -}}

{{- define "poddy.desktopSecretName" -}}
{{- if .Values.desktop.existingSecret -}}
{{- .Values.desktop.existingSecret -}}
{{- else -}}
{{- printf "%s-desktop" (include "poddy.fullname" .) -}}
{{- end -}}
{{- end -}}

{{/*
Secret holding S3 credentials for workspace volume backups.
*/}}
{{- define "poddy.backupSecretName" -}}
{{- if .Values.backup.s3.existingSecret -}}
{{- .Values.backup.s3.existingSecret -}}
{{- else -}}
{{- printf "%s-backup" (include "poddy.fullname" .) -}}
{{- end -}}
{{- end -}}

{{/*
Secret holding the workspace agent HMAC key.
*/}}
{{- define "poddy.agentSecretName" -}}
{{- if .Values.ssh.agent.existingSecret -}}
{{- .Values.ssh.agent.existingSecret -}}
{{- else -}}
{{- printf "%s-agent" (include "poddy.fullname" .) -}}
{{- end -}}
{{- end -}}

{{/*
URL injected into workspace pods for the outbound agent tunnel.
*/}}
{{- define "poddy.agentURL" -}}
{{- if .Values.ssh.agent.url -}}
{{- .Values.ssh.agent.url -}}
{{- else -}}
{{- printf "http://%s-agent.%s.svc:%d" (include "poddy.fullname" .) .Release.Namespace (int .Values.ssh.agent.port) -}}
{{- end -}}
{{- end -}}

{{/*
Secret holding the SSH certificate authority private key.
*/}}
{{- define "poddy.sshCASecretName" -}}
{{- if .Values.ssh.ca.existingSecret -}}
{{- .Values.ssh.ca.existingSecret -}}
{{- else -}}
{{- printf "%s-ssh-ca" (include "poddy.fullname" .) -}}
{{- end -}}
{{- end -}}

{{- define "poddy.sshHostKeySecretName" -}}
{{- if .Values.ssh.existingHostKeySecret -}}
{{- .Values.ssh.existingHostKeySecret -}}
{{- else -}}
{{- printf "%s-ssh-host-key" (include "poddy.fullname" .) -}}
{{- end -}}
{{- end -}}

{{- define "poddy.netmonName" -}}
{{- printf "%s-netmon" (include "poddy.name" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "poddy.netmonSelectorLabels" -}}
app.kubernetes.io/name: {{ include "poddy.netmonName" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/component: netmon
{{- end -}}

{{- define "poddy.netmonLabels" -}}
helm.sh/chart: {{ include "poddy.chart" . }}
{{ include "poddy.netmonSelectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{/*
Initial RBAC document used only when the mutable ConfigMap does not exist yet.
*/}}
{{- define "poddy.rbacSeed" -}}
admins:
{{- range .Values.rbac.admins }}
  - {{ . | quote }}
{{- end }}
auditors:
{{- range .Values.rbac.auditors }}
  - {{ . | quote }}
{{- end }}
teams:
{{- range $name, $team := .Values.rbac.teams }}
  {{ $name }}:
    members:
    {{- range $team.members }}
      - {{ . | quote }}
    {{- end }}
    {{- with $team.quota }}
    quota:
      {{- if hasKey . "maxWorkspaces" }}
      maxWorkspaces: {{ .maxWorkspaces }}
      {{- end }}
      {{- if .cpu }}
      cpu: {{ .cpu | quote }}
      {{- end }}
      {{- if .memory }}
      memory: {{ .memory | quote }}
      {{- end }}
      {{- if .storage }}
      storage: {{ .storage | quote }}
      {{- end }}
    {{- end }}
{{- end }}
userQuotas:
{{- range $identity, $quota := .Values.rbac.userQuotas }}
  {{ $identity | quote }}:
    {{- if hasKey $quota "maxWorkspaces" }}
    maxWorkspaces: {{ $quota.maxWorkspaces }}
    {{- end }}
    {{- if $quota.cpu }}
    cpu: {{ $quota.cpu | quote }}
    {{- end }}
    {{- if $quota.memory }}
    memory: {{ $quota.memory | quote }}
    {{- end }}
    {{- if $quota.storage }}
    storage: {{ $quota.storage | quote }}
    {{- end }}
{{- end }}
templates:
{{- range $name, $access := .Values.rbac.templates }}
  {{ $name }}:
    owners:
    {{- range $access.owners }}
      - {{ . | quote }}
    {{- end }}
    users:
    {{- range $access.users }}
      - {{ . | quote }}
    {{- end }}
    teams:
    {{- range $access.teams }}
      - {{ . | quote }}
    {{- end }}
{{- end }}
{{- end -}}
