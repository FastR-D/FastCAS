import assert from "node:assert/strict";
import { mkdir } from "node:fs/promises";
import { chromium } from "playwright-core";

const origin = process.env.FASTCAS_CONTRACT_ORIGIN;
const token = process.env.FASTCAS_CONTRACT_SESSION;
assert.ok(origin && token, "browser fixture required");
const browser = await chromium.launch({
  executablePath: process.env.CHROME_BIN || "/usr/bin/google-chrome",
  headless: true,
  args: ["--no-sandbox"],
});
try {
  const context = await browser.newContext({
    viewport: { width: 1440, height: 1000 },
  });
  await context.addCookies([
    { name: "fastcas_session", value: token, url: origin },
  ]);
  await context.addInitScript(() => {
    window.monitoringCSPViolations = [];
    document.addEventListener("securitypolicyviolation", (event) =>
      window.monitoringCSPViolations.push(event.violatedDirective),
    );
  });
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (error) => errors.push(error.message));
  const response = await page.goto(origin + "/console/");
  assert.match(
    response.headers()["content-security-policy"],
    /style-src 'self';/,
  );
  await page.getByRole("button", { name: "监控面板", exact: true }).click();
  await page.getByRole("heading", { name: "项目分布", exact: true }).waitFor();
  assert.equal(await page.locator(".monitoring-kpi").count(), 6);
  assert.equal(
    await page
      .locator(".monitoring-kpi")
      .nth(1)
      .locator("strong")
      .textContent(),
    "2h 2m",
  );
  assert.equal(
    await page.locator(".monitoring-chart .monitoring-bar").count(),
    30,
  );
  await page.getByRole("button", { name: "论文阅读量", exact: true }).click();
  await page.locator(".monitoring-chart g[tabindex]").last().focus();
  assert.match(
    await page.locator(".monitoring-tooltip").textContent(),
    /论文阅读量 16/,
  );
  await page
    .getByRole("button", { name: "模块分布", exact: true })
    .first()
    .click();
  assert.match(
    await page.locator(".monitoring-modules").textContent(),
    /editor/,
  );
  assert.match(
    await page.getByLabel("项目专属事件", { exact: true }).textContent(),
    /LaTeX 编译 · 12/,
  );
  assert.match(
    await page.getByLabel("项目专属事件", { exact: true }).textContent(),
    /future_metric · 0/,
  );
  await page
    .getByRole("button", { name: "Monitor Admin", exact: true })
    .click();
  await page
    .getByRole("region", { name: "用户活动详情" })
    .getByRole("heading", { name: "用户最近活动" })
    .waitFor();
  assert.equal(
    await page.locator(".monitoring-detail .monitoring-feed li").count(),
    8,
  );
  assert.equal(
    await page
      .locator(".monitoring-detail .monitoring-chart .monitoring-bar")
      .count(),
    30,
  );
  await page.getByRole("button", { name: "关闭用户详情" }).click();
  await page.getByLabel("时间范围", { exact: true }).selectOption("7d");
  await page.getByLabel("项目", { exact: true }).selectOption("write");
  await page.getByRole("button", { name: "刷新", exact: true }).click();
  await page.waitForFunction(
    () =>
      document.querySelectorAll(".monitoring-chart .monitoring-bar").length ===
      7,
  );
  assert.equal(await page.locator(".monitoring-feed li").count(), 3);
  assert.equal(
    await page
      .locator(".monitoring-kpi")
      .nth(1)
      .locator("strong")
      .textContent(),
    "1h 1m",
  );
  await mkdir("../.local/ui-verification", { recursive: true });
  assert.equal(await page.locator(".monitoring [style]").count(), 0);
  for (const theme of ["light", "dark"]) {
    await page.evaluate(
      (theme) => window.fastCASColorMode.setMode(theme),
      theme,
    );
    await page.screenshot({
      path: `../.local/ui-verification/monitoring-${theme}.png`,
      fullPage: true,
    });
  }
  await page.setViewportSize({ width: 390, height: 844 });
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
    "mobile page overflow",
  );
  assert.ok(
    await page
      .locator(".monitoring")
      .evaluate((node) => node.clientWidth > 300),
    "mobile dashboard must retain usable width",
  );
  await page.screenshot({
    path: "../.local/ui-verification/monitoring-mobile.png",
    fullPage: true,
  });
  await page.getByLabel("用户搜索", { exact: true }).fill("no-such-user");
  const emptyResponse = page.waitForResponse(
    (response) =>
      response.url().includes("/monitoring/overview?") &&
      response.status() === 200,
  );
  await page.getByRole("button", { name: "刷新", exact: true }).click();
  await emptyResponse;
  await page.getByText("所选范围内暂无活动", { exact: true }).waitFor();
  assert.equal(
    // Playwright screenshots temporarily hide input carets and leave style="".
    await page.locator('.monitoring [style]:not([style=""])').count(),
    0,
    "inline styles forbidden",
  );
  assert.deepEqual(
    await page.evaluate(() => window.monitoringCSPViolations),
    [],
  );
  assert.deepEqual(errors, []);
  console.log(
    "Monitoring browser contract passed: filters, trends, modules, drill-down, empty state, themes, mobile, strict CSP.",
  );
} finally {
  await browser.close();
}
