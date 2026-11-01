import { spawn } from "node:child_process";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { chromium } from "playwright-core";

const CHROME = "/root/.cache/ms-playwright/chromium-1234/chrome-linux64/chrome";
const PORT = 4173;
const steps = [];
const record = (name, ok, detail, metrics) => steps.push({ name, ok, detail, metrics });

const server = spawn(process.execPath, ["serve.mjs", String(PORT)], { stdio: ["ignore", "pipe", "pipe"] });
let serverLog = "";
server.stdout.on("data", (chunk) => (serverLog += chunk));
server.stderr.on("data", (chunk) => (serverLog += chunk));

async function waitForServer() {
  const deadline = Date.now() + 10000;
  while (Date.now() < deadline) {
    try {
      const res = await fetch("http://127.0.0.1:" + PORT + "/");
      if (res.ok) return;
    } catch {}
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
  throw new Error("server did not start: " + serverLog);
}

let browser;
try {
  await waitForServer();
  browser = await chromium.launch({ executablePath: CHROME, args: ["--no-sandbox", "--disable-dev-shm-usage"] });
  const page = await browser.newPage();
  const pageErrors = [];
  page.on("pageerror", (error) => pageErrors.push(String(error)));
  await page.goto("http://127.0.0.1:" + PORT + "/", { waitUntil: "load" });
  await page.waitForFunction(() => document.getElementById("status")?.textContent === "ready", null, { timeout: 20000 });

  const report = await page.evaluate(() => window.__fonsReport);
  const loaded = report.filter((entry) => entry.loaded);
  const rejected = report.filter((entry) => !entry.loaded);
  record("six plugin entries evaluated", report.length === 6,
    "entries=" + JSON.stringify(report.map((e) => ({ id: e.id, loaded: e.loaded }))));

  record("compatible plugins mount, incompatible ones are isolated",
    loaded.length === 2 && rejected.length === 4,
    "loaded=" + loaded.map((e) => e.id).join(",") + " rejected=" + rejected.map((e) => e.id).join(","));

  const byId = Object.fromEntries(report.map((entry) => [entry.id, entry]));
  record("react upper bound enforced",
    byId["plugin-mismatch"] && !byId["plugin-mismatch"].loaded &&
    /react 19\.3\.1 is outside \[18\.0\.0, 19\.0\.0\)/.test(byId["plugin-mismatch"].reason || ""),
    byId["plugin-mismatch"]?.reason || "missing");

  record("react lower bound enforced",
    byId["plugin-future"] && !byId["plugin-future"].loaded &&
    /react 19\.3\.1 is outside \[19\.99\.0, 20\.0\.0\)/.test(byId["plugin-future"].reason || ""),
    byId["plugin-future"]?.reason || "missing");

  record("failed import does not stop other plugins",
    byId["plugin-missing"] && !byId["plugin-missing"].loaded &&
    /asset request failed with 404/.test(byId["plugin-missing"].reason || "") && loaded.length === 2,
    byId["plugin-missing"]?.reason || "missing");

  record("tampered asset is rejected by its digest",
    byId["plugin-tampered"] && !byId["plugin-tampered"].loaded &&
    /integrity mismatch/.test(byId["plugin-tampered"].reason || ""),
    byId["plugin-tampered"]?.reason || "missing");

  const client = await page.evaluate(() => ({
    old: window.__fonsRequest("0.0.9"),
    current: window.__fonsRequest("0.1.0")
  }));
  record("an older client SDK is refused",
    client.old.ok === false && client.old.code === "UNSUPPORTED_VERSION" && client.current.ok === true,
    JSON.stringify(client));

  const allowedSpecifiers = new Set(["react", "react/jsx-runtime", "react-dom", "react-dom/client", "@fons/web"]);
  const graph = ["plugin-a", "plugin-b"].map((plugin) => {
    const text = readFileSync(plugin + "/dist/" + plugin + ".js", "utf8");
    const specifiers = [...text.matchAll(/(?:from|import)\s*["']([^"']+)["']/g)].map((match) => match[1]);
    return { plugin, specifiers: [...new Set(specifiers)] };
  });
  record("plugin bundles only import shared modules",
    graph.every((entry) => entry.specifiers.length > 0 && entry.specifiers.every((name) => allowedSpecifiers.has(name))),
    JSON.stringify(graph));

  record("plugins share the host React instance",
    loaded.length === 2 && loaded.every((entry) => entry.runtime.reactIsHostReact === true),
    "runtime=" + JSON.stringify(loaded.map((e) => ({ id: e.id, shared: e.runtime.reactIsHostReact }))));

  record("plugins share the host theme context",
    loaded.length === 2 && loaded.every((entry) => entry.runtime.themeIsHostContext === true),
    "runtime=" + JSON.stringify(loaded.map((e) => ({ id: e.id, shared: e.runtime.themeIsHostContext }))));

  record("plugins share the host route context",
    loaded.length === 2 && loaded.every((entry) => entry.runtime.routeIsHostContext === true),
    "runtime=" + JSON.stringify(loaded.map((e) => ({ id: e.id, shared: e.runtime.routeIsHostContext }))));

  const initial = await page.evaluate(() => ({
    theme: document.getElementById("theme-value")?.textContent,
    route: document.getElementById("route-value")?.textContent,
    pluginThemes: Array.from(document.querySelectorAll(".plugin-theme")).map((node) => node.textContent),
    pluginRoutes: Array.from(document.querySelectorAll(".plugin-route")).map((node) => node.textContent)
  }));
  record("initial theme and route reach both plugins",
    initial.theme === "light" && initial.route === "/" &&
    initial.pluginThemes.length === 2 && initial.pluginThemes.every((v) => v === "light") &&
    initial.pluginRoutes.length === 2 && initial.pluginRoutes.every((v) => v === "/"),
    JSON.stringify(initial));

  await page.click("#toggle");
  await page.waitForFunction(() => document.getElementById("theme-value")?.textContent === "dark", null, { timeout: 5000 });
  const afterToggle = await page.evaluate(() => ({
    host: document.getElementById("theme-value")?.textContent,
    plugins: Array.from(document.querySelectorAll(".plugin-theme")).map((node) => node.textContent)
  }));
  record("context update propagates to both plugins",
    afterToggle.host === "dark" && afterToggle.plugins.every((value) => value === "dark"),
    JSON.stringify(afterToggle));

  await page.click('[data-plugin-id="plugin-a"] .plugin-nav');
  await page.waitForFunction(() => document.getElementById("route-value")?.textContent === "/detail", null, { timeout: 5000 });
  const afterRoute = await page.evaluate(() => ({
    host: document.getElementById("route-value")?.textContent,
    plugins: Array.from(document.querySelectorAll(".plugin-route")).map((node) => node.textContent)
  }));
  record("plugin navigation updates the shared route",
    afterRoute.host === "/detail" && afterRoute.plugins.length === 2 && afterRoute.plugins.every((value) => value === "/detail"),
    JSON.stringify(afterRoute));

  await page.click('[data-plugin-id="plugin-a"] .plugin-count');
  await page.click('[data-plugin-id="plugin-a"] .plugin-count');
  const counters = await page.evaluate(() => ({
    a: document.querySelector('[data-plugin-id="plugin-a"] .plugin-count')?.textContent,
    b: document.querySelector('[data-plugin-id="plugin-b"] .plugin-count')?.textContent
  }));
  record("hooks state is isolated per plugin",
    counters.a === "count:2" && counters.b === "count:0", JSON.stringify(counters));

  const moduleUrls = await page.evaluate(() => performance.getEntriesByType("resource")
    .map((entry) => entry.name)
    .filter((name) => name.includes("/shared/")));
  const uniqueShared = [...new Set(moduleUrls)];
  record("shared runtime loaded as a bounded module set",
    uniqueShared.length >= 5 && uniqueShared.length <= 12,
    "requests=" + moduleUrls.length + " unique=" + uniqueShared.length);

  record("no uncaught page errors", pageErrors.length === 0, pageErrors.join(" | ") || "none");

  // Serve a modified shared runtime and check that no plugin is admitted.
  const tamperedPage = await browser.newPage();
  await tamperedPage.route("**/shared/web-sdk.js", async (route) => {
    const response = await route.fetch();
    const body = await response.text();
    await route.fulfill({ response, body: body + "\n//tampered shared runtime\n" });
  });
  await tamperedPage.goto("http://127.0.0.1:" + PORT + "/", { waitUntil: "load" });
  await tamperedPage.waitForFunction(() => document.getElementById("status")?.textContent === "ready", null, { timeout: 20000 });
  const sharedReport = await tamperedPage.evaluate(() => window.__fonsReport);
  record("tampered shared runtime blocks every plugin",
    sharedReport.length === 6 && sharedReport.every((entry) => !entry.loaded && /shared runtime integrity/.test(entry.reason || "")),
    JSON.stringify(sharedReport.slice(0, 2)));
  await tamperedPage.close();

  const evidence = {
    experiment: "P3 React shared runtime with independently built plugins",
    started_at: new Date().toISOString(),
    environment: {
      chrome: await browser.version(),
      node: process.version,
      host_react: await page.evaluate(() => window.__fonsReact.version),
      sdk: await page.evaluate(() => window.__fonsSdk)
    },
    steps,
    verdict: steps.every((step) => step.ok) ? "passed" : "failed"
  };
  mkdirSync("../evidence", { recursive: true });
  writeFileSync("../evidence/p3-react.json", JSON.stringify(evidence, null, 2) + "\n");
  console.log("verdict=" + evidence.verdict + " steps=" + steps.length);
  for (const step of steps) console.log((step.ok ? "[PASS] " : "[FAIL] ") + step.name + " — " + step.detail);
  if (evidence.verdict !== "passed") process.exitCode = 1;
} catch (error) {
  record("prototype run", false, String(error));
  const evidence = {
    experiment: "P3 React shared runtime with independently built plugins",
    started_at: new Date().toISOString(),
    environment: { chrome: CHROME, node: process.version },
    steps,
    verdict: "failed"
  };
  mkdirSync("../evidence", { recursive: true });
  writeFileSync("../evidence/p3-react.json", JSON.stringify(evidence, null, 2) + "\n");
  console.log("[FAIL] " + String(error));
  process.exitCode = 1;
} finally {
  if (browser) await browser.close();
  server.kill();
}
