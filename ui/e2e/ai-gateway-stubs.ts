import type { Page } from "@playwright/test";

// Route stubs for the AI screen, shared by ai-gateway.spec.ts and a11y-touch.spec.ts.

export const RAW_KEY = "sk-bf-e2e-raw-key-0123456789abcdef";

export async function stubBase(page: Page, aiGateway: boolean) {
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

export async function stubGateway(page: Page, opts: { createKeyStatus?: number } = {}) {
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
