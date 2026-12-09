"use strict";

const vscode = require("vscode");
const fs = require("fs");
const os = require("os");
const path = require("path");
const http = require("http");
const https = require("https");
const crypto = require("crypto");

const { run } = require("./runner");

const SSH_KEY_PREFIX = "poddy";
const NULL_DEVICE = process.platform === "win32" ? "NUL" : "/dev/null";
const SSH_CONNECT_TIMEOUT = 90;
// Bound each probe so a wedged ssh/ProxyCommand cannot leave the progress
// notification spinning forever.
const SSH_PROBE_TIMEOUT_MS = 60 * 1000;
const SSH_WAIT_TIMEOUT_MS = 240000;
const CONNECTIONS_KEY = "poddy.desktopConnections";
const NOTIFIED_KEY = "poddy.templateNotified";
// While the workspace is healthy the watchdog probes sparingly; once it stops
// answering it probes quickly so the window reloads as soon as the pod is back.
const WATCHDOG_HEALTHY_INTERVAL_MS = 15000;
const WATCHDOG_DOWN_INTERVAL_MS = 5000;
const WATCHDOG_PROBE_TIMEOUT_MS = 8000;
const WATCHDOG_ARM_FAILURES = 2;
const TEMPLATE_CHECK_DELAY_MS = 20000;
const TEMPLATE_CHECK_INTERVAL_MS = 60 * 60 * 1000;

const watchdogStates = new Map();

function activate(context) {
  context.subscriptions.push(
    vscode.window.registerUriHandler({
      handleUri: (uri) => handleUri(context, uri).catch((err) => {
        vscode.window.showErrorMessage(`Poddy: ${err.message || err}`);
      }),
    })
  );
  startReconnectWatchdog(context);
  startTemplateMonitor(context);
}

async function handleUri(context, uri) {
  const query = new URLSearchParams(uri.query);
  const encoded = query.get("payload");
  if (!encoded) throw new Error("missing connection payload");

  let payload;
  try {
    payload = JSON.parse(Buffer.from(encoded, "base64url").toString("utf8"));
  } catch {
    throw new Error("invalid connection payload");
  }
  for (const field of ["api", "workspace", "user", "sshHost", "sshPort", "ticket"]) {
    if (!payload[field]) throw new Error(`invalid connection payload (${field})`);
  }
  if (payload.workspace.includes("/") || payload.workspace.includes("\\")) {
    throw new Error("invalid workspace name");
  }
  await rememberConnection(context, payload);

  const keyPath = await ensureKey();
  const publicKey = await readPublicKey(keyPath);
  const alias = await writeSSHConfig(payload, keyPath, context);
  const enrollText = await postJSON(`${payload.api.replace(/\/$/, "")}/api/desktop/enroll`, {
    ticket: payload.ticket,
    publicKey,
  });
  try {
    const enroll = JSON.parse(enrollText);
    console.log(`[poddy] enroll keys=${Object.keys(enroll || {}).join(",")} hasCert=${Boolean(enroll && enroll.certificate)} certLen=${enroll && enroll.certificate ? enroll.certificate.length : 0}`);
    if (enroll && enroll.certificate) {
      const certPath = `${keyPath}-cert.pub`;
      fs.writeFileSync(certPath, enroll.certificate.endsWith("\n") ? enroll.certificate : `${enroll.certificate}\n`, { mode: 0o644 });
      console.log(`[poddy] wrote ${certPath}`);
    }
  } catch (err) {
    console.log(`[poddy] enroll parse error: ${err && err.message}`);
  }

  if (payload.workspacePhase === "Stopped") {
    await vscode.window.withProgress(
      { location: vscode.ProgressLocation.Notification, title: `Poddy: starting ${payload.workspace}` },
      () => startWorkspace(payload)
    );
  }

  try {
    await vscode.window.withProgress(
      { location: vscode.ProgressLocation.Notification, title: `Poddy: connecting to ${payload.workspace}` },
      (_progress, token) => waitForSSH(alias, token)
    );
  } catch (err) {
    if (err && err.cancelled) return;
    throw err;
  }
  if (await maybeUpdateTemplate(context, payload)) {
    await vscode.window.withProgress(
      { location: vscode.ProgressLocation.Notification, title: `Poddy: reconnecting to ${payload.workspace}` },
      (_progress, token) => waitForSSH(alias, token)
    );
  }
  await pinRemotePlatform(alias);
  await applyRemoteSSHSettings();

  const workspacePath = typeof payload.workspacePath === "string" && payload.workspacePath.startsWith("/")
    ? payload.workspacePath
    : "/home/dev";
  const remote = vscode.Uri.parse(`vscode-remote://ssh-remote+${alias}${workspacePath}`);
  await vscode.commands.executeCommand("vscode.openFolder", remote, {
    forceNewWindow: true,
  });
}

async function startWorkspace(payload) {
  await postJSON(`${payload.api.replace(/\/$/, "")}/api/desktop/workspace/start`, {
    ticket: payload.ticket,
  });
}

async function maybeUpdateTemplate(context, payload) {
  if (!payload.templateUpdateAvailable || !payload.templateActiveVersion) return false;
  const version = payload.templateActiveVersion;
  await markTemplateNotified(context, payload.workspace, version);
  const choice = await vscode.window.showInformationMessage(
    `Poddy: template version ${version} is available for ${payload.workspace}.`,
    "Update now",
    "Later"
  );
  if (choice !== "Update now") return false;
  try {
    await vscode.window.withProgress(
      { location: vscode.ProgressLocation.Notification, title: `Poddy: updating ${payload.workspace}` },
      () => postJSON(`${payload.api.replace(/\/$/, "")}/api/desktop/workspace/update`, {
        ticket: payload.ticket,
        version,
      })
    );
    return true;
  } catch (err) {
    vscode.window.showWarningMessage(`Poddy: could not update the workspace: ${err.message || err}`);
    return false;
  }
}

function sshDir() {
  return path.join(os.homedir(), ".ssh");
}

function keyPath() {
  return path.join(sshDir(), `${SSH_KEY_PREFIX}_ed25519`);
}

function legacyKeys() {
  try {
    return fs
      .readdirSync(sshDir())
      .filter((name) => name.startsWith(`${SSH_KEY_PREFIX}_`) && name.endsWith("_ed25519"))
      .filter((name) => name !== `${SSH_KEY_PREFIX}_ed25519`)
      .map((name) => path.join(sshDir(), name))
      .filter((candidate) => fs.existsSync(candidate))
      .sort((a, b) => fs.statSync(b).mtimeMs - fs.statSync(a).mtimeMs);
  } catch {
    return [];
  }
}

function cleanupLegacyKeys(target) {
  for (const legacy of legacyKeys()) {
    if (legacy === target) continue;
    try {
      fs.rmSync(legacy, { force: true });
    } catch {}
    try {
      fs.rmSync(`${legacy}.pub`, { force: true });
    } catch {}
  }
}

function adoptLegacyKey(source, target) {
  fs.copyFileSync(source, target);
  fs.chmodSync(target, 0o600);
  if (fs.existsSync(`${source}.pub`)) {
    fs.copyFileSync(`${source}.pub`, `${target}.pub`);
  }
}

async function ensureKey() {
  const target = keyPath();
  if (fs.existsSync(target)) {
    cleanupLegacyKeys(target);
    return target;
  }

  fs.mkdirSync(sshDir(), { recursive: true, mode: 0o700 });
  for (const legacy of legacyKeys()) {
    try {
      adoptLegacyKey(legacy, target);
      cleanupLegacyKeys(target);
      return target;
    } catch {}
  }

  const candidates = ["ssh-keygen"];
  if (process.platform === "win32") {
    candidates.push("C:\\Windows\\System32\\OpenSSH\\ssh-keygen.exe");
  }
  let lastError;
  for (const bin of candidates) {
    try {
      await run(bin, ["-t", "ed25519", "-N", "", "-C", "poddy-remote", "-f", target]);
      cleanupLegacyKeys(target);
      return target;
    } catch (err) {
      lastError = err;
    }
  }
  throw new Error(`cannot generate an SSH key: ${lastError ? lastError.message : "ssh-keygen not found"}`);
}

async function readPublicKey(priv) {
  const pub = `${priv}.pub`;
  if (fs.existsSync(pub)) return fs.readFileSync(pub, "utf8").trim();

  const candidates = ["ssh-keygen"];
  if (process.platform === "win32") {
    candidates.push("C:\\Windows\\System32\\OpenSSH\\ssh-keygen.exe");
  }
  let lastError;
  for (const bin of candidates) {
    try {
      const out = await run(bin, ["-y", "-f", priv]);
      return out.trim();
    } catch (err) {
      lastError = err;
    }
  }
  throw new Error(`cannot read the SSH public key: ${lastError ? lastError.message : "ssh-keygen not found"}`);
}

async function waitForSSH(alias, token) {
  const candidates = ["ssh"];
  if (process.platform === "win32") {
    candidates.push("C:\\Windows\\System32\\OpenSSH\\ssh.exe");
  }
  const deadline = Date.now() + SSH_WAIT_TIMEOUT_MS;
  let lastError;
  let fastFailures = 0;
  while (Date.now() < deadline) {
    if (token && token.isCancellationRequested) throw cancelledError();
    for (const bin of candidates) {
      if (token && token.isCancellationRequested) throw cancelledError();
      const started = Date.now();
      const controller = new AbortController();
      const subscription = token
        ? token.onCancellationRequested(() => controller.abort())
        : null;
      try {
        await run(bin, [
          "-o", "BatchMode=yes",
          "-o", `ConnectTimeout=${SSH_CONNECT_TIMEOUT}`,
          "-o", "StrictHostKeyChecking=no",
          "-o", `UserKnownHostsFile=${NULL_DEVICE}`,
          alias,
          "true",
        ], {
          timeoutMs: SSH_PROBE_TIMEOUT_MS,
          signal: controller.signal,
        });
        return;
      } catch (err) {
        if (err && err.name === "AbortError") throw cancelledError();
        lastError = err;
        const message = String(err && err.message || err);
        const retryableKeySync = /permission denied|maxstartups|exceeded maxstartups/i.test(message);
        if (!retryableKeySync && Date.now() - started < 10000) fastFailures += 1; else fastFailures = 0;
      } finally {
        if (subscription) subscription.dispose();
      }
    }
    if (fastFailures >= 3) {
      throw new Error(`workspace SSH is not ready: ${lastError ? lastError.message : "proxy command failed"}`);
    }
    await new Promise((resolve) => setTimeout(resolve, 2000));
  }
  throw new Error(`workspace SSH is not ready after ${SSH_WAIT_TIMEOUT_MS / 1000}s: ${lastError ? lastError.message : "timed out"}`);
}

function cancelledError() {
  const err = new Error("connection cancelled");
  err.cancelled = true;
  return err;
}

async function pinRemotePlatform(alias) {
  const config = vscode.workspace.getConfiguration("remote.SSH");
  const current = config.get("remotePlatform");
  const platforms = current && typeof current === "object" && !Array.isArray(current) ? current : {};
  if (platforms[alias] === "linux") return;
  try {
    await config.update(
      "remotePlatform",
      { ...platforms, [alias]: "linux" },
      vscode.ConfigurationTarget.Global
    );
  } catch {}
}

// applyRemoteSSHSettings relaxes Remote-SSH so the window survives a workspace
// restart (pod restart) instead of prompting "Cannot reconnect. Please reload
// the window." This mirrors the settings Coder's extension writes on connect.
async function applyRemoteSSHSettings() {
  const config = vscode.workspace.getConfiguration("remote.SSH");
  const desired = {
    connectTimeout: 1800,
    reconnectionGraceTime: 28800,
  };
  for (const [key, value] of Object.entries(desired)) {
    const current = Number(config.get(key));
    if (Number.isFinite(current) && current >= value) continue;
    try {
      await config.update(key, value, vscode.ConfigurationTarget.Global);
    } catch {}
  }
}

function retryableStatus(status) {
  return status === 429 || status === 502 || status === 503 || status === 504;
}

async function withRetry(fn, attempts = 3) {
  let lastError;
  for (let attempt = 0; attempt < attempts; attempt += 1) {
    try {
      return await fn();
    } catch (err) {
      lastError = err;
      if (err && err.statusCode && !retryableStatus(err.statusCode)) throw err;
      if (attempt + 1 >= attempts) break;
      const wait = 1000 * 2 ** attempt + Math.floor(Math.random() * 250);
      await new Promise((resolve) => setTimeout(resolve, wait));
    }
  }
  throw lastError;
}

function postJSON(url, body) {
  return withRetry(() => postJSONOnce(url, body));
}

function postJSONOnce(url, body) {
  return new Promise((resolve, reject) => {
    const target = new URL(url);
    const client = target.protocol === "https:" ? https : http;
    const data = Buffer.from(JSON.stringify(body));
    const req = client.request(
      target,
      {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "Content-Length": data.length,
        },
        timeout: 15000,
      },
      (res) => {
        const chunks = [];
        res.on("data", (chunk) => chunks.push(chunk));
        res.on("end", () => {
          const text = Buffer.concat(chunks).toString("utf8").trim();
          if (res.statusCode >= 200 && res.statusCode < 300) {
            resolve(text);
            return;
          }
          const error = new Error(text || `HTTP ${res.statusCode}`);
          error.statusCode = res.statusCode;
          reject(error);
        });
      }
    );
    req.on("timeout", () => req.destroy(new Error("request timed out")));
    req.on("error", reject);
    // codeql[js/file-access-to-http] The enrollment request intentionally sends the generated SSH public key.
    req.end(data);
  });
}

function getJSON(url) {
  return withRetry(() => getJSONOnce(url));
}

function getJSONOnce(url) {
  return new Promise((resolve, reject) => {
    const target = new URL(url);
    const client = target.protocol === "https:" ? https : http;
    const req = client.request(
      target,
      { method: "GET", timeout: 15000 },
      (res) => {
        const chunks = [];
        res.on("data", (chunk) => chunks.push(chunk));
        res.on("end", () => {
          const text = Buffer.concat(chunks).toString("utf8").trim();
          if (res.statusCode >= 200 && res.statusCode < 300) {
            resolve(text);
            return;
          }
          const error = new Error(text || `HTTP ${res.statusCode}`);
          error.statusCode = res.statusCode;
          reject(error);
        });
      }
    );
    req.on("timeout", () => req.destroy(new Error("request timed out")));
    req.on("error", reject);
    req.end();
  });
}

async function writeSSHConfig(payload, priv, context) {
  const workspace = payload.workspace;
  const alias = `poddy-desktop-${workspace}`;
  const key = priv.replace(/\\/g, "/");
  const lines = [];

  if (payload.transport === "portal") {
    const helper = await ensureHelper(context);
    lines.push(
      "# >>> poddy",
      "Host poddy-desktop-*",
      "  HostName %h",
      `  Port ${payload.sshPort}`,
      `  User ${payload.user}`,
      `  IdentityFile "${key}"`,
      "  IdentitiesOnly yes",
      `  ConnectTimeout ${SSH_CONNECT_TIMEOUT}`,
      "  ServerAliveInterval 10",
      "  ServerAliveCountMax 3"
    );
    const portalDir = path.join(context.globalStorageUri.fsPath, "portal");
    fs.mkdirSync(portalDir, { recursive: true, mode: 0o700 });
    cleanupLegacyDirs(portalDir);
    const ticketFile = path.join(portalDir, `${workspace}.ticket`);
    const connectAPI = (payload.connectApi || payload.api).replace(/\/$/, "");
    const connectTicket = payload.connectTicket || payload.ticket;
    fs.writeFileSync(ticketFile, `${connectTicket}\n`, { mode: 0o600 });
    lines.push(
      `  ProxyCommand "${helper}" --portal "${connectAPI}" --workspace "%n" --ticket-dir "${portalDir.replace(/\\/g, "/")}" --timeout 15s`,
      "  StrictHostKeyChecking accept-new",
      "  LogLevel ERROR"
    );
    lines.push("# <<< poddy", "");
  } else {
    const jump = `poddy-desktop-${workspace}-bastion`;
    lines.push(
      `# >>> poddy:${workspace}`,
      `Host ${alias}`,
      `  HostName ${payload.sshHost}`,
      `  Port ${payload.sshPort}`,
      `  User ${payload.user}`,
      `  IdentityFile "${key}"`,
      "  IdentitiesOnly yes",
      `  ConnectTimeout ${SSH_CONNECT_TIMEOUT}`,
      "  ServerAliveInterval 10",
      "  ServerAliveCountMax 3",
      `  ProxyCommand ssh -W %h:%p ${jump}`,
      "  StrictHostKeyChecking no",
      `  UserKnownHostsFile ${NULL_DEVICE}`,
      "  LogLevel ERROR",
      "",
      `Host ${jump}`,
      `  HostName ${payload.sshHost}`,
      `  Port ${payload.sshPort}`,
      "  User poddy",
      `  IdentityFile "${key}"`,
      "  IdentitiesOnly yes",
      "  StrictHostKeyChecking accept-new",
      "  LogLevel ERROR",
      `# <<< poddy:${workspace}`,
      ""
    );
  }
  const block = lines.join("\n");

  const dir = sshDir();
  fs.mkdirSync(dir, { recursive: true, mode: 0o700 });
  const config = path.join(dir, "config");
  let current = "";
  try {
    current = fs.readFileSync(config, "utf8");
  } catch (err) {
    if (err.code !== "ENOENT") throw err;
  }
  current = removePoddyBlocks(current);
  current = current.trimEnd();
  if (current) current += "\n\n";
  fs.writeFileSync(config, current + block, { mode: 0o600 });
  return alias;
}

function cleanupLegacyDirs(root, keep) {
  try {
    for (const name of fs.readdirSync(root)) {
      if (keep && name === keep) continue;
      const candidate = path.join(root, name);
      try {
        if (fs.statSync(candidate).isDirectory()) fs.rmSync(candidate, { recursive: true, force: true });
      } catch {}
    }
  } catch {}
}

async function ensureHelper(context) {
  const goos = { linux: "linux", darwin: "darwin", win32: "windows" }[process.platform];
  const goarch = { x64: "amd64", arm64: "arm64" }[process.arch];
  if (!goos || !goarch) {
    throw new Error(`unsupported platform ${process.platform}/${process.arch}`);
  }
  const suffix = goos === "windows" ? ".exe" : "";
  const source = path.join(context.extensionPath, "bin", `poddy-connect-${goos}-${goarch}${suffix}`);
  if (!fs.existsSync(source)) {
    throw new Error(`the extension is missing poddy-connect for ${goos}/${goarch}; reinstall the latest VSIX`);
  }
  const dir = path.join(context.globalStorageUri.fsPath, "bin");
  fs.mkdirSync(dir, { recursive: true, mode: 0o700 });
  const hash = crypto.createHash("sha256").update(fs.readFileSync(source)).digest("hex").slice(0, 12);
  const target = path.join(dir, `poddy-connect-${hash}${suffix}`);
  if (!fs.existsSync(target)) {
    const tmp = `${target}.${Date.now()}.tmp`;
    fs.copyFileSync(source, tmp);
    fs.renameSync(tmp, target);
  }
  if (goos !== "windows") fs.chmodSync(target, 0o755);
  return target.replace(/\\/g, "/");
}

function removePoddyBlocks(content) {
  return content.replace(/# >>> poddy(?::[^\r\n]*)?\r?\n[\s\S]*?# <<< poddy(?::[^\r\n]*)?\r?\n?/g, "");
}

function backendBase(api) {
  return String(api || "").replace(/\/$/, "");
}

// rememberConnection stores the portal API and desktop ticket for the workspace
// so a remote window can poll for template updates without reopening the portal.
async function rememberConnection(context, payload) {
  if (!payload.api || !payload.workspace || !payload.ticket) return;
  const all = { ...(context.globalState.get(CONNECTIONS_KEY) || {}) };
  all[payload.workspace] = {
    api: backendBase(payload.api),
    ticket: payload.ticket,
    updatedAt: Date.now(),
  };
  await context.globalState.update(CONNECTIONS_KEY, all);
}

function connectionForWorkspace(context, workspace) {
  const all = context.globalState.get(CONNECTIONS_KEY) || {};
  return all[workspace] || null;
}

async function markTemplateNotified(context, workspace, version) {
  const all = { ...(context.globalState.get(NOTIFIED_KEY) || {}) };
  all[workspace] = version;
  await context.globalState.update(NOTIFIED_KEY, all);
}

function templateNotifiedVersion(context, workspace) {
  const all = context.globalState.get(NOTIFIED_KEY) || {};
  return all[workspace] || "";
}

// currentPoddyWorkspace returns the workspace name when this window is attached
// to a poddy-managed remote, or an empty string otherwise.
function currentPoddyWorkspace() {
  const alias = currentPoddyAlias();
  return alias ? alias.slice("poddy-desktop-".length) : "";
}

function currentPoddyAlias() {
  if (vscode.env.remoteName !== "ssh-remote") return "";
  const marker = "poddy-desktop-";
  const folders = vscode.workspace.workspaceFolders || [];
  for (const folder of folders) {
    const authority = folder.uri.authority || "";
    const index = authority.indexOf(marker);
    if (index === -1) continue;
    const workspace = authority.slice(index + marker.length);
    if (workspace) return `${marker}${workspace}`;
  }
  return "";
}

function probeArgs(alias) {
  return [
    "-o", "BatchMode=yes",
    "-o", `ConnectTimeout=${Math.ceil(WATCHDOG_PROBE_TIMEOUT_MS / 1000)}`,
    "-o", "StrictHostKeyChecking=no",
    "-o", `UserKnownHostsFile=${NULL_DEVICE}`,
    "-o", "LogLevel=ERROR",
    alias,
    "true",
  ];
}

async function probeSSH(alias) {
  const args = probeArgs(alias);
  try {
    return await run("ssh", args, { timeoutMs: WATCHDOG_PROBE_TIMEOUT_MS });
  } catch (err) {
    if (!err || err.code !== "ENOENT" || process.platform !== "win32") throw err;
    return run("C:\\Windows\\System32\\OpenSSH\\ssh.exe", args, {
      timeoutMs: WATCHDOG_PROBE_TIMEOUT_MS,
    });
  }
}

// startReconnectWatchdog reloads the window automatically once the workspace SSH
// endpoint answers again after an outage. Remote-SSH gives up reconnecting when
// the server process restarts (pod restart) and only offers a manual
// "Reload Window"; reloading here keeps the recovery seamless.
function startReconnectWatchdog(context) {
  let timer = null;
  let stopped = false;

  const schedule = (delay) => {
    if (stopped) return;
    timer = setTimeout(tick, delay);
    if (typeof timer.unref === "function") timer.unref();
  };

  const tick = async () => {
    if (stopped) return;
    const alias = currentPoddyAlias();
    if (!alias) {
      schedule(WATCHDOG_HEALTHY_INTERVAL_MS);
      return;
    }
    const state = watchdogStates.get(alias) || {
      seenUp: false,
      failures: 0,
      armed: false,
      reloading: false,
    };
    watchdogStates.set(alias, state);
    if (state.reloading) return;

    let up = false;
    try {
      await probeSSH(alias);
      up = true;
    } catch {
      up = false;
    }
    if (stopped) return;

    if (up) {
      if (state.armed) {
        state.reloading = true;
        console.log(`[poddy] ${alias} is reachable again, reloading the window`);
        try {
          await vscode.commands.executeCommand("workbench.action.reloadWindow");
        } catch (err) {
          state.reloading = false;
          console.log(`[poddy] window reload failed: ${err && err.message}`);
        }
        return;
      }
      state.seenUp = true;
      state.failures = 0;
      state.armed = false;
      schedule(WATCHDOG_HEALTHY_INTERVAL_MS);
      return;
    }

    if (state.seenUp) {
      state.failures += 1;
      if (state.failures >= WATCHDOG_ARM_FAILURES) state.armed = true;
    }
    schedule(WATCHDOG_DOWN_INTERVAL_MS);
  };

  context.subscriptions.push({
    dispose() {
      stopped = true;
      if (timer) clearTimeout(timer);
    },
  });
  schedule(WATCHDOG_HEALTHY_INTERVAL_MS);
}

// startTemplateMonitor polls the portal for template updates so a window that is
// already open still surfaces a new version. The desktop ticket is valid for
// 12h, so the check simply goes quiet once it expires.
function startTemplateMonitor(context) {
  let timer = null;
  let stopped = false;

  const schedule = (delay) => {
    if (stopped) return;
    timer = setTimeout(tick, delay);
    if (typeof timer.unref === "function") timer.unref();
  };

  const tick = async () => {
    if (stopped) return;
    try {
      await checkTemplateUpdate(context);
    } catch (err) {
      console.log(`[poddy] template check failed: ${err && err.message}`);
    }
    schedule(TEMPLATE_CHECK_INTERVAL_MS);
  };

  context.subscriptions.push({
    dispose() {
      stopped = true;
      if (timer) clearTimeout(timer);
    },
  });
  schedule(TEMPLATE_CHECK_DELAY_MS);
}

async function checkTemplateUpdate(context) {
  const workspace = currentPoddyWorkspace();
  if (!workspace) return;
  const conn = connectionForWorkspace(context, workspace);
  if (!conn || !conn.api || !conn.ticket) return;

  const text = await getJSON(
    `${conn.api}/api/desktop/workspace?ticket=${encodeURIComponent(conn.ticket)}`
  );
  let info;
  try {
    info = JSON.parse(text);
  } catch {
    return;
  }
  if (!info || !info.templateUpdateAvailable || !info.templateActiveVersion) return;
  if (templateNotifiedVersion(context, workspace) === info.templateActiveVersion) return;

  await markTemplateNotified(context, workspace, info.templateActiveVersion);
  const choice = await vscode.window.showInformationMessage(
    `Poddy: template version ${info.templateActiveVersion} is available for ${workspace}.`,
    "Update now",
    "Later"
  );
  if (choice !== "Update now") return;

  try {
    await vscode.window.withProgress(
      { location: vscode.ProgressLocation.Notification, title: `Poddy: updating ${workspace}` },
      () => postJSON(`${conn.api}/api/desktop/workspace/update`, {
        ticket: conn.ticket,
        version: info.templateActiveVersion,
      })
    );
    vscode.window.showInformationMessage(
      `Poddy: ${workspace} is updating to template ${info.templateActiveVersion}. Reconnect once it is ready.`
    );
  } catch (err) {
    vscode.window.showWarningMessage(`Poddy: could not update the workspace: ${err.message || err}`);
  }
}

function deactivate() {}

module.exports = { activate, deactivate };
