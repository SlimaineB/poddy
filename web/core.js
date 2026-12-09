"use strict";

const token = new URLSearchParams(location.search).get("token") || "";

const state = {
  config: {},
  me: {},
  templates: [],
  teams: [],
  workspaces: [],
  workspaceInsights: {},
  topology: { totals: {}, users: [] },
  directory: { users: [], groups: [] },
  workspaceQuery: "",
  workspacePage: 1,
  workspacePerPage: 12,
  workspaceTotal: 0,
  workspacePages: 0,
  topologyPage: 1,
  topologyPerPage: 10,
  topologyQuery: "",
  userPage: 1,
  userPerPage: 20,
  userTotal: 0,
  userPages: 0,
  groupPage: 1,
  groupPerPage: 20,
  groupTotal: 0,
  groupPages: 0,
  teamQuery: "",
  teamPage: 1,
  teamPerPage: 20,
  teamTotal: 0,
  teamPages: 0,
  templatePage: 1,
  templatePerPage: 20,
  templateTotal: 0,
  templatePages: 0,
  templatePageItems: [],
  templatePageLoaded: false,
  topologyActive: false,
  mapActive: false,
  mapSelected: "",
  mapQuery: "",
  workspaceView: (() => {
    try {
      return localStorage.getItem("poddy.workspaceView") === "list" ? "list" : "cards";
    } catch {
      return "cards";
    }
  })(),
  templateQuery: "",
  userQuery: "",
  loaded: false,
  pollError: false,
  loading: false,
  reloadPending: false,
  workspacesEtag: "",
  sshWorkspace: null,
  confirmResolve: null,
  myQuota: null,
  accessRequests: [],
  accessRequestsAt: 0,
  accessRequestsLoading: false,
  detailWorkspace: null,
  detailRequest: 0,
  detailTab: "overview",
  manifests: null,
  manifestTab: "pod",
  detailPortsRequest: 0,
  portsWorkspace: null,
  portsRequest: 0,
  accessTemplate: null,
  accessCanEditOwners: false,
  editingTeam: null,
  userQuotas: [],
  quotaUser: "",
  quotaIdentity: "",
  quotaDetails: null,
  externalAuth: [],
  externalAuthEnabled: false,
  sshKeys: [],
  dotfiles: null,
  regionFilter: new URLSearchParams(location.search).get("region") || "",
  regionSummaries: [],
  regionSummaryRequest: 0,
  volumes: [],
  volumeSummary: {},
  volumeQuery: "",
  volumeFilter: "all",
  volumePage: 1,
  volumePerPage: 25,
  volumeTotal: 0,
  volumePages: 0,
  volumeRequest: 0,
  volumeBackupEnabled: false,
  volumeBackupVolume: null,
  volumeBackupRequest: 0,
  volumeBackups: [],
  volumeRestoreTargets: [],
  volumeRestoreKey: "",
  volumeRestoreName: "",
  volumeRestoreClean: false,
  pendingVolumeDelete: null,
  auditItems: [],
  auditPage: 1,
  auditPerPage: 50,
  auditTotal: 0,
  auditPages: 0,
  auditQuery: "",
  auditOutcome: "",
  auditAction: "",
  auditSince: "",
  auditUntil: "",
};

const els = {
  grid: document.getElementById("grid"),
  workspaceListWrap: document.getElementById("workspace-list-wrap"),
  workspaceList: document.getElementById("workspace-list"),
  workspaceSearch: document.getElementById("workspace-search"),
  empty: document.getElementById("empty"),
  emptyTitle: document.getElementById("empty-title"),
  emptyText: document.getElementById("empty-text"),
  loading: document.getElementById("loading"),
  count: document.getElementById("count"),
  workspacesPagination: document.getElementById("workspaces-pagination"),
  topologyPagination: document.getElementById("topology-pagination"),
  topologySearch: document.getElementById("topology-search"),
  mapSearch: document.getElementById("map-search"),
  themeToggle: document.getElementById("theme-toggle"),
  usersPagination: document.getElementById("users-pagination"),
  groupsPagination: document.getElementById("groups-pagination"),
  teamsPagination: document.getElementById("teams-pagination"),
  templatesPagination: document.getElementById("templates-pagination"),
  toasts: document.getElementById("toasts"),
  sshEndpoint: document.getElementById("ssh-endpoint"),
  vscodeExtension: document.getElementById("vscode-extension"),
  vscodeExtensionVersion: document.getElementById("vscode-extension-version"),
  vscodeExtensionRelease: document.getElementById("vscode-extension-release"),
  vscodeExtensionReleaseVersion: document.getElementById("vscode-extension-release-version"),
  vscodeExtensionDownload: document.getElementById("vscode-extension-download"),
  vscodeExtensionDownloadLabel: document.getElementById("vscode-extension-download-label"),
  userChip: document.getElementById("user-chip"),
  userName: document.getElementById("user-name"),
  userAvatar: document.getElementById("user-avatar"),
  logoutForm: document.getElementById("logout-form"),
  refresh: document.getElementById("refresh"),
  newWorkspace: document.getElementById("new-workspace"),
  createDialog: document.getElementById("create-dialog"),
  createForm: document.getElementById("create-form"),
  createSubmit: document.getElementById("create-submit"),
  createQuota: document.getElementById("create-quota"),
  nameInput: document.getElementById("workspace-name"),
  nameHint: document.getElementById("workspace-name-hint"),
  regionField: document.getElementById("region-field"),
  regionSelect: document.getElementById("region-select"),
  regionSwitcher: document.getElementById("region-switcher"),
  regionFilter: document.getElementById("region-filter"),
  regionInfo: document.getElementById("region-info"),
  regionsDialog: document.getElementById("regions-dialog"),
  regionsList: document.getElementById("regions-list"),
  regionsShowAll: document.getElementById("regions-show-all"),
  templateSelect: document.getElementById("template-select"),
  templateVersionSelect: document.getElementById("template-version-select"),
  templateDescription: document.getElementById("template-description"),
  createError: document.getElementById("create-error"),
  params: document.getElementById("params"),
  workspaceApps: document.getElementById("workspace-apps"),
  sshDialog: document.getElementById("ssh-dialog"),
  sshConfig: document.getElementById("ssh-config"),
  sshNote: document.getElementById("ssh-note"),
  sshIDEActions: document.getElementById("ssh-ide-actions"),
  copySSH: document.getElementById("copy-ssh"),
  workspaceDetailView: document.getElementById("workspace-detail-view"),
  detailBack: document.getElementById("detail-back"),
  detailTitle: document.getElementById("detail-title"),
  detailSubtitle: document.getElementById("detail-subtitle"),
  detailStatus: document.getElementById("detail-status"),
  detailActions: document.getElementById("detail-actions"),
  detailTabs: document.getElementById("detail-tabs"),
  detailList: document.getElementById("detail-list"),
  detailEnvironmentBody: document.getElementById("detail-environment-body"),
  detailQuotaBody: document.getElementById("detail-quota-body"),
  detailParametersForm: document.getElementById("detail-parameters-form"),
  detailParametersBody: document.getElementById("detail-parameters-body"),
  detailParametersHint: document.getElementById("detail-parameters-hint"),
  detailParametersSave: document.getElementById("detail-parameters-save"),
  detailLogsBody: document.getElementById("detail-logs-body"),
  detailLogsRefresh: document.getElementById("detail-logs-refresh"),
  detailManifests: document.getElementById("detail-manifests"),
  detailManifestsNote: document.getElementById("detail-manifests-note"),
  detailManifestsBody: document.getElementById("detail-manifests-body"),
  detailManifestsRefresh: document.getElementById("detail-manifests-refresh"),
  detailManifestsCopy: document.getElementById("detail-manifests-copy"),
  detailPortsBody: document.getElementById("detail-ports-body"),
  detailPortsRefresh: document.getElementById("detail-ports-refresh"),
  detailPortForm: document.getElementById("detail-port-form"),
  detailPortInput: document.getElementById("detail-port-input"),
  scheduleEnabled: document.getElementById("schedule-enabled"),
  scheduleTimezone: document.getElementById("schedule-timezone"),
  scheduleStart: document.getElementById("schedule-start"),
  scheduleStop: document.getElementById("schedule-stop"),
  detailScheduleForm: document.getElementById("detail-schedule-form"),
  detailScheduleEnabled: document.getElementById("detail-schedule-enabled"),
  detailScheduleTimezone: document.getElementById("detail-schedule-timezone"),
  detailScheduleStart: document.getElementById("detail-schedule-start"),
  detailScheduleStop: document.getElementById("detail-schedule-stop"),
  detailScheduleSave: document.getElementById("detail-schedule-save"),
  detailIdleForm: document.getElementById("detail-idle-form"),
  detailIdleMinutes: document.getElementById("detail-idle-minutes"),
  detailIdleKeep: document.getElementById("detail-idle-keep"),
  detailIdleSave: document.getElementById("detail-idle-save"),
  portsDialog: document.getElementById("ports-dialog"),
  portsTitle: document.getElementById("ports-title"),
  portsSubtitle: document.getElementById("ports-subtitle"),
  portsBody: document.getElementById("ports-body"),
  portsRefresh: document.getElementById("ports-refresh"),
  portsForm: document.getElementById("ports-form"),
  portsInput: document.getElementById("ports-input"),
  confirmDialog: document.getElementById("confirm-dialog"),
  confirmTitle: document.getElementById("confirm-title"),
  confirmText: document.getElementById("confirm-text"),
  confirmIcon: document.getElementById("confirm-icon"),
  confirmOk: document.getElementById("confirm-ok"),
  myQuotaSummary: document.getElementById("my-quota-summary"),
  myQuotaMeters: document.getElementById("my-quota-meters"),
  accessBanner: document.getElementById("access-banner"),
  accessBannerTitle: document.getElementById("access-banner-title"),
  accessBannerText: document.getElementById("access-banner-text"),
  accessBannerList: document.getElementById("access-banner-list"),
  accessDialog: document.getElementById("access-dialog"),
  accessText: document.getElementById("access-text"),
  accessRequest: document.getElementById("access-request"),
  detailAccess: document.getElementById("detail-access"),
  manageWorkspaces: document.getElementById("manage-workspaces"),
  manageVolumes: document.getElementById("manage-volumes"),
  manageFinops: document.getElementById("manage-finops"),
  manageMonitoring: document.getElementById("manage-monitoring"),
  manageMenu: document.getElementById("manage-menu"),
  manageConnections: document.getElementById("manage-connections"),
  manageUsers: document.getElementById("manage-users"),
  manageTeams: document.getElementById("manage-teams"),
  manageTemplates: document.getElementById("manage-templates"),
  manageEnv: document.getElementById("manage-env"),
  environmentView: document.getElementById("environment-view"),
  envBack: document.getElementById("env-back"),
  envCount: document.getElementById("env-count"),
  envForm: document.getElementById("env-form"),
  envScope: document.getElementById("env-scope"),
  envTarget: document.getElementById("env-target"),
  envTargetList: document.getElementById("env-target-list"),
  envScopeHint: document.getElementById("env-scope-hint"),
  envName: document.getElementById("env-name"),
  envValue: document.getElementById("env-value"),
  envSecret: document.getElementById("env-secret"),
  envFormError: document.getElementById("env-form-error"),
  envSave: document.getElementById("env-save"),
  envCancel: document.getElementById("env-cancel"),
  envRefresh: document.getElementById("env-refresh"),
  envList: document.getElementById("env-list"),
  manageAudit: document.getElementById("manage-audit"),
  userRole: document.getElementById("user-role"),
  workspacesView: document.getElementById("workspaces-view"),
  auditView: document.getElementById("audit-view"),
  auditBack: document.getElementById("audit-back"),
  auditRefresh: document.getElementById("audit-refresh"),
  auditSearch: document.getElementById("audit-search"),
  auditOutcome: document.getElementById("audit-outcome"),
  auditAction: document.getElementById("audit-action"),
  auditSince: document.getElementById("audit-since"),
  auditUntil: document.getElementById("audit-until"),
  auditApply: document.getElementById("audit-apply"),
  auditClear: document.getElementById("audit-clear"),
  auditCount: document.getElementById("audit-count"),
  auditLoading: document.getElementById("audit-loading"),
  auditEmpty: document.getElementById("audit-empty"),
  auditListWrap: document.getElementById("audit-list-wrap"),
  auditList: document.getElementById("audit-list"),
  auditPagination: document.getElementById("audit-pagination"),
  monitoringView: document.getElementById("monitoring-view"),
  monitoringBack: document.getElementById("monitoring-back"),
  monitoringRefresh: document.getElementById("monitoring-refresh"),
  monitoringUpdated: document.getElementById("monitoring-updated"),
  monitoringSummary: document.getElementById("monitoring-summary"),
  monitoringRange: document.getElementById("monitoring-range"),
  monitoringSource: document.getElementById("monitoring-source"),
  monitoringCharts: document.getElementById("monitoring-charts"),
  monitoringLoading: document.getElementById("monitoring-loading"),
  monitoringEmpty: document.getElementById("monitoring-empty"),
  monitoringListWrap: document.getElementById("monitoring-list-wrap"),
  monitoringList: document.getElementById("monitoring-list"),
  finopsView: document.getElementById("finops-view"),
  finopsBack: document.getElementById("finops-back"),
  finopsRefresh: document.getElementById("finops-refresh"),
  finopsUpdated: document.getElementById("finops-updated"),
  finopsSubtitle: document.getElementById("finops-subtitle"),
  finopsKpis: document.getElementById("finops-kpis"),
  finopsMessages: document.getElementById("finops-messages"),
  finopsOverviewPanel: document.getElementById("finops-overview-panel"),
  finopsOverviewNote: document.getElementById("finops-overview-note"),
  finopsOverviewCopy: document.getElementById("finops-overview-copy"),
  finopsOverview: document.getElementById("finops-overview"),
  finopsOverviewStats: document.getElementById("finops-overview-stats"),
  finopsBarsNote: document.getElementById("finops-bars-note"),
  finopsBars: document.getElementById("finops-bars"),
  finopsTeamsPanel: document.getElementById("finops-teams-panel"),
  finopsTeams: document.getElementById("finops-teams"),
  finopsLoading: document.getElementById("finops-loading"),
  finopsEmpty: document.getElementById("finops-empty"),
  finopsEmptyText: document.getElementById("finops-empty-text"),
  finopsListWrap: document.getElementById("finops-list-wrap"),
  finopsList: document.getElementById("finops-list"),
  finopsThresholdsPanel: document.getElementById("finops-thresholds-panel"),
  finopsThresholdsForm: document.getElementById("finops-thresholds-form"),
  finopsThresholdsError: document.getElementById("finops-thresholds-error"),
  finopsThresholdsSave: document.getElementById("finops-thresholds-save"),
  finopsThresholdsReset: document.getElementById("finops-thresholds-reset"),
  wasteIdleCPU: document.getElementById("waste-idle-cpu"),
  wasteIdleMemory: document.getElementById("waste-idle-memory"),
  wasteContended: document.getElementById("waste-contended"),
  wasteOversizedRatio: document.getElementById("waste-oversized-ratio"),
  wasteOversizedCPUMin: document.getElementById("waste-oversized-cpu-min"),
  wasteOversizedMemoryMin: document.getElementById("waste-oversized-memory-min"),
  detailMonitoring: document.getElementById("detail-monitoring"),
  detailMonitoringNote: document.getElementById("detail-monitoring-note"),
  detailMonitoringBody: document.getElementById("detail-monitoring-body"),
  detailMonitoringRange: document.getElementById("detail-monitoring-range"),
  detailMonitoringRefresh: document.getElementById("detail-monitoring-refresh"),
  volumesView: document.getElementById("volumes-view"),
  volumesBack: document.getElementById("volumes-back"),
  volumesRefresh: document.getElementById("volumes-refresh"),
  volumesSearch: document.getElementById("volumes-search"),
  volumesSummary: document.getElementById("volumes-summary"),
  volumesBackupHint: document.getElementById("volumes-backup-hint"),
  volumesCount: document.getElementById("volumes-count"),
  volumesLoading: document.getElementById("volumes-loading"),
  volumesEmpty: document.getElementById("volumes-empty"),
  volumesListWrap: document.getElementById("volumes-list-wrap"),
  volumesList: document.getElementById("volumes-list"),
  volumesPagination: document.getElementById("volumes-pagination"),
  volumeBackupsDialog: document.getElementById("volume-backups-dialog"),
  volumeBackupsTitle: document.getElementById("volume-backups-title"),
  volumeBackupsSubtitle: document.getElementById("volume-backups-subtitle"),
  volumeBackupsList: document.getElementById("volume-backups-list"),
  volumeBackupsRefresh: document.getElementById("volume-backups-refresh"),
  volumeBackupCreate: document.getElementById("volume-backup-create"),
  volumeBackupStatus: document.getElementById("volume-backup-status"),
  restoreDialog: document.getElementById("restore-dialog"),
  restoreText: document.getElementById("restore-text"),
  restoreTarget: document.getElementById("restore-target"),
  restoreTargetHint: document.getElementById("restore-target-hint"),
  restoreClean: document.getElementById("restore-clean"),
  restoreConfirm: document.getElementById("restore-confirm"),
  restoreError: document.getElementById("restore-error"),
  volumeDeleteDialog: document.getElementById("volume-delete-dialog"),
  volumeDeleteText: document.getElementById("volume-delete-text"),
  volumeDeleteConfirm: document.getElementById("volume-delete-confirm"),
  topologyView: document.getElementById("topology-view"),
  topologyCount: document.getElementById("topology-count"),
  topologyLoading: document.getElementById("topology-loading"),
  topologyEmpty: document.getElementById("topology-empty"),
  topologyGraph: document.getElementById("topology-graph"),
  topologyHint: document.getElementById("topology-hint"),
  topologyFit: document.getElementById("topology-fit"),
  topologyRelayout: document.getElementById("topology-relayout"),
  topologyZoomIn: document.getElementById("topology-zoom-in"),
  topologyZoomOut: document.getElementById("topology-zoom-out"),
  mapView: document.getElementById("map-view"),
  mapCount: document.getElementById("map-count"),
  mapEmpty: document.getElementById("map-empty"),
  mapContainer: document.getElementById("map-container"),
  mapSvg: document.getElementById("world-map"),
  mapGrid: document.getElementById("map-grid"),
  mapLand: document.getElementById("map-land"),
  mapConnections: document.getElementById("map-connections"),
  mapMarkers: document.getElementById("map-markers"),
  mapHud: document.getElementById("map-hud"),
  mapNetwork: document.getElementById("map-network"),
  mapDetail: document.getElementById("map-detail"),
  mapRegionsList: document.getElementById("map-regions-list"),
  mapFit: document.getElementById("map-fit"),
  mapReset: document.getElementById("map-reset"),
  mapZoomIn: document.getElementById("map-zoom-in"),
  mapZoomOut: document.getElementById("map-zoom-out"),
  usersView: document.getElementById("users-view"),
  userDetailView: document.getElementById("user-detail-view"),
  userDetailBack: document.getElementById("user-detail-back"),
  userDetailTitle: document.getElementById("user-detail-title"),
  userDetailTeams: document.getElementById("user-detail-teams"),
  userDetailQuota: document.getElementById("user-detail-quota"),
  userQuotaBack: document.getElementById("user-quota-back"),
  usersBack: document.getElementById("users-back"),
  usersSearch: document.getElementById("users-search"),
  usersCount: document.getElementById("users-count"),
  usersSummary: document.getElementById("users-summary"),
  usersList: document.getElementById("users-list"),
  groupsList: document.getElementById("groups-list"),
  connectionsView: document.getElementById("connections-view"),
  connectionsBack: document.getElementById("connections-back"),
  connectionsCount: document.getElementById("connections-count"),
  connectionsList: document.getElementById("connections-list"),
  externalAuthNotice: document.getElementById("external-auth-notice"),
  sshKeysView: document.getElementById("ssh-keys-view"),
  sshKeysBack: document.getElementById("ssh-keys-back"),
  sshKeysCount: document.getElementById("ssh-keys-count"),
  sshKeysList: document.getElementById("ssh-keys-list"),
  sshKeyForm: document.getElementById("ssh-key-form"),
  sshKeyInput: document.getElementById("ssh-key-input"),
  sshKeyFile: document.getElementById("ssh-key-file"),
  sshKeySave: document.getElementById("ssh-key-save"),
  sshKeyError: document.getElementById("ssh-key-error"),
  dotfilesForm: document.getElementById("dotfiles-form"),
  dotfilesURL: document.getElementById("dotfiles-url"),
  dotfilesBranch: document.getElementById("dotfiles-branch"),
  dotfilesSource: document.getElementById("dotfiles-source"),
  dotfilesHint: document.getElementById("dotfiles-hint"),
  dotfilesError: document.getElementById("dotfiles-error"),
  dotfilesSave: document.getElementById("dotfiles-save"),
  dotfilesClear: document.getElementById("dotfiles-clear"),
  teamsView: document.getElementById("teams-view"),
  teamDetailView: document.getElementById("team-detail-view"),
  teamDetailBack: document.getElementById("team-detail-back"),
  teamDetailCancel: document.getElementById("team-detail-cancel"),
  teamDetailDelete: document.getElementById("team-detail-delete"),
  teamsBack: document.getElementById("teams-back"),
  teamsCount: document.getElementById("teams-count"),
  teamsSearch: document.getElementById("teams-search"),
  templatesView: document.getElementById("templates-view"),
  templateDetailView: document.getElementById("template-detail-view"),
  templatesBack: document.getElementById("templates-back"),
  templateDetailBack: document.getElementById("template-detail-back"),
  templatesSearch: document.getElementById("templates-search"),
  templatesPageList: document.getElementById("templates-page-list"),
  templatesCount: document.getElementById("templates-count"),
  templateDetailTitle: document.getElementById("template-detail-title"),
  templateDetailDescription: document.getElementById("template-detail-description"),
  templateAccessForm: document.getElementById("template-access-form"),
  accessOwners: document.getElementById("access-owners"),
  accessUsers: document.getElementById("access-users"),
  accessTeams: document.getElementById("access-teams"),
  accessSave: document.getElementById("access-save"),
  teamsList: document.getElementById("teams-list"),
  teamForm: document.getElementById("team-form"),
  teamFormTitle: document.getElementById("team-form-title"),
  teamName: document.getElementById("team-name"),
  teamMembers: document.getElementById("team-members"),
  teamGroups: document.getElementById("team-groups"),
  teamNew: document.getElementById("team-new"),
  teamSave: document.getElementById("team-save"),
  teamQuotaWorkspaces: document.getElementById("team-quota-workspaces"),
  teamQuotaBackups: document.getElementById("team-quota-backups"),
  teamQuotaCPU: document.getElementById("team-quota-cpu"),
  teamQuotaMemory: document.getElementById("team-quota-memory"),
  teamQuotaStorage: document.getElementById("team-quota-storage"),
  teamQuotaGPU: document.getElementById("team-quota-gpu"),
  teamQuotaCPUUnit: document.getElementById("team-quota-cpu-unit"),
  teamQuotaMemoryUnit: document.getElementById("team-quota-memory-unit"),
  teamQuotaStorageUnit: document.getElementById("team-quota-storage-unit"),
  teamQuotaHint: document.getElementById("team-quota-hint"),
  teamQuotaPreview: document.getElementById("team-quota-preview"),
  quotaForm: document.getElementById("user-quota-form"),
  quotaIdentity: document.getElementById("user-quota-identity"),
  quotaAvatar: document.getElementById("user-quota-avatar"),
  quotaMode: document.getElementById("user-quota-mode"),
  quotaWorkspaces: document.getElementById("user-quota-workspaces"),
  quotaBackups: document.getElementById("user-quota-backups"),
  quotaCPU: document.getElementById("user-quota-cpu"),
  quotaMemory: document.getElementById("user-quota-memory"),
  quotaStorage: document.getElementById("user-quota-storage"),
  quotaGPU: document.getElementById("user-quota-gpu"),
  quotaCPUUnit: document.getElementById("user-quota-cpu-unit"),
  quotaMemoryUnit: document.getElementById("user-quota-memory-unit"),
  quotaStorageUnit: document.getElementById("user-quota-storage-unit"),
  quotaSave: document.getElementById("user-quota-save"),
  quotaClear: document.getElementById("user-quota-clear"),
  quotaStatus: document.getElementById("user-quota-status"),
  quotaMeters: document.getElementById("user-quota-meters"),
  quotaError: document.getElementById("user-quota-error"),
};

function withToken(url) {
  if (!token) return url;
  return `${url}${url.includes("?") ? "&" : "?"}token=${encodeURIComponent(token)}`;
}
const apiNotModified = Symbol("apiNotModified");
let pollTimer = 0;
function schedulePoll(delay) {
  clearTimeout(pollTimer);
  pollTimer = setTimeout(() => {
    if (document.hidden) {
      schedulePoll(30000);
      return;
    }
    load({ silent: true });
  }, delay);
}
function icon(name, className = "icon") {
  return `<svg class="${className}" aria-hidden="true"><use href="#icon-${name}"></use></svg>`;
}
async function api(path, options = {}) {
  const { withMeta = false, ...fetchOptions } = options;
  const headers = { ...(fetchOptions.headers || {}) };
  if (token) headers.Authorization = `Bearer ${token}`;
  if (fetchOptions.body) headers["Content-Type"] = "application/json";

  const res = await fetch(path, { ...fetchOptions, headers });
  if (res.status === 401) {
    location.href = `/login?next=${encodeURIComponent(location.pathname + location.search)}`;
    throw new Error("Your session has expired.");
  }
  if (res.status === 304) return apiNotModified;
  if (!res.ok) {
    const text = (await res.text()).trim();
    let message = text;
    try {
      const data = JSON.parse(text);
      message = data.error || message;
    } catch {
      // keep plain text
    }
    throw new Error(message || res.statusText);
  }
  const data = res.status === 204 ? null : await res.json();
  if (withMeta) return { data, etag: res.headers.get("ETag") || "" };
  return data;
}
function toast(message, type = "error") {
  const node = document.createElement("div");
  node.className = `toast${type === "success" ? " success" : ""}`;
  node.setAttribute("role", type === "success" ? "status" : "alert");
  node.setAttribute("aria-live", type === "success" ? "polite" : "assertive");
  node.innerHTML = `${icon(type === "success" ? "check" : "alert")}<div class="toast-message"></div><button class="toast-close" type="button" aria-label="Dismiss">${icon("x")}</button>`;
  node.querySelector(".toast-message").textContent = message;

  const close = () => node.remove();
  node.querySelector(".toast-close").addEventListener("click", close);
  while (els.toasts.children.length >= 3) els.toasts.firstElementChild.remove();
  els.toasts.append(node);
  setTimeout(close, 6500);
}
function confirmAction({ title = "Confirm action", message = "", confirmLabel = "Confirm", danger = true } = {}) {
  if (!els.confirmDialog) return Promise.resolve(window.confirm(message));
  if (state.confirmResolve) {
    const previous = state.confirmResolve;
    state.confirmResolve = null;
    previous(false);
  }
  if (els.confirmDialog.open) els.confirmDialog.close();
  els.confirmTitle.textContent = title;
  els.confirmText.textContent = message;
  els.confirmOk.textContent = confirmLabel;
  els.confirmOk.className = danger ? "button danger" : "button primary";
  if (els.confirmIcon) {
    els.confirmIcon.className = `confirm-icon ${danger ? "danger" : "info"}`;
    els.confirmIcon.innerHTML = icon(danger ? "alert" : "info");
  }
  els.confirmDialog.showModal();
  return new Promise((resolve) => {
    state.confirmResolve = resolve;
  });
}

function settleConfirm(value) {
  const resolve = state.confirmResolve;
  state.confirmResolve = null;
  if (els.confirmDialog && els.confirmDialog.open) els.confirmDialog.close();
  if (resolve) resolve(Boolean(value));
}

if (els.confirmOk) els.confirmOk.addEventListener("click", () => settleConfirm(true));
if (els.confirmDialog) els.confirmDialog.addEventListener("close", () => settleConfirm(false));

function humanize(name) {
  const known = {
    cpu: "CPU",
    memory: "Memory",
    storage: "Storage",
    storageClass: "Storage class",
    image: "Image",
  };
  if (known[name]) return known[name];
  return name
    .replace(/([a-z0-9])([A-Z])/g, "$1 $2")
    .replace(/^./, (c) => c.toUpperCase());
}
function pageURL(path, page, perPage, query = "") {
  const params = new URLSearchParams({ page: String(page), per_page: String(perPage) });
  if (query) params.set("q", query);
  if (state.regionFilter) params.set("region", state.regionFilter);
  return `${path}${path.includes("?") ? "&" : "?"}${params.toString()}`;
}
function renderPagination(container, meta, onPage) {
  if (!container) return;
  container.replaceChildren();
  const page = Number(meta?.page) || 1;
  const pages = Number(meta?.pages) || 0;
  if (pages <= 1) {
    container.hidden = true;
    return;
  }
  container.hidden = false;

  const info = document.createElement("span");
  info.className = "pagination-info";
  const total = Number(meta?.total) || 0;
  info.textContent = meta?.summary || `${total} item${total === 1 ? "" : "s"} · page ${page} of ${pages}`;

  const controls = document.createElement("span");
  controls.className = "pagination-controls";
  const previous = document.createElement("button");
  previous.type = "button";
  previous.className = "button ghost small";
  previous.textContent = "Previous";
  previous.disabled = page <= 1;
  previous.addEventListener("click", () => onPage(page - 1));
  const next = document.createElement("button");
  next.type = "button";
  next.className = "button ghost small";
  next.textContent = "Next";
  next.disabled = page >= pages;
  next.addEventListener("click", () => onPage(page + 1));
  controls.append(previous, next);
  container.append(info, controls);
}
function templateByName(name) {
  return state.templates.find((t) => t.name === name);
}
function statusClass(phase) {
  const value = String(phase || "").toLowerCase();
  if (value === "running") return "running";
  if (value === "pending" || value === "waiting" || value === "containercreating" || value === "podinitializing") return "pending";
  if (value === "failed" || value === "error" || value === "crashloopbackoff" || value === "imagepullbackoff") return "failed";
  if (value === "terminating") return "terminating";
  if (value === "stopped") return "stopped";
  return "";
}
function formatAge(iso) {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime()) || date.getFullYear() < 2000) return "";
  const seconds = Math.max(0, (Date.now() - date.getTime()) / 1000);
  for (const [suffix, size] of [["d", 86400], ["h", 3600], ["m", 60]]) {
    if (seconds >= size) return `${Math.floor(seconds / size)}${suffix} ago`;
  }
  return "just now";
}
function regionSlug(name) {
  return String(name || "").toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "") || "region";
}
function sshAlias(name, region) {
  return region ? `poddy-ssh-${regionSlug(region)}-${name}` : `poddy-ssh-${name}`;
}
function workspaceHome(workspace) {
  const value = typeof workspace === "string" ? "" : workspace.workspacePath;
  return typeof value === "string" && value.startsWith("/") ? value : "/home/dev";
}
function workspaceUser(workspace) {
  const value = typeof workspace === "string" ? "" : workspace.workspaceUser;
  return typeof value === "string" && value.trim() ? value.trim() : "dev";
}
function vscodeURL(workspace) {
  const name = typeof workspace === "string" ? workspace : workspace.name;
  const region = typeof workspace === "string" ? "" : workspace.region;
  return `vscode://vscode-remote/ssh-remote+${sshAlias(name, region)}${workspaceHome(workspace)}?windowId=_blank`;
}
function gatewayURL(workspace, alias) {
  const name = typeof workspace === "string" ? workspace : workspace.name;
  const region = typeof workspace === "string" ? "" : workspace.region;
  const params = new URLSearchParams({
    type: "ssh",
    host: alias || sshAlias(name, region),
    port: "22",
    user: workspaceUser(workspace),
    projectPath: workspaceHome(workspace),
  });
  return `jetbrains-gateway://connect#${params.toString()}`;
}
function browserVSCodeURL(name) {
  return `/api/workspaces/${encodeURIComponent(name)}/code/`;
}
function browserJupyterURL(name) {
  return `/api/workspaces/${encodeURIComponent(name)}/lab/`;
}
function sshConfigFor() {
  const keyPath = state.config.windowsSSHKeyPath || state.config.sshKeyPath || "~/.ssh/id_ed25519";
  const regions = Array.isArray(state.config.regions) && state.config.regions.length
    ? state.config.regions
    : [{ name: "", sshHost: state.config.sshHost, sshPort: state.config.sshPort }];
  let config = "# Poddy: works for all workspaces\n";
  for (const region of regions) {
    const slug = region.name ? `${regionSlug(region.name)}-` : "";
    const proxy = region.name ? `poddy-portal-${regionSlug(region.name)}` : "poddy-portal";
    config += `Host poddy-ssh-${slug}*\n`;
    config += "    User dev\n";
    config += `    ProxyCommand ssh -W %h:%p ${proxy}\n`;
    config += `    IdentityFile ${keyPath}\n`;
    config += "    IdentitiesOnly yes\n    StrictHostKeyChecking accept-new\n";
    config += "    LogLevel ERROR\n\n";
  }
  for (const region of regions) {
    const slug = region.name ? `${regionSlug(region.name)}-` : "";
    const proxy = region.name ? `poddy-portal-${regionSlug(region.name)}` : "poddy-portal";
    config += `Host ${proxy}\n`;
    config += `    HostName ${state.config.sshHost || "127.0.0.1"}\n`;
    config += `    Port ${state.config.sshPort || "2222"}\n`;
    config += "    User poddy\n";
    config += `    IdentityFile ${keyPath}\n`;
    config += "    IdentitiesOnly yes\n    StrictHostKeyChecking accept-new\n    LogLevel ERROR\n\n";
    void slug;
  }
  return config;
}
function renderConfig() {
  renderRegionOptions();
  renderRegionFilter();
  renderVSCodeExtension();
  if (typeof renderMonitoringConfig === "function") renderMonitoringConfig();
  if (!state.config.ssh) return;
  els.sshEndpoint.hidden = false;
  els.sshEndpoint.textContent = `SSH ${state.config.sshHost || "127.0.0.1"}:${state.config.sshPort || "2222"}`;
}
function renderVSCodeExtension() {
  const ext = state.config.vscodeExtension;
  const href = ext && (ext.downloadUrl || ext.releaseUrl);
  const version = ext && ext.version ? `v${ext.version}` : "";
  if (els.vscodeExtension) {
    els.vscodeExtension.hidden = !href || !version;
    if (href) els.vscodeExtension.href = href;
    els.vscodeExtension.title = version ? `Poddy Remote ${version}` : "Poddy Remote";
  }
  if (els.vscodeExtensionVersion) els.vscodeExtensionVersion.textContent = version;
  if (els.vscodeExtensionRelease) {
    els.vscodeExtensionRelease.hidden = !href || !version;
  }
  if (els.vscodeExtensionReleaseVersion) els.vscodeExtensionReleaseVersion.textContent = version;
  if (els.vscodeExtensionDownload && href) els.vscodeExtensionDownload.href = href;
  if (els.vscodeExtensionDownloadLabel) {
    els.vscodeExtensionDownloadLabel.textContent = ext && ext.downloadUrl ? "Download VSIX" : "View release";
  }
}
function configuredRegions() {
  return Array.isArray(state.config.regions) ? state.config.regions : [];
}
function regionDisplayName(name) {
  const region = configuredRegions().find((item) => item.name === name);
  return region ? region.displayName || region.name : name;
}
function regionSummaryFor(name) {
  return (state.regionSummaries || []).find((item) => item.name === name) || null;
}
function syncRegionURL() {
  const url = new URL(location.href);
  if (state.regionFilter) url.searchParams.set("region", state.regionFilter);
  else url.searchParams.delete("region");
  history.replaceState({}, "", url);
}
function renderRegionFilter() {
  if (!els.regionSwitcher || !els.regionFilter) return;
  const regions = configuredRegions();
  if (!regions.some((region) => region.name === state.regionFilter)) {
    state.regionFilter = "";
  }
  els.regionSwitcher.hidden = regions.length === 0;
  if (!regions.length) {
    syncRegionURL();
    renderRegionSummary();
    return;
  }

  els.regionFilter.replaceChildren();
  const all = document.createElement("option");
  all.value = "";
  all.textContent = "All regions";
  els.regionFilter.append(all);
  for (const region of regions) {
    const option = document.createElement("option");
    option.value = region.name;
    option.textContent = region.displayName || region.name;
    els.regionFilter.append(option);
  }
  els.regionFilter.value = state.regionFilter;
  syncRegionURL();
  renderRegionSummary();
}
function setRegionFilter(name, { reload = true } = {}) {
  const regions = configuredRegions();
  state.regionFilter = regions.some((region) => region.name === name) ? name : "";
  if (els.regionFilter) els.regionFilter.value = state.regionFilter;
  if (state.regionFilter && els.regionSelect) els.regionSelect.value = state.regionFilter;
  state.workspacePage = 1;
  state.topologyPage = 1;
  if (state.mapActive) state.mapSelected = state.regionFilter;
  syncRegionURL();
  renderRegionSummary();
  if (state.mapActive) {
    if (typeof renderMapIfVisible === "function") renderMapIfVisible();
    if (state.regionFilter) {
      if (typeof focusMapRegion === "function") focusMapRegion(state.regionFilter);
    } else if (typeof resetMapView === "function") {
      resetMapView();
    }
  }
  if (!reload) return;
  if (state.topologyActive) {
    if (typeof loadTopology === "function") loadTopology({ silent: true });
    return;
  }
  if (state.mapActive) return;
  if (els.volumesView && !els.volumesView.hidden) {
    if (typeof loadVolumes === "function") loadVolumes({ silent: true });
    return;
  }
  if (typeof load === "function") load({ silent: true });
}
async function loadRegionSummaries({ silent = false } = {}) {
  const regions = configuredRegions();
  if (!regions.length) {
    state.regionSummaries = [];
    renderRegionSummary();
    return;
  }
  const request = ++state.regionSummaryRequest;
  try {
    const data = await api("/api/regions");
    if (request !== state.regionSummaryRequest) return;
    state.regionSummaries = Array.isArray(data) ? data : [];
    renderRegionSummary();
    if (typeof renderMapIfVisible === "function") renderMapIfVisible();
    if (els.regionsDialog && els.regionsDialog.open) {
      renderRegionsList(state.regionSummaries);
    }
  } catch (err) {
    if (!silent) toast(err.message || "Failed to load region details.");
    if (els.regionsDialog && els.regionsDialog.open && els.regionsList) {
      els.regionsList.replaceChildren();
      const message = document.createElement("p");
      message.className = "hint";
      message.textContent = err.message || "Failed to load region details.";
      els.regionsList.append(message);
    }
  }
}
function renderRegionSummary() {
  const nodes = document.querySelectorAll("[data-region-summary]");
  const name = state.regionFilter;
  for (const node of nodes) {
    node.replaceChildren();
    node.hidden = !name;
  }
  if (!name) return;

  const region = configuredRegions().find((item) => item.name === name);
  const summary = regionSummaryFor(name);
  const displayName = region ? region.displayName || region.name : name;
  const available = summary ? Boolean(summary.available) : null;

  const head = document.createElement("div");
  head.className = "region-summary-head";
  const title = document.createElement("strong");
  title.textContent = displayName;
  const slug = document.createElement("span");
  slug.className = "badge neutral";
  slug.textContent = region ? region.name : name;
  head.append(title, slug);
  if (region && region.default) {
    const badge = document.createElement("span");
    badge.className = "badge neutral";
    badge.textContent = "default";
    head.append(badge);
  }
  if (available !== null) {
    const status = document.createElement("span");
    status.className = `region-status ${available ? "ok" : "down"}`;
    status.textContent = available ? "Available" : "Unavailable";
    head.append(status);
  }

  const parts = [];
  if (summary && available) {
    parts.push(`${summary.workspaces || 0} workspace${summary.workspaces === 1 ? "" : "s"}`);
    parts.push(`${summary.running || 0} running`);
    parts.push(`${summary.stopped || 0} stopped`);
  } else if (available === false) {
    parts.push("Region manager unavailable");
  } else {
    const total = Number(state.workspaceTotal) || 0;
    parts.push(`${total} workspace${total === 1 ? "" : "s"}`);
  }
  const sshHost = state.config.sshHost;
  const sshPort = state.config.sshPort;
  if (sshHost) parts.push(`SSH ${sshHost}:${sshPort || "22"}`);

  const meta = document.createElement("div");
  meta.className = "region-summary-meta";
  meta.textContent = parts.join(" · ");

  const body = document.createElement("div");
  body.className = "region-summary-body";
  body.append(head, meta);
  for (const node of nodes) node.append(body.cloneNode(true));
}
function renderRegionsList(summaries) {
  if (!els.regionsList) return;
  els.regionsList.replaceChildren();
  const regions = configuredRegions();
  if (!regions.length) {
    const empty = document.createElement("p");
    empty.className = "hint";
    empty.textContent = "No regions are configured.";
    els.regionsList.append(empty);
    return;
  }
  if (!summaries.length) {
    const loading = document.createElement("div");
    loading.className = "loading-small";
    loading.textContent = "Loading region details...";
    els.regionsList.append(loading);
    return;
  }

  for (const region of regions) {
    const summary = summaries.find((item) => item.name === region.name) || {};
    const available = Boolean(summary.available);
    const card = document.createElement("article");
    card.className = "region-card";

    const header = document.createElement("div");
    header.className = "region-card-header";
    const titleWrap = document.createElement("div");
    titleWrap.className = "region-card-title";
    const title = document.createElement("h3");
    title.textContent = region.displayName || region.name;
    const slug = document.createElement("span");
    slug.className = "badge neutral";
    slug.textContent = region.name;
    titleWrap.append(title, slug);
    if (region.default) {
      const badge = document.createElement("span");
      badge.className = "badge neutral";
      badge.textContent = "default";
      titleWrap.append(badge);
    }
    const status = document.createElement("span");
    status.className = `region-status ${available ? "ok" : "down"}`;
    status.textContent = available ? "Available" : "Unavailable";
    header.append(titleWrap, status);

    const stats = document.createElement("div");
    stats.className = "region-card-stats";
    for (const [value, label] of [
      [available ? summary.workspaces || 0 : "—", "workspaces"],
      [available ? summary.running || 0 : "—", "running"],
      [available ? summary.stopped || 0 : "—", "stopped"],
    ]) {
      const item = document.createElement("div");
      const number = document.createElement("strong");
      number.textContent = String(value);
      const text = document.createElement("span");
      text.textContent = label;
      item.append(number, text);
      stats.append(item);
    }

    const footer = document.createElement("div");
    footer.className = "region-card-footer";
    const sshHost = state.config.sshHost;
    const sshPort = state.config.sshPort;
    if (sshHost) {
      const endpoint = document.createElement("span");
      endpoint.className = "region-card-endpoint";
      endpoint.textContent = `SSH ${sshHost}:${sshPort || "22"}`;
      footer.append(endpoint);
    }
    const view = document.createElement("button");
    view.type = "button";
    view.className = "button ghost small";
    view.textContent = "View workspaces";
    view.disabled = !available;
    view.addEventListener("click", () => {
      if (els.regionsDialog) els.regionsDialog.close();
      state.topologyActive = false;
      state.mapActive = false;
      setRegionFilter(region.name);
      showView("workspaces");
      if (typeof syncWorkspaceViewButtons === "function") syncWorkspaceViewButtons();
    });
    footer.append(view);

    card.append(header, stats, footer);
    els.regionsList.append(card);
  }
}
function openRegions() {
  if (!els.regionsDialog) return;
  renderRegionsList(state.regionSummaries);
  els.regionsDialog.showModal();
  loadRegionSummaries({ silent: true });
}
function renderRegionOptions() {
  if (!els.regionSelect || !els.regionField) return;
  const regions = configuredRegions();
  els.regionSelect.replaceChildren();
  for (const region of regions) {
    const option = document.createElement("option");
    option.value = region.name;
    option.textContent = region.displayName || region.name;
    els.regionSelect.append(option);
  }
  const selected = regions.find((region) => region.name === state.regionFilter)
    || regions.find((region) => region.default)
    || regions[0];
  if (selected) els.regionSelect.value = selected.name;
  els.regionField.hidden = regions.length === 0;
}

function currentTimezone() {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

function timezoneOptions() {
  let zones = [];
  try {
    zones = Intl.supportedValuesOf("timeZone");
  } catch {
    zones = [];
  }
  if (!Array.isArray(zones) || !zones.length) {
    zones = [
      "UTC", "Europe/Paris", "Europe/London", "Europe/Berlin", "Europe/Madrid",
      "America/New_York", "America/Chicago", "America/Denver", "America/Los_Angeles",
      "America/Sao_Paulo", "Asia/Tokyo", "Asia/Shanghai", "Asia/Singapore",
      "Asia/Kolkata", "Australia/Sydney",
    ];
  }
  if (!zones.includes("UTC")) zones.unshift("UTC");
  const current = currentTimezone();
  if (current && !zones.includes(current)) zones.unshift(current);
  return zones;
}

function populateTimezones(select, value) {
  if (!select) return;
  const zones = timezoneOptions();
  select.replaceChildren();
  for (const zone of zones) {
    const option = document.createElement("option");
    option.value = zone;
    option.textContent = zone;
    select.append(option);
  }
  const preferred = value || currentTimezone();
  if (preferred) select.value = preferred;
  if (!select.value && zones.length) select.value = zones[0];
}

function syncScheduleFields(form, enabled) {
  if (!form) return;
  for (const field of form.querySelectorAll("[data-schedule-field]")) {
    field.disabled = !enabled;
  }
}

const SCHEDULE_DAY_ORDER = ["mon", "tue", "wed", "thu", "fri", "sat", "sun"];
const SCHEDULE_DAY_LABELS = { mon: "Mon", tue: "Tue", wed: "Wed", thu: "Thu", fri: "Fri", sat: "Sat", sun: "Sun" };

function scheduleDaysFromForm(form) {
  if (!form) return [];
  return [...form.querySelectorAll(".schedule-days input:checked")].map((input) => input.value);
}

function setScheduleDays(form, days) {
  if (!form) return;
  const everyDay = !Array.isArray(days) || days.length === 0;
  const selected = new Set(Array.isArray(days) ? days : []);
  for (const input of form.querySelectorAll(".schedule-days input")) {
    input.checked = everyDay || selected.has(input.value);
  }
}

function formatScheduleDays(days) {
  if (!Array.isArray(days) || !days.length || days.length === 7) return "Every day";
  const selected = SCHEDULE_DAY_ORDER.filter((day) => days.includes(day));
  if (selected.length === 5 && !selected.includes("sat") && !selected.includes("sun")) return "Weekdays";
  if (selected.length === 2 && selected.includes("sat") && selected.includes("sun")) return "Weekends";
  return selected.map((day) => SCHEDULE_DAY_LABELS[day] || day).join(", ");
}

function scheduleSummary(schedule) {
  if (!schedule || !schedule.enabled) return "";
  return `${formatScheduleDays(schedule.days)} ${schedule.start}–${schedule.stop} ${schedule.timezone}`;
}

function renderTemplateOptions() {
  els.templateSelect.replaceChildren();
  for (const template of state.templates) {
    const option = document.createElement("option");
    option.value = template.name;
    option.textContent = template.displayName || template.name;
    els.templateSelect.append(option);
  }
  if (state.templates.length) {
    els.templateSelect.value = state.templates[0].name;
  }
  renderParams();
  loadTemplateVersions();
}
let templateVersionsRequest = 0;
function renderTemplateVersionOptions(activeVersion, versions) {
  if (!els.templateVersionSelect) return;
  const selected = els.templateVersionSelect.value;
  els.templateVersionSelect.replaceChildren();
  const items = (Array.isArray(versions) ? versions : []).filter((item) => item && item.version);
  if (!items.length && activeVersion) {
    items.push({ version: activeVersion, active: true });
  }
  for (const item of items) {
    const option = document.createElement("option");
    option.value = item.version;
    option.textContent = item.version + (item.active ? " (active)" : "");
    els.templateVersionSelect.append(option);
  }
  if (!items.length) {
    const option = document.createElement("option");
    option.value = "";
    option.textContent = "Active";
    els.templateVersionSelect.append(option);
    return;
  }
  if (items.some((item) => item.version === selected)) {
    els.templateVersionSelect.value = selected;
  } else if (items.some((item) => item.version === activeVersion)) {
    els.templateVersionSelect.value = activeVersion;
  } else {
    els.templateVersionSelect.selectedIndex = 0;
  }
}
async function loadTemplateVersions() {
  const name = els.templateSelect.value;
  const template = templateByName(name);
  const activeVersion = template && template.version ? String(template.version) : "";
  const request = ++templateVersionsRequest;
  renderTemplateVersionOptions(activeVersion, []);
  if (!name) return;
  try {
    const versions = await api(`/api/templates/${encodeURIComponent(name)}/versions`);
    if (request !== templateVersionsRequest || els.templateSelect.value !== name) return;
    renderTemplateVersionOptions(activeVersion, versions);
  } catch {
    if (request === templateVersionsRequest) {
      renderTemplateVersionOptions(activeVersion, []);
    }
  }
}
function renderParams() {
  const template = templateByName(els.templateSelect.value);
  els.templateDescription.textContent = template ? template.description || "" : "";
  els.params.replaceChildren();
  renderAppSelection(template);
  if (!template) return;

  renderExternalAuthNotice();

  for (const parameter of template.parameters || []) {
    if (parameter.name === "browserVSCode" || parameter.name === "jupyterLab") continue;
    const field = document.createElement("div");
    field.className = "field param-field";

    const label = document.createElement("label");
    label.htmlFor = `param-${parameter.name}`;
    label.textContent = parameter.displayName || humanize(parameter.name);

    const type = String(parameter.type || "string").toLowerCase();
    const options = Array.isArray(parameter.options) ? parameter.options : [];
    let control;

    if (options.length) {
      control = document.createElement("select");
      for (const option of options) {
        const choice = document.createElement("option");
        choice.value = String(option.value ?? "");
        choice.textContent = option.label || option.name || option.value || "Default";
        if (option.description) choice.title = option.description;
        control.append(choice);
      }
      control.value = String(parameter.default ?? "");
      if (control.selectedIndex < 0) control.selectedIndex = 0;
    } else if (type === "boolean" || type === "bool") {
      control = document.createElement("select");
      for (const [value, text] of [["true", "Enabled"], ["false", "Disabled"]]) {
        const choice = document.createElement("option");
        choice.value = value;
        choice.textContent = text;
        control.append(choice);
      }
      control.value = String(parameter.default || "false") === "false" ? "false" : "true";
    } else {
      control = document.createElement("input");
      control.type = type === "number" ? "number" : "text";
      if (type === "number") control.step = "any";
      control.value = parameter.default || "";
      control.placeholder = parameter.required ? "Required" : "Optional";
      control.autocomplete = "off";
      control.spellcheck = false;
    }

    control.id = `param-${parameter.name}`;
    control.name = parameter.name;
    if (parameter.required) control.required = true;

    field.append(label, control);
    if (parameter.description) {
      const hint = document.createElement("p");
      hint.className = "hint";
      hint.textContent = parameter.description;
      field.append(hint);
    }
    if (parameter.name === "storage") {
      const warning = document.createElement("p");
      warning.className = "hint warning";
      warning.textContent = "Ephemeral home: files are lost when the workspace restarts, and desktop VS Code will reinstall its server each time.";
      const syncWarning = () => {
        warning.hidden = String(control.value).trim() !== "";
      };
      control.addEventListener("change", syncWarning);
      control.addEventListener("input", syncWarning);
      syncWarning();
      field.append(warning);
    }
    els.params.append(field);
  }
}

function templateParameter(template, name) {
  return (template?.parameters || []).find((parameter) => parameter.name === name) || null;
}

function appChoices(template) {
  if (!template || typeof IDE_INTEGRATIONS === "undefined") return [];
  const choices = [];
  for (const ide of IDE_INTEGRATIONS) {
    if (ide.kind === "gateway") continue;
    if (ide.id === "vscode-web" && !templateParameter(template, "browserVSCode")) continue;
    if (ide.id === "jupyterlab" && !templateParameter(template, "jupyterLab")) continue;
    choices.push(ide);
  }
  return choices;
}

function defaultApps() {
  return new Set(["vscode"]);
}

function renderAppSelection(template) {
  if (!els.workspaceApps) return;
  els.workspaceApps.replaceChildren();
  const defaults = defaultApps();
  for (const ide of appChoices(template)) {
    const label = document.createElement("label");
    label.className = "app-choice";
    const input = document.createElement("input");
    input.type = "checkbox";
    input.name = "app";
    input.value = ide.id;
    input.checked = defaults.has(ide.id);
    const sync = () => label.classList.toggle("selected", input.checked);
    input.addEventListener("change", sync);
    label.append(input);
    label.insertAdjacentHTML("beforeend", icon(ide.icon, ide.brand ? "icon brand-icon" : "icon"));
    const text = document.createElement("span");
    text.textContent = ide.label;
    label.append(text);
    sync();
    els.workspaceApps.append(label);
  }
}

function closeDialog(button) {
  button.closest("dialog")?.close();
}
function setFormError(element, message) {
  if (!element) return;
  element.textContent = message || "";
  element.hidden = !message;
}
function emptyInline(message) {
  const node = document.createElement("div");
  node.className = "empty-inline";
  node.textContent = message;
  return node;
}
function createEntryList(container, { placeholder = "", addLabel = "Add", suggest = "all", pageSize = 0, searchPlaceholder = "Filter entries" } = {}) {
  container.classList.add("entry-list");
  container.replaceChildren();

  const filter = document.createElement("input");
  filter.type = "search";
  filter.className = "entry-filter";
  filter.placeholder = searchPlaceholder;
  filter.autocomplete = "off";
  filter.spellcheck = false;

  const table = document.createElement("div");
  table.className = "entry-table";
  const empty = document.createElement("div");
  empty.className = "entry-empty";
  empty.textContent = "No entries yet.";

  const pager = document.createElement("div");
  pager.className = "entry-pagination";
  pager.hidden = true;
  const pagerInfo = document.createElement("span");
  pagerInfo.className = "entry-pagination-info";
  const pagerControls = document.createElement("span");
  pagerControls.className = "entry-pagination-controls";
  const previous = document.createElement("button");
  previous.type = "button";
  previous.className = "button ghost small";
  previous.textContent = "Previous";
  const next = document.createElement("button");
  next.type = "button";
  next.className = "button ghost small";
  next.textContent = "Next";
  pagerControls.append(previous, next);
  pager.append(pagerInfo, pagerControls);

  const addRow = document.createElement("div");
  addRow.className = "entry-add";
  const input = document.createElement("input");
  input.type = "text";
  input.className = "entry-input";
  input.placeholder = placeholder;
  input.autocomplete = "off";
  input.spellcheck = false;
  const addButton = document.createElement("button");
  addButton.type = "button";
  addButton.className = "button small";
  addButton.textContent = addLabel;
  const menu = document.createElement("div");
  menu.className = "entry-suggestions";
  menu.hidden = true;
  addRow.append(input, addButton, menu);
  container.append(filter, table, pager, addRow);

  let values = [];
  let readOnly = false;
  let active = -1;
  let suggestions = [];
  let page = 1;
  let filterText = "";

  const clean = (value) => String(value || "").trim();
  const same = (a, b) => a.toLowerCase() === b.toLowerCase();
  const pageCount = (total) => pageSize > 0 ? Math.max(1, Math.ceil(total / pageSize)) : 1;
  const filteredValues = () => {
    const query = filterText.trim().toLowerCase();
    if (!query) return values;
    return values.filter((value) => value.toLowerCase().includes(query));
  };

  function render() {
    table.replaceChildren();
    const filtered = filteredValues();
    const pages = pageCount(filtered.length);
    if (page > pages) page = pages;
    const start = pageSize > 0 ? (page - 1) * pageSize : 0;
    const visible = pageSize > 0 ? filtered.slice(start, start + pageSize) : filtered;

    if (!filtered.length) {
      empty.textContent = values.length ? "No entries match this filter." : "No entries yet.";
      table.append(empty);
    } else {
      for (const value of visible) {
        const row = document.createElement("div");
        row.className = "entry-row";
        const text = document.createElement("span");
        text.className = "entry-value";
        text.textContent = value;
        row.append(text);
        if (!readOnly) {
          const remove = document.createElement("button");
          remove.type = "button";
          remove.className = "button danger small";
          remove.textContent = "Remove";
          remove.addEventListener("click", () => removeValue(value));
          row.append(remove);
        }
        table.append(row);
      }
    }

    filter.hidden = pageSize <= 0;
    filter.disabled = readOnly;
    pager.hidden = pageSize <= 0 || pages <= 1;
    if (!pager.hidden) {
      pagerInfo.textContent = `${filtered.length} ${filtered.length === 1 ? "entry" : "entries"} · page ${page} of ${pages}`;
      previous.disabled = page <= 1;
      next.disabled = page >= pages;
    }
    input.disabled = readOnly;
    addButton.disabled = readOnly;
    addRow.hidden = readOnly;
    if (readOnly) menu.hidden = true;
  }

  function allSuggestions() {
    const users = Array.isArray(state.directory.users) ? state.directory.users : [];
    const groups = Array.isArray(state.directory.groups) ? state.directory.groups : [];
    if (suggest === "users") return users;
    if (suggest === "groups") return groups;
    return [...users, ...groups.map((group) => `group:${group}`)];
  }

  function updateSuggestions() {
    if (readOnly) {
      menu.hidden = true;
      return;
    }
    const query = input.value.trim().toLowerCase();
    suggestions = allSuggestions()
      .filter((value) => !values.some((selected) => same(selected, value)))
      .filter((value) => !query || value.toLowerCase().includes(query))
      .slice(0, 50);
    active = -1;
    menu.replaceChildren();
    if (!suggestions.length) {
      menu.hidden = true;
      return;
    }
    for (const value of suggestions) {
      const option = document.createElement("button");
      option.type = "button";
      option.className = "entry-suggestion";
      option.textContent = value;
      option.addEventListener("mousedown", (event) => {
        event.preventDefault();
        addValue(value);
      });
      menu.append(option);
    }
    menu.hidden = false;
  }

  function highlight(index) {
    const items = [...menu.querySelectorAll(".entry-suggestion")];
    items.forEach((item, itemIndex) => item.classList.toggle("active", itemIndex === index));
    items[index]?.scrollIntoView({ block: "nearest" });
  }

  function addValue(value) {
    value = clean(value);
    if (!value || readOnly) return;
    if (!values.some((selected) => same(selected, value))) values.push(value);
    input.value = "";
    filterText = "";
    filter.value = "";
    page = 1;
    render();
    updateSuggestions();
    input.focus();
  }

  function removeValue(value) {
    if (readOnly) return;
    values = values.filter((selected) => !same(selected, value));
    render();
    updateSuggestions();
    input.focus();
  }

  filter.addEventListener("input", () => {
    filterText = filter.value;
    page = 1;
    render();
  });
  filter.addEventListener("keydown", (event) => {
    if (event.key === "Enter") event.preventDefault();
  });
  previous.addEventListener("click", () => {
    page = Math.max(1, page - 1);
    render();
  });
  next.addEventListener("click", () => {
    page = Math.min(pageCount(filteredValues().length), page + 1);
    render();
  });

  input.addEventListener("input", updateSuggestions);
  input.addEventListener("focus", updateSuggestions);
  input.addEventListener("blur", () => setTimeout(() => { menu.hidden = true; }, 120));
  input.addEventListener("keydown", (event) => {
    if (event.key === "ArrowDown") {
      event.preventDefault();
      if (!menu.hidden) {
        active = Math.min(active + 1, suggestions.length - 1);
        highlight(active);
      }
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      if (!menu.hidden) {
        active = Math.max(active - 1, 0);
        highlight(active);
      }
    } else if (event.key === "Enter") {
      event.preventDefault();
      if (active >= 0 && suggestions[active]) addValue(suggestions[active]);
      else if (input.value.trim()) addValue(input.value);
    } else if (event.key === "Escape") {
      menu.hidden = true;
    }
  });
  addButton.addEventListener("click", () => addValue(input.value));

  function setValues(next) {
    values = [];
    for (const value of next || []) {
      const cleaned = clean(value);
      if (cleaned && !values.some((selected) => same(selected, cleaned))) values.push(cleaned);
    }
    page = 1;
    filterText = "";
    filter.value = "";
    render();
  }

  function setReadOnly(value) {
    readOnly = Boolean(value);
    render();
  }

  render();
  return {
    setValues,
    getValues: () => [...values],
    setReadOnly,
    focus: () => input.focus(),
  };
}

const entryLists = {
  owners: createEntryList(els.accessOwners, { placeholder: "owner@example.com", addLabel: "Add owner" }),
  users: createEntryList(els.accessUsers, { placeholder: "alice@example.com", addLabel: "Add user" }),
  teamMembers: createEntryList(els.teamMembers, { placeholder: "alice@example.com", addLabel: "Add user", suggest: "users", pageSize: 25, searchPlaceholder: "Filter members" }),
  teamGroups: createEntryList(els.teamGroups, { placeholder: "platform-team", addLabel: "Add group", suggest: "groups", pageSize: 25, searchPlaceholder: "Filter groups" }),
};
async function loadMe() {
  try {
    const res = await fetch("/api/me", {
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    });
    if (!res.ok) return;
    const me = await res.json();
    if (!me || !me.username) return;
    state.me = me;
    els.userChip.hidden = false;
    els.logoutForm.hidden = false;
    els.userName.textContent = me.username;
    els.userAvatar.textContent = me.username.slice(0, 1).toUpperCase();
    if (me.email) els.userChip.title = `Account settings — ${me.email}`;

    const owned = Array.isArray(me.ownedTemplates) ? me.ownedTemplates : [];
    els.userRole.hidden = true;
    els.userRole.classList.remove("owner");
    els.manageUsers.hidden = true;
    els.manageTeams.hidden = true;
    els.manageTemplates.hidden = true;
    els.manageAudit.hidden = true;
    if (me.isAdmin) {
      els.userRole.hidden = false;
      els.userRole.textContent = "admin";
      els.manageUsers.hidden = false;
      els.manageTeams.hidden = false;
      els.manageTemplates.hidden = false;
    } else if (owned.length) {
      els.userRole.hidden = false;
      els.userRole.textContent = "owner";
      els.userRole.classList.add("owner");
      els.manageUsers.hidden = false;
      els.manageTemplates.hidden = false;
    } else if (me.canViewAudit) {
      els.userRole.hidden = false;
      els.userRole.textContent = "auditor";
    }
    els.manageAudit.hidden = !me.canViewAudit;
    syncManageMenu();
  } catch {
    // The server redirects unauthenticated page loads to the login page.
  }
}
let activeActionMenu = null;

function closeActionMenu() {
  if (!activeActionMenu) return;
  activeActionMenu.panel.remove();
  activeActionMenu.trigger.setAttribute("aria-expanded", "false");
  activeActionMenu = null;
}

function openActionMenu(trigger, panel) {
  closeActionMenu();
  panel.hidden = false;
  document.body.append(panel);
  const maxWidth = Math.max(180, window.innerWidth - 16);
  const width = Math.min(panel.offsetWidth || 230, maxWidth);
  panel.style.width = `${width}px`;
  const rect = trigger.getBoundingClientRect();
  let left = rect.right - width;
  if (left < 8) left = 8;
  let top = rect.bottom + 6;
  const height = panel.offsetHeight || 0;
  if (top + height > window.innerHeight - 8) top = Math.max(8, rect.top - height - 6);
  panel.style.left = `${left}px`;
  panel.style.top = `${top}px`;
  trigger.setAttribute("aria-expanded", "true");
  activeActionMenu = { trigger, panel };
}

function toggleActionMenu(trigger, panel, event) {
  if (event) event.stopPropagation();
  if (activeActionMenu && activeActionMenu.trigger === trigger) {
    closeActionMenu();
    return;
  }
  openActionMenu(trigger, panel);
}

function actionMenuPanel(items) {
  const panel = document.createElement("div");
  panel.className = "action-menu-panel";
  panel.setAttribute("role", "menu");
  for (const item of items) {
    if (!item) continue;
    if (item.separator) {
      const rule = document.createElement("div");
      rule.className = "action-menu-separator";
      panel.append(rule);
      continue;
    }
    if (item.heading) {
      const heading = document.createElement("span");
      heading.className = "action-menu-heading";
      heading.textContent = item.heading;
      panel.append(heading);
      continue;
    }
    const element = document.createElement(item.href ? "a" : "button");
    element.className = "action-menu-item";
    if (item.href) {
      element.href = item.href;
      if (item.target) {
        element.target = item.target;
        element.rel = "noopener";
      }
    } else {
      element.type = "button";
    }
    if (item.danger) element.classList.add("danger");
    if (item.title) element.title = item.title;
    const iconName = item.icon || "external";
    element.innerHTML = `${icon(iconName, item.brand ? "icon brand-icon" : "icon")}<span></span>`;
    element.querySelector("span").textContent = item.label;
    if (item.description) {
      const description = document.createElement("small");
      description.textContent = item.description;
      element.append(description);
    }
    if (item.disabled) {
      element.classList.add("disabled");
      element.setAttribute("aria-disabled", "true");
      element.tabIndex = -1;
      if (element.tagName === "A") element.removeAttribute("href");
      else element.disabled = true;
    }
    element.addEventListener("click", (event) => {
      if (item.disabled) {
        event.preventDefault();
        return;
      }
      closeActionMenu();
      if (item.onSelect) item.onSelect(event);
    });
    panel.append(element);
  }
  return panel;
}

function actionMenuOverflow(items, { title = "More actions", className = "icon-button" } = {}) {
  const trigger = document.createElement("button");
  trigger.type = "button";
  trigger.className = className;
  trigger.title = title;
  trigger.setAttribute("aria-label", title);
  trigger.setAttribute("aria-haspopup", "menu");
  trigger.setAttribute("aria-expanded", "false");
  trigger.innerHTML = icon("more");
  const panel = actionMenuPanel(items);
  trigger.addEventListener("click", (event) => toggleActionMenu(trigger, panel, event));
  return trigger;
}

document.addEventListener("click", (event) => {
  if (!activeActionMenu) return;
  if (activeActionMenu.panel.contains(event.target)) return;
  if (activeActionMenu.trigger.contains(event.target)) return;
  closeActionMenu();
});

document.addEventListener("keydown", (event) => {
  if (event.key === "Escape") closeActionMenu();
});

window.addEventListener("resize", closeActionMenu);
window.addEventListener("scroll", (event) => {
  if (activeActionMenu && activeActionMenu.panel.contains(event.target)) return;
  closeActionMenu();
}, true);

function storedTheme() {
  try {
    const value = localStorage.getItem("poddy.theme");
    return value === "dark" || value === "light" ? value : "";
  } catch {
    return "";
  }
}

function systemTheme() {
  return window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
}

function applyTheme(theme, { persist = false } = {}) {
  const next = theme === "dark" ? "dark" : "light";
  document.documentElement.dataset.theme = next;
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta) meta.setAttribute("content", next === "dark" ? "#0b1120" : "#4f46e5");
  if (els.themeToggle) {
    const label = next === "dark" ? "Switch to light mode" : "Switch to dark mode";
    els.themeToggle.title = label;
    els.themeToggle.setAttribute("aria-label", label);
    els.themeToggle.setAttribute("aria-pressed", String(next === "dark"));
  }
  if (persist) {
    try {
      localStorage.setItem("poddy.theme", next);
    } catch {
      // ignore storage failures
    }
  }
}

function initTheme() {
  applyTheme(storedTheme() || document.documentElement.dataset.theme || systemTheme());
  if (!els.themeToggle) return;
  els.themeToggle.addEventListener("click", () => {
    applyTheme(document.documentElement.dataset.theme === "dark" ? "light" : "dark", { persist: true });
  });
  if (window.matchMedia) {
    const media = window.matchMedia("(prefers-color-scheme: dark)");
    if (media.addEventListener) {
      media.addEventListener("change", () => {
        if (!storedTheme()) applyTheme(systemTheme());
      });
    }
  }
}

initTheme();

function showView(name) {
  els.workspacesView.hidden = name !== "workspaces";
  els.workspaceDetailView.hidden = name !== "workspace-detail";
  els.volumesView.hidden = name !== "volumes";
  els.monitoringView.hidden = name !== "monitoring";
  els.finopsView.hidden = name !== "finops";
  els.topologyView.hidden = name !== "topology";
  els.mapView.hidden = name !== "map";
  els.connectionsView.hidden = name !== "connections";
  els.sshKeysView.hidden = name !== "ssh-keys";
  els.usersView.hidden = name !== "users";
  els.userDetailView.hidden = name !== "user-detail";
  els.teamsView.hidden = name !== "teams";
  els.teamDetailView.hidden = name !== "team-detail";
  els.templatesView.hidden = name !== "templates";
  els.environmentView.hidden = name !== "environment";
  els.templateDetailView.hidden = name !== "template";
  els.auditView.hidden = name !== "audit";
  const active = name === "workspaces" || name === "workspace-detail" || name === "topology" || name === "map" ? els.manageWorkspaces
    : name === "volumes" ? els.manageVolumes
    : name === "finops" ? els.manageFinops
    : name === "monitoring" ? els.manageMonitoring
    : name === "connections" ? els.manageConnections
    : (name === "users" || name === "user-detail") ? els.manageUsers
    : (name === "teams" || name === "team-detail") ? els.manageTeams
    : (name === "templates" || name === "template") ? els.manageTemplates
    : name === "environment" ? els.manageEnv
    : name === "audit" ? els.manageAudit
    : null;
  for (const button of [els.manageWorkspaces, els.manageVolumes, els.manageFinops, els.manageMonitoring, els.manageConnections, els.manageUsers, els.manageTeams, els.manageTemplates, els.manageEnv, els.manageAudit]) {
    if (!button) continue;
    button.classList.toggle("active", button === active);
    if (button === active) button.setAttribute("aria-current", "page");
    else button.removeAttribute("aria-current");
  }
  if (els.manageMenu) {
    els.manageMenu.classList.toggle("active", Boolean(active && els.manageMenu.contains(active)));
    els.manageMenu.open = false;
  }
  syncManageMenu();
  window.scrollTo({ top: 0 });
}

function syncManageMenu() {
  if (!els.manageMenu) return;
  for (const section of els.manageMenu.querySelectorAll("[data-nav-section]")) {
    const visible = [...section.querySelectorAll("button")].some((button) => !button.hidden);
    section.hidden = !visible;
  }
}
