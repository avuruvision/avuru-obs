import { test, expect, type Page } from "@playwright/test";

// AI gateway management tabs (design/2026-09-22-ai-gateway.md, plan 3).
// Self-contained via route interception, in the style of ingest-keys.spec.ts:
// the properties are (1) the tabs exist only under the capability, (2) the
// raw key is shown exactly once and never by the list, (3) an upstream
// failure is reported as the gateway's own message.

const RAW_KEY = "sk-bf-e2e-raw-key-0123456789abcdef";

async function stubBase(page: Page, aiGateway: boolean) {
  await page.route("**/api/v1/capabilities", (route) =>
    route.fulfill({ json: { version: "test", modules: ["core", "ai"], aiGateway } }),
  );
  await page.route("**/api/v1/auth/me", (route) =>
    route.fulfill({
      json: {
        user: { id: "padmin", email: "padmin", name: "Payments admin", anonymous: false },
        grants: [{ scope: "payments", role: "admin" }],
      },
    }),
  );
  await page.route("**/api/v1/projects", (route) =>
    route.fulfill({ json: { projects: [{ id: "payments", label: "Payments", source: "db", editable: true }] } }),
  );
  await page.route("**/api/v1/ai/models**", (route) =>
    route.fulfill({ json: { models: [], total: { calls: 0, inputTokens: 0, outputTokens: 0 }, priced: false } }),
  );
  await page.route("**/api/v1/ai/callers**", (route) => route.fulfill({ json: { callers: [] } }));
  await page.route("**/api/v1/ai/tools**", (route) => route.fulfill({ json: { tools: [] } }));
  await page.route("**/api/v1/ai/gateway", (route) =>
    route.fulfill({ json: { kind: "bifrost", reachable: true, inferenceUrl: "http://ai-gateway:8080", singleReplica: true, contentLogging: false } }),
  );
}

type Workload = { id: string; project: string; name: string; kind: string; createdAt: string; updatedAt: string };
type Key = { id: string; workloadId: string; name: string; prefix: string; state: string; createdAt: string; updatedAt: string; expiresAt?: string; expired?: boolean };

async function stubGateway(page: Page, opts: { createKeyStatus?: number } = {}) {
  const workloads: Workload[] = [];
  const keys: Key[] = [];
  const now = new Date("2026-09-22T10:00:00Z").toISOString();

  await page.route("**/api/v1/ai/workloads/*/keys/*/policy", (route) =>
    route.fulfill({ json: { allowedModels: ["gpt-4o"], monthlyBudgetUsd: 25 } }),
  );
  await page.route("**/api/v1/ai/workloads/*/usage", (route) =>
    route.fulfill({ json: { keys: keys.filter((k) => k.state === "active").map((k) => ({ keyId: k.id, name: k.name, spentUsd: 1.5, budgetUsd: 25 })), source: "gateway" } }),
  );
  await page.route("**/api/v1/ai/workloads/*/keys/*", async (route) => {
    if (route.request().method() === "DELETE") {
      const id = decodeURIComponent(route.request().url().split("/").pop() as string);
      const k = keys.find((x) => x.id === id);
      if (k) k.state = "revoked";
      return route.fulfill({ status: 204, body: "" });
    }
    return route.fallback();
  });
  await page.route("**/api/v1/ai/workloads/*/keys", async (route) => {
    if (route.request().method() === "POST") {
      if (opts.createKeyStatus && opts.createKeyStatus !== 201) {
        return route.fulfill({ status: opts.createKeyStatus, json: { error: { code: opts.createKeyStatus, message: "AI gateway refused the operation (500): disk full" } } });
      }
      const body = route.request().postDataJSON() as { name: string };
      const workloadId = route.request().url().split("/").slice(-2)[0];
      const k: Key = { id: "key-" + body.name, workloadId, name: body.name, prefix: RAW_KEY.slice(0, 12), state: "active", createdAt: now, updatedAt: now };
      keys.push(k);
      return route.fulfill({ status: 201, json: { ...k, key: RAW_KEY, policy: { allowedModels: [] } } });
    }
    return route.fulfill({ json: { keys } });
  });
  await page.route("**/api/v1/ai/workloads", async (route) => {
    if (route.request().method() === "POST") {
      const body = route.request().postDataJSON() as { name: string; kind: string };
      const w: Workload = { id: "wl-" + body.name, project: "payments", name: body.name, kind: body.kind, createdAt: now, updatedAt: now };
      workloads.push(w);
      return route.fulfill({ status: 201, json: w });
    }
    return route.fulfill({ json: { workloads } });
  });
  return { workloads, keys };
}

test.describe("AI gateway management", () => {
  test("tabs are absent without the capability", async ({ page }) => {
    await stubBase(page, false);
    await page.goto("/ai?project=payments");
    await expect(page.getByTestId("ai-tabs")).toHaveCount(0);
  });

  test("register a workload, issue a key shown once, revoke it", async ({ page }) => {
    await stubBase(page, true);
    await stubGateway(page);
    await page.goto("/ai?project=payments");

    await page.getByRole("tab", { name: "Workloads" }).click();
    await expect(page.getByText("No workloads registered", { exact: false })).toBeVisible();
    await page.getByPlaceholder("checkout-agent").fill("checkout-agent");
    await page.getByLabel("Kind").selectOption("agent");
    await page.getByRole("button", { name: "Register" }).click();
    await expect(page.getByTestId("ai-workloads")).toContainText("checkout-agent");

    await page.getByRole("tab", { name: "Access & budgets" }).click();
    await page.getByLabel("Workload").selectOption("wl-checkout-agent");
    await page.getByPlaceholder("prod").fill("prod");
    await page.getByRole("button", { name: "Issue key" }).click();

    const secret = page.getByTestId("ai-key-secret");
    await expect(secret).toHaveText(RAW_KEY);
    await page.getByRole("button", { name: "Done" }).click();
    await expect(page.getByTestId("ai-key-secret")).toHaveCount(0);
    await expect(page.getByTestId("ai-keys")).toContainText(RAW_KEY.slice(0, 12));
    await expect(page.getByText(RAW_KEY)).toHaveCount(0);

    await page.getByRole("button", { name: "Revoke key prod" }).click();
    await page.getByRole("button", { name: "Confirm revoke key prod" }).click();
    await expect(page.getByTestId("ai-keys")).toContainText("revoked");
  });

  test("an upstream failure is reported in the gateway's words", async ({ page }) => {
    await stubBase(page, true);
    const s = await stubGateway(page, { createKeyStatus: 502 });
    s.workloads.push({ id: "wl-x", project: "payments", name: "x", kind: "agent", createdAt: "2026-09-22T10:00:00Z", updatedAt: "2026-09-22T10:00:00Z" });
    await page.goto("/ai?project=payments");
    await page.getByRole("tab", { name: "Access & budgets" }).click();
    await page.getByLabel("Workload").selectOption("wl-x");
    await page.getByPlaceholder("prod").fill("prod");
    await page.getByRole("button", { name: "Issue key" }).click();
    await expect(page.getByTestId("ai-gateway-error")).toContainText("disk full");
  });

  test("a rotation whose old key could not be revoked says so beside the new secret", async ({ page }) => {
    await stubBase(page, true);
    const s = await stubGateway(page);
    const now = "2026-09-22T10:00:00Z";
    s.workloads.push({ id: "wl-x", project: "payments", name: "x", kind: "agent", createdAt: now, updatedAt: now });
    s.keys.push({ id: "key-old", workloadId: "wl-x", name: "prod", prefix: "sk-bf-old-00", state: "active", createdAt: now, updatedAt: now });
    await page.route("**/api/v1/ai/workloads/*/keys/*/rotate", (route) =>
      route.fulfill({
        status: 201,
        json: {
          id: "key-new", workloadId: "wl-x", name: "prod", prefix: RAW_KEY.slice(0, 12), state: "active",
          createdAt: now, updatedAt: now, key: RAW_KEY, policy: { allowedModels: [] },
          oldKeyRevoked: false, warning: "gateway timed out",
        },
      }),
    );
    await page.goto("/ai?project=payments");
    await page.getByRole("tab", { name: "Access & budgets" }).click();
    await page.getByLabel("Workload").selectOption("wl-x");
    await page.getByRole("button", { name: "Rotate key prod" }).click();
    // Rotating replaces the key, so it asks first, like revoke.
    await expect(page.getByTestId("ai-key-secret")).toHaveCount(0);
    await page.getByRole("button", { name: "Confirm rotate key prod" }).click();
    await expect(page.getByTestId("ai-key-secret")).toHaveText(RAW_KEY);
    const warning = page.getByTestId("ai-key-warning");
    await expect(warning).toContainText("previous key is still active");
    await expect(warning).toContainText("gateway timed out");
  });

  test("a key past its expiry says expired, in the list and beside its spend", async ({ page }) => {
    await stubBase(page, true);
    const s = await stubGateway(page);
    const now = "2026-09-22T10:00:00Z";
    s.workloads.push({ id: "wl-x", project: "payments", name: "x", kind: "agent", createdAt: now, updatedAt: now });
    // The hub keeps the state "active" (the key is still revocable and
    // rotatable) and flags it expired; the screen must not draw it as live.
    s.keys.push({ id: "key-old", workloadId: "wl-x", name: "lapsed", prefix: "sk-bf-old-00", state: "active", createdAt: now, updatedAt: now, expiresAt: "2026-10-22T10:00:00Z", expired: true });
    s.keys.push({ id: "key-new", workloadId: "wl-x", name: "current", prefix: "sk-bf-new-00", state: "active", createdAt: now, updatedAt: now });
    await page.route("**/api/v1/ai/workloads/*/usage", (route) =>
      route.fulfill({ json: { keys: [
        { keyId: "key-old", name: "lapsed", spentUsd: 2, expired: true },
        { keyId: "key-new", name: "current", spentUsd: 1 },
      ], source: "gateway" } }),
    );
    await page.goto("/ai?project=payments");
    await page.getByRole("tab", { name: "Access & budgets" }).click();
    await page.getByLabel("Workload").selectOption("wl-x");

    const rows = page.getByTestId("ai-keys").getByRole("listitem");
    const lapsed = rows.filter({ hasText: "lapsed" });
    await expect(lapsed.getByTestId("ai-key-expired")).toHaveText("expired");
    await expect(lapsed).toContainText("expired " + new Date("2026-10-22T10:00:00Z").toLocaleDateString("en-US"));
    await expect(lapsed).not.toContainText("expires");
    await expect(rows.filter({ hasText: "current" }).getByTestId("ai-key-expired")).toHaveCount(0);
    // Still revocable and rotatable.
    await expect(page.getByRole("button", { name: "Rotate key lapsed" })).toBeVisible();

    const usage = page.getByTestId("ai-usage");
    await expect(usage.getByRole("listitem").filter({ hasText: "lapsed" }).getByTestId("ai-key-expired")).toBeVisible();
    await expect(usage.getByRole("listitem").filter({ hasText: "current" }).getByTestId("ai-key-expired")).toHaveCount(0);
  });

  test("a rotation the hub could not record says so beside the new secret", async ({ page }) => {
    await stubBase(page, true);
    const s = await stubGateway(page);
    const now = "2026-09-22T10:00:00Z";
    s.workloads.push({ id: "wl-x", project: "payments", name: "x", kind: "agent", createdAt: now, updatedAt: now });
    s.keys.push({ id: "key-old", workloadId: "wl-x", name: "prod", prefix: "sk-bf-old-00", state: "active", createdAt: now, updatedAt: now });
    await page.route("**/api/v1/ai/workloads/*/keys/*/rotate", (route) =>
      route.fulfill({
        status: 201,
        json: {
          id: "key-new", workloadId: "wl-x", name: "prod", prefix: RAW_KEY.slice(0, 12), state: "active",
          createdAt: now, updatedAt: now, key: RAW_KEY, policy: { allowedModels: [] },
          oldKeyRevoked: true, warning: "the previous key was revoked at the gateway, but the hub could not record it",
        },
      }),
    );
    await page.goto("/ai?project=payments");
    await page.getByRole("tab", { name: "Access & budgets" }).click();
    await page.getByLabel("Workload").selectOption("wl-x");
    await page.getByRole("button", { name: "Rotate key prod" }).click();
    await page.getByRole("button", { name: "Confirm rotate key prod" }).click();
    await expect(page.getByTestId("ai-key-secret")).toHaveText(RAW_KEY);
    const warning = page.getByTestId("ai-key-warning");
    await expect(warning).toContainText("could not record it");
    await expect(warning).toContainText("Revoke it again");
    await expect(warning).not.toContainText("still active");
  });

  test("a key whose spend could not be read shows the error, not zero", async ({ page }) => {
    await stubBase(page, true);
    const s = await stubGateway(page);
    const now = "2026-09-22T10:00:00Z";
    s.workloads.push({ id: "wl-x", project: "payments", name: "x", kind: "agent", createdAt: now, updatedAt: now });
    s.keys.push({ id: "key-a", workloadId: "wl-x", name: "prod", prefix: "sk-bf-aaaa-0", state: "active", createdAt: now, updatedAt: now });
    await page.route("**/api/v1/ai/workloads/*/usage", (route) =>
      route.fulfill({ json: { keys: [{ keyId: "key-a", name: "prod", spentUsd: 0, error: "gateway unreachable" }], source: "gateway" } }),
    );
    await page.goto("/ai?project=payments");
    await page.getByRole("tab", { name: "Access & budgets" }).click();
    await page.getByLabel("Workload").selectOption("wl-x");
    const usage = page.getByTestId("ai-usage");
    await expect(usage).toContainText("gateway unreachable");
    await expect(usage).not.toContainText("0.0000");
    await expect(page.getByText("trail the gateway's own enforcement")).toBeVisible();
  });

  test("failed reads are reported, never drawn as empty lists", async ({ page }) => {
    await stubBase(page, true);
    const s = await stubGateway(page);
    const now = "2026-09-22T10:00:00Z";
    s.workloads.push({ id: "wl-x", project: "payments", name: "x", kind: "agent", createdAt: now, updatedAt: now });
    const fail = (route: import("@playwright/test").Route) =>
      route.fulfill({ status: 502, json: { error: { code: 502, message: "AI gateway refused the operation (502): upstream down" } } });
    await page.route("**/api/v1/ai/workloads/*/usage", fail);
    await page.route("**/api/v1/ai/workloads/*/keys", (route) =>
      route.request().method() === "GET" ? fail(route) : route.fallback(),
    );
    await page.goto("/ai?project=payments");
    await page.getByRole("tab", { name: "Access & budgets" }).click();
    await page.getByLabel("Workload").selectOption("wl-x");
    const errors = page.getByTestId("ai-gateway-error");
    await expect(errors).toHaveCount(2);
    await expect(errors.first()).toContainText("upstream down");
    await expect(errors.first()).toHaveAttribute("role", "alert");
    await expect(page.getByText("No keys yet")).toHaveCount(0);
    await expect(page.getByText("No active keys")).toHaveCount(0);

    await page.route("**/api/v1/ai/workloads", (route) =>
      route.request().method() === "GET" ? fail(route) : route.fallback(),
    );
    await page.reload();
    await page.getByRole("tab", { name: "Workloads" }).click();
    await expect(page.getByTestId("ai-gateway-error")).toContainText("upstream down");
    await expect(page.getByText("No workloads registered")).toHaveCount(0);
  });

  test("an invalid number blocks the submit instead of meaning no limit", async ({ page }) => {
    await stubBase(page, true);
    const s = await stubGateway(page);
    const now = "2026-09-22T10:00:00Z";
    s.workloads.push({ id: "wl-x", project: "payments", name: "x", kind: "agent", createdAt: now, updatedAt: now });
    const writes: string[] = [];
    page.on("request", (r) => {
      if (r.url().includes("/api/v1/ai/") && r.method() !== "GET") writes.push(r.method() + " " + r.url());
    });
    await page.goto("/ai?project=payments");
    await page.getByRole("tab", { name: "Access & budgets" }).click();
    await page.getByLabel("Workload").selectOption("wl-x");
    await page.getByLabel("Key name").fill("prod");
    await page.getByLabel("Monthly budget (USD)").fill("abc");
    await page.getByLabel("Expires in (days)").fill("-3");
    await page.getByRole("button", { name: "Issue key" }).click();

    const budget = page.getByLabel("Monthly budget (USD)");
    await expect(budget).toHaveAttribute("aria-invalid", "true");
    await expect(page.getByTestId("ai-field-error")).toHaveCount(2);
    await expect(page.getByTestId("ai-field-error").first()).toBeVisible();
    const describedBy = await budget.getAttribute("aria-describedby");
    await expect(page.locator(`[id="${describedBy}"]`)).toContainText("number");
    await expect(page.getByTestId("ai-key-secret")).toHaveCount(0);
    expect(writes).toEqual([]);

    // Fixing the fields lets the same submit through; empty means no limit.
    await budget.fill("12.5");
    await page.getByLabel("Expires in (days)").fill("");
    await page.getByRole("button", { name: "Issue key" }).click();
    await expect(page.getByTestId("ai-key-secret")).toHaveText(RAW_KEY);
    expect(writes).toHaveLength(1);
  });
});
