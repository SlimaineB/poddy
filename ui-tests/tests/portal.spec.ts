import { expect, test } from "@playwright/test";

import { admin, mockPortal, regularUser } from "./helpers";

test("renders workspaces and filters them by search", async ({ page }) => {
  await mockPortal(page);
  await page.goto("/");

  await expect(page.getByRole("heading", { name: "Workspaces", level: 1 })).toBeVisible();
  await expect(page.getByRole("button", { name: "alice-base" })).toBeVisible();
  await expect(page.getByRole("button", { name: "bob-python" })).toBeVisible();
  await expect(page.locator("#count")).toHaveText("2 workspaces");

  await page
    .getByPlaceholder("Search workspaces by name, template, owner, or status")
    .fill("python");

  await expect(page.getByRole("button", { name: "bob-python" })).toBeVisible();
  await expect(page.getByRole("button", { name: "alice-base" })).toHaveCount(0);
  await expect(page.locator("#count")).toHaveText("1 matching workspace");
});

test("switches to the list view and remembers the choice", async ({ page }) => {
  await mockPortal(page);
  await page.goto("/");

  await page.getByRole("button", { name: "List" }).first().click();

  await expect(page.locator("#workspace-list-wrap")).toBeVisible();
  await expect(page.locator("#workspace-list")).toContainText("alice-base");
  await expect(page.locator("#workspace-list")).toContainText("bob-python");

  await page.reload();

  await expect(page.locator("#workspace-list-wrap")).toBeVisible();
  await expect(page.locator("#grid")).toBeHidden();
});

test("allows creating a workspace before required external accounts are connected", async ({ page }) => {
  await mockPortal(page, {
    templates: [
      {
        name: "gitea",
        displayName: "Gitea demo",
        description: "A workspace that can use Gitea.",
        image: "ghcr.io/slimaineb/poddy-workspace-base:latest",
        version: "latest",
        parameters: [],
        externalAuth: [{ id: "gitea", env: ["GITEA_TOKEN"] }],
      },
    ],
    externalAuth: {
      enabled: true,
      providers: [
        {
          id: "gitea",
          displayName: "Gitea",
          authenticated: false,
          loginUrl: "/external-auth/gitea/login",
        },
      ],
    },
  });
  await page.goto("/");

  await page.locator("#new-workspace").click();
  await expect(page.locator("#external-auth-notice")).toContainText("You can create now and connect them later");
  await expect(page.locator("#create-submit")).toBeEnabled();
});

test("shows efficiency and waste badges together on workspace cards", async ({ page }) => {
  await mockPortal(page, {
    config: {
      ssh: false,
      sshCertificates: false,
      localMode: false,
      localVSCode: false,
      localCursor: false,
      regions: [],
      monitoring: { enabled: true, live: true, history: false, global: false },
    },
    finops: {
      workspaces: [
        {
          name: "alice-base",
          available: true,
          phase: "Running",
          cpuUtilization: 62,
          memoryUtilization: 71,
          signals: [],
        },
        {
          name: "bob-python",
          available: true,
          phase: "Running",
          cpuUtilization: 8,
          memoryUtilization: 12,
          signals: ["idle-cpu", "idle-memory"],
        },
      ],
    },
  });
  await page.goto("/");

  const efficient = page.locator(".card").filter({ hasText: "alice-base" });
  await expect(efficient.locator(".badge.efficiency.tone-optimal")).toContainText("5/5");
  await expect(efficient.locator(".efficiency-leaf.filled")).toHaveCount(5);
  await expect(efficient.locator(".efficiency-leaf.unfilled")).toHaveCount(0);
  await expect(efficient.getByRole("button", { name: "Details" })).toBeVisible();
  await expect(efficient.getByRole("button", { name: "Logs" })).toBeVisible();

  const wasteful = page.locator(".card").filter({ hasText: "bob-python" });
  await expect(wasteful.locator(".badge.waste")).toBeVisible();
  await expect(wasteful.locator(".badge.efficiency")).toContainText("1/5");
  await expect(wasteful.locator(".efficiency-leaf.filled")).toHaveCount(1);
  await expect(wasteful.locator(".efficiency-leaf.unfilled")).toHaveCount(4);
});

test("shows a no-metrics efficiency badge when usage is unavailable", async ({ page }) => {
  await mockPortal(page, {
    workspaces: [
      {
        name: "carol-node",
        template: "base",
        phase: "Running",
        owner: "carol@example.com",
        apps: ["vscode"],
        createdAt: "2026-11-14T08:00:00Z",
      },
    ],
    config: {
      ssh: false,
      sshCertificates: false,
      localMode: false,
      localVSCode: false,
      localCursor: false,
      regions: [],
      monitoring: { enabled: true, live: true, history: false, global: false },
    },
    finops: {
      workspaces: [
        {
          name: "carol-node",
          available: false,
          phase: "Running",
          signals: ["no-metrics"],
        },
      ],
    },
  });
  await page.goto("/");

  const card = page.locator(".card").filter({ hasText: "carol-node" });
  await expect(card.locator(".badge.efficiency.tone-unknown")).toContainText("No metrics");
});

test("lets admins tune waste thresholds from FinOps", async ({ page }) => {
  let saved: Record<string, unknown> | null = null;
  await mockPortal(page, {
    config: {
      ssh: false,
      sshCertificates: false,
      localMode: false,
      localVSCode: false,
      localCursor: false,
      regions: [],
      monitoring: { enabled: true, live: true, history: false, global: false },
    },
    finops: {
      admin: true,
      available: true,
      workspaces: [],
      totals: {},
    },
    onWasteThresholdsSave: (body) => {
      saved = body;
    },
  });
  await page.goto("/");

  await page.locator("#manage-finops").click();
  await expect(page.locator("#finops-thresholds-panel")).toBeVisible();
  await expect(page.locator("#waste-idle-cpu")).toHaveValue("20");

  await page.locator("#waste-idle-cpu").fill("35");
  await page.locator("#finops-thresholds-save").click();

  await expect(page.locator(".toast.success")).toContainText("Waste thresholds saved.");
  expect(saved).toMatchObject({ thresholds: { idleCpuPercent: 35 } });
});

test("shows the empty state when there are no workspaces", async ({ page }) => {
  await mockPortal(page, { workspaces: [] });
  await page.goto("/");

  await expect(page.locator("#empty")).toBeVisible();
  await expect(page.locator("#empty-title")).toHaveText("No workspaces yet");
  await expect(page.locator("#count")).toHaveText("0 workspaces");
});

test("shows administration navigation for admins", async ({ page }) => {
  await mockPortal(page, { me: admin });
  await page.goto("/");

  await expect(page.locator("#user-role")).toHaveText("admin");
  await page.locator("#manage-menu summary").click();

  await expect(page.locator("#manage-users")).toBeVisible();
  await expect(page.locator("#manage-teams")).toBeVisible();
  await expect(page.locator("#manage-audit")).toBeVisible();
});

test("keeps the top bar inside the viewport when every action is visible", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await mockPortal(page, {
    config: {
      ssh: true,
      sshHost: "127.0.0.1",
      sshPort: "2222",
      sshCertificates: false,
      localMode: false,
      localVSCode: false,
      localCursor: false,
      regions: [
        { name: "eu", displayName: "EU" },
        { name: "us", displayName: "US" },
      ],
      monitoring: { enabled: true, live: true, history: true, global: true },
      vscodeExtension: { version: "0.1.0", releaseUrl: "https://example.com/release" },
    },
  });
  await page.goto("/");

  await expect(page.locator("#region-switcher")).toBeVisible();
  await expect(page.locator("#vscode-extension")).toBeVisible();

  const layout = await page.evaluate(() => {
    const actions = document.querySelector(".topbar-actions")!;
    const inner = document.querySelector(".topbar-inner")!;
    const actionsRect = actions.getBoundingClientRect();
    const innerRect = inner.getBoundingClientRect();
    return {
      viewport: window.innerWidth,
      scrollWidth: document.documentElement.scrollWidth,
      actionsOverflow: actionsRect.right > innerRect.right + 1,
    };
  });

  expect(layout.scrollWidth).toBeLessThanOrEqual(layout.viewport);
  expect(layout.actionsOverflow).toBe(false);
});

test("shows personal quota in account settings", async ({ page }) => {
  await mockPortal(page);
  await page.goto("/");

  await expect(page.locator("#my-quota")).toHaveCount(0);
  await expect(page.locator("#user-chip")).toBeVisible();
  await page.locator("#user-chip").click();

  await expect(page.locator("#ssh-keys-view")).toBeVisible();
  await expect(page.locator("#account-quota")).toBeVisible();
  await expect(page.locator("#my-quota-summary")).toContainText("You are using 2 workspaces. No quota limits are set.");
  await expect(page.locator("#my-quota-meters")).toContainText("Workspaces");
  await expect(page.locator("#my-quota-meters")).toContainText("2 used");
  await expect(page.locator("#my-quota-dialog")).toHaveCount(0);
  await expect(page.locator("#my-quota-edit")).toHaveCount(0);
});

test("falls back to named coordinates when a region has no position", async ({ page }) => {
  await mockPortal(page, {
    config: {
      ssh: false,
      sshCertificates: false,
      localMode: false,
      localVSCode: false,
      localCursor: false,
      regions: [
        { name: "eu", displayName: "Europe", lat: 0, lon: 0 },
        { name: "us", displayName: "United States", lat: 0, lon: 0 },
      ],
      monitoring: { enabled: false, live: false, history: false, global: false },
    },
  });
  await page.goto("/");

  const coordinates = await page.evaluate(() => ({
    eu: mapRegionCoordinates({ name: "eu", lat: 0, lon: 0 }, null),
    us: mapRegionCoordinates({ name: "us", lat: 0, lon: 0 }, null),
    custom: mapRegionCoordinates({ name: "custom", lat: 12.3, lon: 45.6 }, null),
  }));

  expect(coordinates.eu).toEqual({ lat: 50.11, lon: 8.68 });
  expect(coordinates.us).toEqual({ lat: 39.04, lon: -77.49 });
  expect(coordinates.custom).toEqual({ lat: 12.3, lon: 45.6 });
});

test("opens a team in a dedicated page", async ({ page }) => {
  await mockPortal(page);
  await page.goto("/");

  await page.locator("#manage-menu summary").click();
  await page.locator("#manage-teams").click();

  await expect(page.locator("#teams-view")).toBeVisible();
  await page.getByRole("button", { name: "backend" }).click();

  await expect(page.locator("#team-detail-view")).toBeVisible();
  await expect(page.locator("#team-form-title")).toHaveText("Edit backend");
  await expect(page.locator("#team-members")).toContainText("alice@example.com");

  await page.locator("#team-detail-back").click();
  await expect(page.locator("#teams-view")).toBeVisible();
});

test("opens a user detail page with memberships and quota", async ({ page }) => {
  await mockPortal(page);
  await page.goto("/");

  await page.locator("#manage-menu summary").click();
  await page.locator("#manage-users").click();

  await expect(page.locator("#users-view")).toBeVisible();
  await page.getByRole("button", { name: "alice@example.com" }).click();

  await expect(page.locator("#user-detail-view")).toBeVisible();
  await expect(page.locator("#user-detail-title")).toHaveText("alice@example.com");
  await expect(page.locator("#user-detail-teams")).toContainText("backend");
  await expect(page.locator("#user-quota-form")).toBeVisible();
  await expect(page.locator("#user-quota-workspaces")).toHaveValue("1");

  await page.locator("#user-detail-back").click();
  await expect(page.locator("#users-view")).toBeVisible();
});

test("hides administration navigation for regular users", async ({ page }) => {
  await mockPortal(page, { me: regularUser });
  await page.goto("/");

  await expect(page.locator("#user-role")).toBeHidden();
  await page.locator("#manage-menu summary").click();

  await expect(page.locator("#manage-users")).toBeHidden();
  await expect(page.locator("#manage-teams")).toBeHidden();
  await expect(page.locator("#manage-audit")).toBeHidden();
});

test("toggles the theme and persists it", async ({ page }) => {
  await mockPortal(page);
  await page.goto("/");

  const html = page.locator("html");
  await expect(html).toHaveAttribute("data-theme", /^(light|dark)$/);
  const before = await html.getAttribute("data-theme");

  await page.locator("#theme-toggle").click();
  const after = await html.getAttribute("data-theme");

  expect(after).not.toBe(before);
  await page.reload();
  await expect(html).toHaveAttribute("data-theme", after!);
});

test("keeps volume summary cards readable in dark mode", async ({ page }) => {
  await mockPortal(page);
  await page.emulateMedia({ colorScheme: "light" });
  await page.goto("/");
  await page.locator("#theme-toggle").click();

  await page.locator("#manage-menu summary").click();
  await page.locator("#manage-volumes").click();

  const card = page.locator(".volume-summary-card").first();
  await expect(card).toBeVisible();
  const background = await card.evaluate((element) => getComputedStyle(element).backgroundImage);
  expect(background).not.toContain("255, 255, 255");
});

test("submits the create workspace form", async ({ page }) => {
  let created: Record<string, unknown> | null = null;
  await mockPortal(page, {
    onWorkspaceCreate: (body) => {
      created = body;
    },
  });
  await page.goto("/");

  await page.locator("#new-workspace").click();
  await expect(page.locator("#create-dialog")).toBeVisible();
  await page.locator("#workspace-name").fill("demo-app");
  await page.locator("#create-submit").click();

  await expect(page.locator("#create-dialog")).toBeHidden();
  await expect(page.locator(".toast.success")).toContainText("Workspace demo-app is being created.");
  expect(created).toMatchObject({ name: "demo-app", template: "base" });
  expect(Array.isArray(created!.apps)).toBe(true);
});
