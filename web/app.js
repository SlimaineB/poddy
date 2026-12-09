"use strict";

async function init() {
  await loadMe();
  const externalAuthPromise = loadExternalAuth();
  const authError = new URLSearchParams(location.search).get("externalAuthError");
  if (authError) {
    toast(authError);
    const url = new URL(location.href);
    url.searchParams.delete("externalAuthError");
    history.replaceState({}, "", url);
  }
  try {
    const [templates, config] = await Promise.all([api("/api/templates"), api("/api/config")]);
    state.templates = Array.isArray(templates) ? templates : [];
    state.config = config || {};
    renderTemplateOptions();
    renderConfig();
    renderTemplateManager();
  } catch (err) {
    toast(err.message || "Failed to load portal configuration.");
  }

  await load();
  loadMyQuota();
  loadAccessRequests();
  await externalAuthPromise;
  const initialView = new URLSearchParams(location.search).get("view");
  if (initialView === "topology") {
    await openTopology();
  } else if (initialView === "map") {
    await openMap();
  } else if (initialView === "volumes") {
    openVolumes();
  } else if (initialView === "audit") {
    await openAudit();
  } else if (initialView === "monitoring" && typeof openMonitoring === "function") {
    await openMonitoring();
  } else if (initialView === "finops" && typeof openFinOps === "function") {
    await openFinOps();
  }
}

document.addEventListener("visibilitychange", () => {
  if (!document.hidden) {
    clearTimeout(pollTimer);
    load({ silent: true });
  }
});

document.querySelectorAll("[data-close]").forEach((button) => {
  button.addEventListener("click", () => closeDialog(button));
});

document.querySelectorAll("[data-create]").forEach((button) => {
  button.addEventListener("click", openCreate);
});

els.newWorkspace.addEventListener("click", openCreate);

els.refresh.addEventListener("click", async () => {
  els.refresh.classList.add("spinning");
  try {
    if (els.auditView && !els.auditView.hidden) {
      await loadAudit({ silent: true });
    } else if (els.monitoringView && !els.monitoringView.hidden && typeof loadMonitoring === "function") {
      await loadMonitoring({ silent: true });
    } else if (els.volumesView && !els.volumesView.hidden) {
      await loadVolumes({ silent: true });
    } else {
      await load();
      await loadMyQuota();
      await loadAccessRequests({ silent: true });
    }
  } finally {
    els.refresh.classList.remove("spinning");
  }
});

els.regionFilter.addEventListener("change", () => setRegionFilter(els.regionFilter.value));
els.regionInfo.addEventListener("click", openRegions);
els.regionsShowAll.addEventListener("click", () => {
  els.regionsDialog.close();
  state.topologyActive = false;
  state.mapActive = false;
  setRegionFilter("");
  showView("workspaces");
  if (typeof syncWorkspaceViewButtons === "function") syncWorkspaceViewButtons();
});

els.templateSelect.addEventListener("change", () => {
  renderParams();
  loadTemplateVersions();
});
els.createForm.addEventListener("input", () => setFormError(els.createError, ""));
els.scheduleEnabled.addEventListener("change", () => syncScheduleFields(els.createForm, els.scheduleEnabled.checked));
els.detailScheduleEnabled.addEventListener("change", () => syncScheduleFields(els.detailScheduleForm, els.detailScheduleEnabled.checked));
els.detailScheduleForm.addEventListener("submit", saveSchedule);
els.detailIdleForm.addEventListener("submit", saveIdleTimeout);
els.detailParametersForm.addEventListener("submit", saveWorkspaceParameters);
els.detailIdleKeep.addEventListener("click", toggleKeepRunning);

els.createForm.addEventListener("submit", async (event) => {
  event.preventDefault();
  const form = event.target;
  const data = new FormData(form);
  const template = templateByName(els.templateSelect.value);
  const apps = data.getAll("app").map(String);
  const parameters = {};

  if (template) {
    for (const parameter of template.parameters || []) {
      if (parameter.name === "browserVSCode" || parameter.name === "jupyterLab") continue;
      parameters[parameter.name] = String(data.get(parameter.name) || "").trim();
    }
  }

  const body = {
    name: String(data.get("name") || "").trim(),
    template: els.templateSelect.value,
    parameters,
    apps,
  };
  const templateVersion = String(data.get("templateVersion") || "").trim();
  if (templateVersion) body.templateVersion = templateVersion;
  const region = String(data.get("region") || "").trim();
  if (region) body.region = region;
  if (data.get("scheduleEnabled") === "on") {
    const timezone = String(data.get("scheduleTimezone") || "").trim();
    const start = String(data.get("scheduleStart") || "").trim();
    const stop = String(data.get("scheduleStop") || "").trim();
    const days = scheduleDaysFromForm(form);
    if (!timezone || !start || !stop) {
      setFormError(els.createError, "Choose a time zone and start/stop times.");
      return;
    }
    if (!days.length) {
      setFormError(els.createError, "Select at least one working day.");
      return;
    }
    body.schedule = { enabled: true, timezone, days, start, stop };
  }

  const original = els.createSubmit.innerHTML;
  setFormError(els.createError, "");
  els.createSubmit.disabled = true;
  els.createSubmit.innerHTML = `<span class="spinner small"></span>Creating`;

  try {
    const workspace = await api("/api/workspaces", {
      method: "POST",
      body: JSON.stringify(body),
    });
    els.createDialog.close();
    els.createForm.reset();
    setFormError(els.createError, "");
    toast(`Workspace ${workspace.name} is being created.`, "success");
    if (region && state.regionFilter && region !== state.regionFilter) {
      setRegionFilter(region, { reload: false });
    }
    await load();
    await loadMyQuota();
    await loadAccessRequests({ silent: true });
  } catch (err) {
    setFormError(els.createError, err.message || "Failed to create workspace.");
    if (String(err.message || "").includes("external auth")) {
      await loadExternalAuth();
      renderExternalAuthNotice();
    }
  } finally {
    els.createSubmit.disabled = false;
    els.createSubmit.innerHTML = original;
    renderExternalAuthNotice();
  }
});

let workspaceSearchTimer = 0;
els.workspaceSearch.addEventListener("input", () => {
  state.workspaceQuery = els.workspaceSearch.value;
  state.workspacePage = 1;
  clearTimeout(workspaceSearchTimer);
  workspaceSearchTimer = setTimeout(() => load({ silent: true }), 250);
});
let topologySearchTimer = 0;
els.topologySearch.addEventListener("input", () => {
  state.topologyQuery = els.topologySearch.value;
  state.topologyPage = 1;
  clearTimeout(topologySearchTimer);
  topologySearchTimer = setTimeout(() => loadTopology({ silent: true }), 250);
});
if (els.mapSearch) {
  els.mapSearch.addEventListener("input", () => {
    state.mapQuery = els.mapSearch.value;
    renderMapIfVisible();
  });
}
els.manageWorkspaces.addEventListener("click", () => {
  state.topologyActive = false;
  state.mapActive = false;
  showView("workspaces");
  syncWorkspaceViewButtons();
  load({ silent: true });
});
els.manageConnections.addEventListener("click", openConnections);
els.connectionsBack.addEventListener("click", () => showView("workspaces"));
els.manageUsers.addEventListener("click", openUsers);
els.manageTeams.addEventListener("click", openTeams);
els.manageTemplates.addEventListener("click", openTemplates);
document.addEventListener("click", (event) => {
  if (els.manageMenu && els.manageMenu.open && !els.manageMenu.contains(event.target)) {
    els.manageMenu.open = false;
  }
});
document.addEventListener("keydown", (event) => {
  if (event.key === "Escape" && els.manageMenu && els.manageMenu.open) {
    els.manageMenu.open = false;
    const toggle = els.manageMenu.querySelector("summary");
    if (toggle) toggle.focus();
  }
});
els.manageEnv.addEventListener("click", openEnvironment);
els.manageAudit.addEventListener("click", openAudit);
els.auditBack.addEventListener("click", () => showView("workspaces"));
els.envBack.addEventListener("click", () => showView("workspaces"));
els.envScope.addEventListener("change", () => setEnvironmentScope(els.envScope.value));
els.envTarget.addEventListener("change", () => {
  envState.target = els.envTarget.value.trim();
  resetEnvironmentForm();
  loadEnvironment();
});
els.envForm.addEventListener("submit", saveEnvironment);
els.envCancel.addEventListener("click", () => {
  resetEnvironmentForm();
  els.envName.readOnly = false;
  els.envSecret.disabled = false;
});
els.envSecret.addEventListener("change", () => {
  els.envValue.type = els.envSecret.checked ? "password" : "text";
});
els.envRefresh.addEventListener("click", loadEnvironment);
els.teamNew.addEventListener("click", newTeam);
els.teamForm.addEventListener("submit", saveTeam);
els.teamDetailBack.addEventListener("click", () => showView("teams"));
els.teamDetailCancel.addEventListener("click", () => showView("teams"));
els.teamDetailDelete.addEventListener("click", () => {
  if (state.editingTeam) deleteTeam({ name: state.editingTeam });
});
let teamSearchTimer = 0;
els.teamsSearch.addEventListener("input", () => {
  state.teamQuery = els.teamsSearch.value;
  state.teamPage = 1;
  clearTimeout(teamSearchTimer);
  teamSearchTimer = setTimeout(() => {
    refreshTeams({ paginated: true, page: 1, summary: true }).then(renderTeamsPagination);
  }, 250);
});
for (const input of Object.values(quotaInputs("team"))) input.addEventListener("input", renderTeamQuotaPreview);
for (const input of Object.values(quotaInputs("user"))) input.addEventListener("input", updateUserQuotaPreview);
els.quotaForm.addEventListener("submit", saveUserQuota);
if (els.quotaClear) els.quotaClear.addEventListener("click", clearUserQuota);
els.usersBack.addEventListener("click", () => showView("workspaces"));
els.userDetailBack.addEventListener("click", () => showView("users"));
els.userQuotaBack.addEventListener("click", () => showView("users"));
els.teamsBack.addEventListener("click", () => showView("workspaces"));
let userSearchTimer = 0;
els.usersSearch.addEventListener("input", () => {
  state.userQuery = els.usersSearch.value;
  state.userPage = 1;
  state.groupPage = 1;
  clearTimeout(userSearchTimer);
  userSearchTimer = setTimeout(async () => {
    await loadDirectory({ paginated: true, query: state.userQuery, page: 1, groupPage: 1 });
    renderUsers();
    renderUsersPagination();
    renderGroupsPagination();
  }, 250);
});
els.templateAccessForm.addEventListener("submit", saveAccess);

els.templatesBack.addEventListener("click", () => showView("workspaces"));
els.templateDetailBack.addEventListener("click", () => {
  showView("templates");
  renderTemplateManager();
});
let templateSearchTimer = 0;
els.templatesSearch.addEventListener("input", () => {
  state.templateQuery = els.templatesSearch.value;
  state.templatePage = 1;
  clearTimeout(templateSearchTimer);
  templateSearchTimer = setTimeout(async () => {
    await loadTemplates({ paginated: true, page: 1 });
    renderTemplatesPagination();
  }, 250);
});

els.copySSH.addEventListener("click", copySSHConfig);
if (els.detailTabs) {
  els.detailTabs.addEventListener("click", (event) => {
    const button = event.target.closest("[data-detail-tab-button]");
    if (!button) return;
    setDetailTab(button.dataset.detailTabButton, { focus: true });
  });
  els.detailTabs.addEventListener("keydown", (event) => {
    if (event.key !== "ArrowRight" && event.key !== "ArrowLeft") return;
    const buttons = [...els.detailTabs.querySelectorAll("[data-detail-tab-button]")].filter((button) => !button.hidden);
    const index = buttons.indexOf(document.activeElement);
    if (index === -1) return;
    event.preventDefault();
    const next = event.key === "ArrowRight"
      ? (index + 1) % buttons.length
      : (index - 1 + buttons.length) % buttons.length;
    setDetailTab(buttons[next].dataset.detailTabButton, { focus: true });
  });
}
els.detailLogsRefresh.addEventListener("click", refreshDetails);
els.detailManifestsRefresh.addEventListener("click", refreshDetails);
els.detailManifestsCopy.addEventListener("click", copyManifests);
document.querySelectorAll("[data-manifest-tab]").forEach((button) => {
  button.addEventListener("click", () => {
    state.manifestTab = button.dataset.manifestTab;
    renderManifests(state.manifests);
  });
});
els.detailPortsRefresh.addEventListener("click", refreshDetailPorts);
els.detailPortForm.addEventListener("submit", (event) => {
  event.preventDefault();
  openDetailPort();
});
els.detailBack.addEventListener("click", closeWorkspaceDetail);
els.portsRefresh.addEventListener("click", refreshPorts);
els.portsForm.addEventListener("submit", (event) => {
  event.preventDefault();
  openPortsDialogPort();
});
els.portsDialog.addEventListener("close", () => {
  state.portsWorkspace = null;
  state.portsRequest += 1;
});

init();



