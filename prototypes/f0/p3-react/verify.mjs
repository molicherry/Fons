import { spawn } from "node:child_process";
import { writeFileSync, mkdirSync } from "node:fs";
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
  record("three plugin manifests evaluated", report.length === 3,
    "entries=" + JSON.stringify(report.map((e) => ({ id: e.id, loaded: e.loaded }))));

  record("two compatible plugins loaded", loaded.length === 2 && rejected.length === 1,
    "loaded=" + loaded.map((e) => e.id).join(",") + " rejected=" + rejected.map((e) => e.id).join(","));

  record("plugins share the host React instance",
    loaded.length === 2 && loaded.every((entry) => entry.runtime.reactIsHostReact === true),
    "runtime=" + JSON.stringify(loaded.map((e) => ({ id: e.id, shared: e.runtime.reactIsHostReact }))));

  record("plugins share the host SDK context",
    loaded.length === 2 && loaded.every((entry) => entry.runtime.themeIsHostContext === true),
    "runtime=" + JSON.stringify(loaded.map((e) => ({ id: e.id, sharedContext: e.runtime.themeIsHostContext }))));

  record("incompatible peer range rejected",
    rejected.length === 1 && /incompatible/.test(rejected[0].reason || ""),
    "reason=" + (rejected[0]?.reason || "none"));

  const initial = await page.evaluate(() => ({
    host: document.getElementById("theme-value")?.textContent,
    plugins: Array.from(document.querySelectorAll(".plugin-theme")).map((node) => node.textContent)
  }));
  record("initial theme reaches both plugins",
    initial.host === "light" && initial.plugins.length === 2 && initial.plugins.every((value) => value === "light"),
    JSON.stringify(initial));

  await page.click("#toggle");
  await page.waitForFunction(() => document.getElementById("theme-value")?.textContent === "dark", null, { timeout: 5000 });
  const afterToggle = await page.evaluate(() => ({
    host: document.getElementById("theme-value")?.textContent,
    plugins: Array.from(document.querySelectorAll(".plugin-theme")).map((node) => node.textContent)
  }));
  record("context update propagates to both plugins",
    afterToggle.host === "dark" && afterToggle.plugins.length === 2 && afterToggle.plugins.every((value) => value === "dark"),
    JSON.stringify(afterToggle));

  await page.click('[data-plugin-id="plugin-a"] .plugin-count');
  await page.click('[data-plugin-id="plugin-a"] .plugin-count');
  const counters = await page.evaluate(() => ({
    a: document.querySelector('[data-plugin-id="plugin-a"] .plugin-count')?.textContent,
    b: document.querySelector('[data-plugin-id="plugin-b"] .plugin-count')?.textContent
  }));
  record("hooks state is isolated per plugin",
    counters.a === "count:2" && counters.b === "count:0",
    JSON.stringify(counters));

  const moduleUrls = await page.evaluate(() => performance.getEntriesByType("resource").map((entry) => entry.name).filter((name) => name.includes("/shared/")));
  record("shared runtime served once per module", moduleUrls.length >= 4 && new Set(moduleUrls).size === moduleUrls.length,
    "shared modules=" + moduleUrls.length + " unique=" + new Set(moduleUrls).size);

  record("no uncaught page errors", pageErrors.length === 0, pageErrors.join(" | ") || "none");

  const evidence = {
    experiment: "P3 React shared runtime with independently built plugins",
    started_at: new Date().toISOString(),
    environment: {
      chrome: await browser.version(),
      node: process.version,
      host_react: await page.evaluate(() => window.__fonsReact.version),
      sdk: await page.evaluate(() => window.__fonsReport[0]?.runtime?.sdkVersion)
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
  console.log("[FAIL] " + String(error));
  process.exitCode = 1;
} finally {
  if (browser) await browser.close();
  server.kill();
}
