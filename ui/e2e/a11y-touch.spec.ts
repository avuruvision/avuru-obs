import AxeBuilder from "@axe-core/playwright";
import { test, expect, type Page } from "@playwright/test";
import { stubBase, stubGateway } from "./ai-gateway-stubs";

// The phone-width accessibility floor, held by the shared components:
//   - nothing scrolls sideways;
//   - every control a finger can reach is at least 44 px high (the product's
//     ruling below the lg breakpoint; WCAG 2.2 asks for 24, desktop keeps its
//     compact sizing and is not tested here);
//   - axe finds no serious colour-contrast or label-in-name violation, in
//     both themes.
// Written after a UI check found 3.2-3.6:1 secondary text, a project switcher
// whose accessible name dropped its visible text, and 16-34 px controls on the
// logs and AI screens.

test.use({ viewport: { width: 390, height: 844 } });

const MIN_HEIGHT = 44;
// Glyph controls inside a row (a chip's remove button) keep a small box and
// grow their hit area with an invisible ::before. WCAG 2.5.8 asks 24 px for
// the box; the 44 px hit area is proven by hit-testing, not by the box.
const MIN_GLYPH = 24;

const CONTROLS =
  'button, a[href], input:not([type=hidden]), select, textarea, [role=tab], [role=checkbox], [role=combobox], [role=button], summary';

interface Offender { control: string; width: number; height: number }

// Measured in the page so computed visibility, labels and pseudo-elements are
// the browser's own. Exemptions, each deliberate:
//  - hidden, disabled and aria-disabled controls (not operable);
//  - links set inline inside a sentence (WCAG 2.5.8 inline exception);
//  - a checkbox or radio inside a <label>: the label is the target, so the
//    label's box is measured;
//  - a control smaller than 44 px whose ::before covers 44 px of height and
//    wins the hit test 20 px above and below its centre (the glyph pattern).
async function smallTargets(page: Page): Promise<Offender[]> {
  return page.evaluate(
    ({ selector, min, glyph }) => {
      const out: { control: string; width: number; height: number }[] = [];
      for (const el of Array.from(document.querySelectorAll<HTMLElement>(selector))) {
        const style = getComputedStyle(el);
        if (style.visibility === "hidden" || style.display === "none") continue;
        if (el.closest("[hidden], [inert], [aria-hidden=true]")) continue;
        if ((el as HTMLButtonElement).disabled || el.getAttribute("aria-disabled") === "true") continue;
        if (el.tagName === "A" && style.display === "inline") continue;
        const kind = (el as HTMLInputElement).type;
        const label = kind === "checkbox" || kind === "radio" ? el.closest("label") : null;
        const rect = (label ?? el).getBoundingClientRect();
        if (rect.width < 2 || rect.height < 2) continue; // sr-only
        if (rect.bottom < 0 || rect.right < 0) continue;
        const name =
          el.getAttribute("aria-label") || (el.textContent ?? "").trim().slice(0, 40) ||
          el.getAttribute("placeholder") || el.tagName.toLowerCase();
        const report = { control: `${el.tagName.toLowerCase()} "${name}"`, width: Math.round(rect.width), height: Math.round(rect.height) };
        if (rect.height >= min) continue;
        // Glyph pattern: box >= 24 wide and tall, ::before >= 44 tall and
        // the control answers a pointer 20 px above and below its centre.
        const before = getComputedStyle(el, "::before");
        const reach = parseFloat(before.height);
        if (rect.width >= glyph && rect.height >= glyph && before.position === "absolute" && reach >= min) {
          const cx = rect.left + rect.width / 2;
          const cy = rect.top + rect.height / 2;
          const hit = (y: number) => document.elementFromPoint(cx, y)?.closest(selector) === el;
          if (hit(cy - 20) && hit(cy + 20)) continue;
        }
        out.push(report);
      }
      return out;
    },
    { selector: CONTROLS, min: MIN_HEIGHT, glyph: MIN_GLYPH },
  );
}

async function expectAccessible(page: Page, screen: string) {
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  expect(overflow, `${screen}: horizontal overflow`).toBeLessThanOrEqual(0);

  expect(await smallTargets(page), `${screen}: targets under ${MIN_HEIGHT} px`).toEqual([]);

  const { violations } = await new AxeBuilder({ page })
    .withRules(["color-contrast", "label-content-name-mismatch"])
    .analyze();
  const serious = violations
    .filter((v) => v.impact === "serious" || v.impact === "critical")
    .map((v) => ({ rule: v.id, nodes: v.nodes.slice(0, 6).map((n) => `${n.target.join(" ")} :: ${n.any[0]?.message ?? n.all[0]?.message ?? ""}`), total: v.nodes.length }));
  expect(serious, `${screen}: axe`).toEqual([]);
}

const log = (service: string, body: string, severity = "INFO") => ({
  timestamp: "2026-09-17T10:00:00Z", severity, service, source: "application", body, traceId: "", spanId: "",
});

async function stubLogs(page: Page) {
  await page.route("**/api/v1/logs/services*", (route) =>
    route.fulfill({ json: { services: ["checkout-api", "inventory-api"], workloads: ["shop/checkout"] } }),
  );
  await page.route(/\/api\/v1\/logs(?:\?.*)?$/, (route) => {
    const service = new URL(route.request().url()).searchParams.get("service") ?? "checkout-api";
    return route.fulfill({
      json: {
        logs: [log(service, `${service} ready`), log(service, `${service} slow upstream`, "WARN")],
        resolutions: [], nextCursor: "",
      },
    });
  });
}

for (const theme of ["light", "dark"] as const) {
  test.describe(`${theme} theme at phone width`, () => {
    test.beforeEach(async ({ page }) => {
      await page.addInitScript((t) => localStorage.setItem("theme", t), theme);
    });

    test("Signals > Logs, service panels", async ({ page }) => {
      await stubLogs(page);
      await page.goto("/logs?services=checkout-api%2Cinventory-api&display=panels&severity=WARN");
      await expect(page.getByRole("region", { name: "Logs for checkout-api" })).toContainText("checkout-api ready");
      await expect(page.getByRole("button", { name: "Remove checkout-api" })).toBeVisible();
      await expectAccessible(page, "logs panels");
    });

    test("Signals > Logs with the custom time range open", async ({ page }) => {
      // No service chips here: the popover covers them, and a covered control
      // is not a target. The chips are audited by the panels test above.
      await stubLogs(page);
      await page.goto("/logs");
      await page.getByRole("button", { name: "Custom time range" }).click();
      await expect(page.getByRole("form", { name: "Absolute time range" })).toBeVisible();
      await expectAccessible(page, "logs custom range");
    });

    test("AI screen, every tab", async ({ page }) => {
      await stubBase(page, true);
      const s = await stubGateway(page);
      const now = "2026-09-22T10:00:00Z";
      s.workloads.push({ id: "wl-x", project: "payments", name: "checkout-agent", kind: "agent", createdAt: now, updatedAt: now });
      s.keys.push({ id: "key-prod", workloadId: "wl-x", name: "prod", prefix: "sk-bf-e2e-raw", state: "active", createdAt: now, updatedAt: now });
      await page.goto("/ai?project=payments");
      for (const name of ["Usage", "Workloads", "Access & budgets"]) {
        await page.getByRole("tab", { name }).click();
        await expect(page.getByRole("tab", { name })).toHaveAttribute("aria-selected", "true");
        if (name === "Workloads") await expect(page.getByTestId("ai-workloads")).toContainText("checkout-agent");
        if (name === "Access & budgets") await page.getByLabel("Workload").selectOption("wl-x");
        await expectAccessible(page, `ai ${name}`);
      }
    });
  });
}

test("tablet width keeps the same floor: the sidebar is persistent at 768 px", async ({ page }) => {
  await page.setViewportSize({ width: 768, height: 900 });
  await stubLogs(page);
  await page.goto("/logs?services=checkout-api%2Cinventory-api&display=panels");
  await expect(page.getByRole("region", { name: "Logs for checkout-api" })).toContainText("checkout-api ready");
  await expectAccessible(page, "logs panels at 768");
});

test("label in name holds at desktop width (project switcher, severity select)", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 800 });
  await stubLogs(page);
  await page.goto("/logs");
  await expect(page.getByRole("button", { name: /^Project / })).toBeVisible();
  const { violations } = await new AxeBuilder({ page }).withRules(["label-content-name-mismatch"]).analyze();
  expect(violations.map((v) => v.nodes.map((n) => n.target.join(" ")))).toEqual([]);
});
