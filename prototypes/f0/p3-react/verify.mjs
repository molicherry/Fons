import { createHash } from "node:crypto";
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, posix, resolve } from "node:path";

// This is an acceptance fixture, not a production Host. All commands below go
// through the browser's HTTP stack; browser-only return values are not evidence
// that a server rejected a stale write.
const startedAt = new Date().toISOString();
const outArg = process.argv.indexOf("--out");
const output = resolve(outArg >= 0 ? process.argv[outArg + 1] : "../../../work/p3-react-current.json");
const caseDefinitions = [
  ["A08-01.shared", "Both independent plugins share the Host React and SDK contexts"],
  ["A08-01.runtime-versions", "Both incompatible React bounds are refused"],
  ["A08-01.subpaths", "All six shared specifiers map into the selected immutable release"],
  ["A08-01.import-graph", "Every executable artifact has a complete emitted import/module graph"],
  ["A08-01.network", "Real browser requests use only the selected shared runtime URLs"],
  ["A08-01.hooks", "Hook state remains isolated between plugins"],
  ["A08-01.theme", "Host context updates reach both plugins"],
  ["A08-01.routing", "Plugin navigation updates the Host and both plugins"],
  ["A08-01.optional-404", "An actual missing asset returns 404 without blocking compatible plugins"],
  ["A08-02.sdk", "A server refuses an unsupported client SDK without creating facts"],
  ["A08-02.old-write", "Old binding and contract writes are refused after L1 to L2, without facts"],
  ["A08-02.refresh", "ETag revalidation and browser refresh yield a consistent L2 manifest/runtime"],
  ["A08-02.late-generation", "A delayed L1 response cannot update the L2 component"],
  ["A08-02.integrity.plugin", "The server returns no corrupted plugin bytes and its entry does not execute"],
  ["A08-02.integrity.shared-chunk", "The server returns no corrupted shared chunk bytes and it does not execute"],
  ["A08-01.page-errors", "The valid shared-runtime page has no uncaught errors"],
];
const cases = new Map(caseDefinitions.map(([id, expected]) => [id, { id, status: "not-run", expected, actual: null }]));
const network = [];
const pageErrors = [];
const expectedIntegrityFailures = [];
let requestSequence = 0;
let fixture;
let browser;
let artifactIndex;
let browserVersion;
let manifestL1;
let manifestL2;
let bootstrapError;
const record = (id, passed, actual) => {
  const previous = cases.get(id);
  cases.set(id, { ...previous, status: passed ? "passed" : "failed", actual });
  console.log(`${passed ? "[PASS]" : "[FAIL]"} ${id}`);
};
const pause = (ms) => new Promise((done) => setTimeout(done, ms));
const waitUntil = async (predicate, message, timeout = 10000) => {
  const deadline = Date.now() + timeout;
  while (Date.now() < deadline) {
    if (await predicate()) return;
    await pause(25);
  }
  throw new Error(message);
};
const observe = (page, label) => {
  const requests = new WeakMap();
  page.on("request", (request) => {
    const row = {
      id: ++requestSequence,
      page: label,
      at: new Date().toISOString(),
      method: request.method(),
      url: request.url(),
      resource_type: request.resourceType(),
      post_data: request.postData(),
    };
    network.push(row);
    requests.set(request, row);
  });
  page.on("response", (response) => {
    const row = requests.get(response.request());
    if (row) {
      const headers = response.headers();
      Object.assign(row, {
        status: response.status(),
        content_type: headers["content-type"],
        cache_control: headers["cache-control"],
        etag: headers.etag,
      });
    }
  });
  page.on("requestfailed", (request) => {
    const row = requests.get(request);
    if (row) row.failure = request.failure()?.errorText;
  });
  page.on("pageerror", (error) => {
    const item = { page: label, error: String(error) };
    (label.startsWith("integrity-") ? expectedIntegrityFailures : pageErrors).push(item);
  });
};
const browserJSON = (page, path, options = {}) => page.evaluate(async ({ path, options }) => {
  const response = await fetch(path, options);
  const text = await response.text();
  let body;
  try { body = JSON.parse(text); } catch { body = text; }
  return {
    status: response.status,
    body,
    etag: response.headers.get("etag"),
    cache_control: response.headers.get("cache-control"),
  };
}, { path, options });
const command = (page, body) => browserJSON(page, "/api/command", {
  method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(body),
});
const commandBody = (manifest, overrides = {}) => ({
  client_sdk: "0.1.0",
  binding_revision: manifest.binding_revision,
  contract_version: manifest.contract_version,
  generation: manifest.generation,
  value: 1,
  ...overrides,
});
const control = async (body) => {
  const response = await fetch(fixture.url + "/__control", {
    method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(body),
  });
  if (!response.ok) throw new Error(`control ${body.action} returned ${response.status}: ${await response.text()}`);
  return response.json();
};
const facts = async (page) => (await browserJSON(page, "/api/facts")).body.facts;
const ready = (page) => page.waitForFunction(() => document.getElementById("status")?.textContent === "ready", null, { timeout: 20000 });
const hash = (text) => createHash("sha256").update(text).digest("hex");

try {
  const { startFixture } = await import("./serve.mjs");
  const { chromium } = await import("playwright-core");
  fixture = await startFixture({ root: process.cwd(), port: 0, enableControl: true });
  artifactIndex = fixture.index ?? JSON.parse(readFileSync("artifacts/index.json", "utf8"));
  const executablePath = process.env.CHROME_BIN || process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE || process.env.CHROME || chromium.executablePath();
  if (!existsSync(executablePath)) throw new Error(`Browser executable is missing: ${executablePath}; set CHROME or install the locked Playwright browser`);
  browser = await chromium.launch({ executablePath, args: ["--no-sandbox", "--disable-dev-shm-usage"] });
  browserVersion = await browser.version();
  const page = await browser.newPage();
  observe(page, "baseline");
  await page.goto(fixture.url + "/", { waitUntil: "load" });
  await ready(page);
  manifestL1 = await page.evaluate(() => window.__fonsManifest);
  const report = await page.evaluate(() => window.__fonsReport);
  const loaded = report.filter((item) => item.loaded);
  const byId = Object.fromEntries(report.map((item) => [item.id, item]));
  record("A08-01.shared", loaded.length === 2 &&
    ["plugin-a", "plugin-b"].every((id) => byId[id]?.loaded &&
      byId[id].runtime.reactIsHostReact && byId[id].runtime.themeIsHostContext && byId[id].runtime.routeIsHostContext), report);
  record("A08-01.runtime-versions", !byId["plugin-mismatch"]?.loaded && !byId["plugin-future"]?.loaded &&
    /outside/.test(byId["plugin-mismatch"]?.reason ?? "") && /outside/.test(byId["plugin-future"]?.reason ?? ""),
    { lower: byId["plugin-future"], upper: byId["plugin-mismatch"] });
  const sharedSpecifiers = ["react", "react/jsx-runtime", "react/jsx-dev-runtime", "react-dom", "react-dom/client", "@fons/web"];
  const imports = manifestL1.shared_runtime?.imports ?? {};
  const runtimeVersions = manifestL1.shared_runtime?.versions ?? {};
  record("A08-01.subpaths", sharedSpecifiers.every((name) => typeof imports[name] === "string" &&
    imports[name].includes(`/assets/${artifactIndex.release}/`)) &&
    ["react", "react_dom", "web_sdk"].every((name) => /^\d+\.\d+\.\d+$/.test(runtimeVersions[name] ?? "")),
    { imports, versions: runtimeVersions });

  const graph = artifactIndex.graph ?? [];
  const executableFiles = Object.keys(artifactIndex.files).filter((path) => /\.m?js$/.test(path));
  const graphPaths = new Set(graph.map((entry) => entry.path));
  const allowedExternal = new Set(sharedSpecifiers);
  const unresolved = [];
  const privateSharedModules = [];
  for (const entry of graph) {
    for (const specifier of [...(entry.imports ?? []), ...(entry.dynamicImports ?? [])]) {
      if (allowedExternal.has(specifier) || graphPaths.has(specifier) || graphPaths.has(posix.normalize(posix.join(posix.dirname(entry.path), specifier)))) continue;
      unresolved.push({ path: entry.path, specifier });
    }
    if (!entry.path.startsWith("shared/")) {
      for (const module of entry.modules ?? []) {
        if (/(?:^|\/)node_modules\/(?:\.pnpm\/[^/]+\/node_modules\/)?(?:react(?:-dom)?|@fons\/web)(?:\/|$)/.test(module)) {
          privateSharedModules.push({ path: entry.path, module });
        }
      }
    }
  }
  record("A08-01.import-graph", executableFiles.length > 0 && executableFiles.every((path) => graphPaths.has(path)) &&
    graph.every((entry) => Array.isArray(entry.imports) && Array.isArray(entry.dynamicImports) && Array.isArray(entry.modules)) &&
    unresolved.length === 0 && privateSharedModules.length === 0,
    { executable_files: executableFiles, unresolved, private_shared_modules: privateSharedModules, graph });

  record("A08-01.optional-404", loaded.length === 2 && !byId["plugin-missing"]?.loaded &&
    /404/.test(byId["plugin-missing"]?.reason ?? "") && network.some((item) => item.page === "baseline" &&
      /plugin-missing/.test(item.url) && item.status === 404), { entry: byId["plugin-missing"], requests: network.filter((item) => /plugin-missing/.test(item.url)) });
  const initialTheme = await page.locator("#theme-value").textContent();
  await page.click("#toggle");
  await page.waitForFunction(() => document.getElementById("theme-value")?.textContent === "dark");
  const theme = await page.evaluate(() => ({ host: document.getElementById("theme-value")?.textContent,
    plugins: [...document.querySelectorAll(".plugin-theme")].map((node) => node.textContent) }));
  record("A08-01.theme", initialTheme === "light" && theme.host === "dark" && theme.plugins.length === 2 && theme.plugins.every((value) => value === "dark"), theme);
  await page.click('[data-plugin-id="plugin-a"] .plugin-nav');
  await page.waitForFunction(() => document.getElementById("route-value")?.textContent === "/detail");
  const route = await page.evaluate(() => ({ host: document.getElementById("route-value")?.textContent,
    plugins: [...document.querySelectorAll(".plugin-route")].map((node) => node.textContent) }));
  record("A08-01.routing", route.host === "/detail" && route.plugins.length === 2 && route.plugins.every((value) => value === "/detail"), route);
  await page.click('[data-plugin-id="plugin-a"] .plugin-count');
  await page.click('[data-plugin-id="plugin-a"] .plugin-count');
  const counts = await page.evaluate(() => ({ a: document.querySelector('[data-plugin-id="plugin-a"] .plugin-count')?.textContent,
    b: document.querySelector('[data-plugin-id="plugin-b"] .plugin-count')?.textContent }));
  record("A08-01.hooks", counts.a === "count:2" && counts.b === "count:0", counts);

  const initialNetwork = network.filter((item) => item.page === "baseline" && item.resource_type === "script");
  const sharedRequests = initialNetwork.filter((item) => new URL(item.url).pathname.includes("/shared/"));
  const repeated = sharedRequests.filter((item, index, all) => all.findIndex((other) => other.url === item.url) !== index);
  record("A08-01.network", sharedRequests.length >= 4 && repeated.length === 0 &&
    initialNetwork.every((item) => item.url.startsWith(fixture.url + `/assets/${artifactIndex.release}/`)),
    { shared_requests: sharedRequests, repeated, scripts: initialNetwork });

  const beforeUnsupported = await facts(page);
  const oldSdk = await command(page, commandBody(manifestL1, { client_sdk: "0.0.9" }));
  const afterUnsupported = await facts(page);
  record("A08-02.sdk", oldSdk.status >= 400 && /UNSUPPORTED_VERSION/.test(JSON.stringify(oldSdk.body)) &&
    JSON.stringify(beforeUnsupported) === JSON.stringify(afterUnsupported), { result: oldSdk, before: beforeUnsupported, after: afterUnsupported });
  const currentL1 = await command(page, commandBody(manifestL1));
  if (currentL1.status !== 200) throw new Error(`The valid L1 control command was refused: ${JSON.stringify(currentL1)}`);
  const initialManifest = await browserJSON(page, "/manifest");
  const cachedManifest = await browserJSON(page, "/manifest", { headers: { "if-none-match": initialManifest.etag } });

  await page.evaluate(() => { window.__acceptanceDelayed = window.__fonsStartDelayedQuery(); });
  await waitUntil(() => {
    const pending = fixture.state.pendingQueries;
    return typeof pending === "number" ? pending > 0 : (pending?.size ?? pending?.length ?? 0) > 0;
  }, "The L1 delayed query was not admitted before the server switch");
  await control({ action: "switch", version: "L2" });
  const beforeOld = await facts(page);
  const oldBindingAndContract = await command(page, commandBody(manifestL1));
  const oldBinding = await command(page, commandBody(manifestL1, { contract_version: "2.0.0", generation: "L2" }));
  const oldContract = await command(page, commandBody(manifestL1, { binding_revision: "binding-L2", generation: "L2" }));
  const afterOld = await facts(page);
  record("A08-02.old-write", [oldBindingAndContract, oldBinding, oldContract].every((result) => result.status === 409) &&
    JSON.stringify(beforeOld) === JSON.stringify(afterOld), { controls: { current_l1: currentL1 }, oldBindingAndContract, oldBinding, oldContract, before: beforeOld, after: afterOld });

  const revalidated = await browserJSON(page, "/manifest", { headers: { "if-none-match": initialManifest.etag } });
  await page.evaluate(() => window.__fonsRefresh());
  await ready(page);
  manifestL2 = await page.evaluate(() => window.__fonsManifest);
  await control({ action: "releaseQueries" });
  const delayed = await page.evaluate(() => window.__acceptanceDelayed);
  const queryValue = await page.locator("#query-value").textContent();
  record("A08-02.late-generation", delayed.applied === false && queryValue !== "L1", { delayed, query_value: queryValue, generation: manifestL2.generation });
  const currentL2 = await command(page, commandBody(manifestL2));
  const afterCurrent = await facts(page);
  await page.reload({ waitUntil: "load" });
  await ready(page);
  const refreshed = await page.evaluate(() => ({ manifest: window.__fonsManifest, report: window.__fonsReport,
    react: window.__fonsReact.version, sdk: window.__fonsSdk }));
  record("A08-02.refresh", cachedManifest.status === 304 && initialManifest.etag && revalidated.status === 200 &&
    revalidated.etag !== initialManifest.etag && /no-cache/.test(revalidated.cache_control ?? "") &&
    manifestL2.generation === "L2" && manifestL2.binding_revision === "binding-L2" && manifestL2.contract_version === "2.0.0" &&
    refreshed.manifest.generation === "L2" && refreshed.react === refreshed.manifest.shared_runtime.versions.react &&
    refreshed.sdk === refreshed.manifest.shared_runtime.versions.web_sdk && refreshed.report.filter((item) => item.loaded).length === 2 &&
    currentL2.status === 200 && afterCurrent.length === afterOld.length + 1,
    { initial: initialManifest, cached: cachedManifest, revalidated, refreshed, current_l2: currentL2, facts: afterCurrent });
  record("A08-01.page-errors", pageErrors.length === 0, pageErrors);

  for (const [kind, id, select] of [
    ["plugin", "A08-02.integrity.plugin", (path) => /plugins\/plugin-b\/.*\.js$/.test(path)],
    ["shared-chunk", "A08-02.integrity.shared-chunk", (path) => /^shared\/chunks\/.*\.js$/.test(path)],
  ]) {
    const path = Object.keys(artifactIndex.files).find(select);
    if (!path) { record(id, false, { error: `No ${kind} artifact exists in the complete index` }); continue; }
    const sentinel = `globalThis.__fonsCorruptArtifactExecuted = ${JSON.stringify(kind)};`;
    await control({ action: "tamper", path, bytes: sentinel });
    try {
      const integrityPage = await browser.newPage();
      observe(integrityPage, "integrity-" + kind);
      await integrityPage.addInitScript(() => { window.__fonsCorruptArtifactExecuted = false; });
      await integrityPage.goto(fixture.url + "/manifest", { waitUntil: "load" });
      const raw = await browserJSON(integrityPage, `/assets/${artifactIndex.release}/${path}`);
      // A fresh page/context is required: a previously cached immutable module
      // must not hide the corruption under test.
      await integrityPage.goto(fixture.url + "/", { waitUntil: "load" }).catch((error) => expectedIntegrityFailures.push({ page: "integrity-" + kind, error: String(error) }));
      if (kind === "plugin") await ready(integrityPage);
      const executed = await integrityPage.evaluate(() => window.__fonsCorruptArtifactExecuted);
      const pluginReport = kind === "plugin" ? await integrityPage.evaluate(() => window.__fonsReport) : null;
      record(id, raw.status === 409 && /ARTIFACT_INTEGRITY/.test(JSON.stringify(raw.body)) &&
        !JSON.stringify(raw.body).includes(sentinel) && executed === false &&
        (kind !== "plugin" || !pluginReport.find((item) => item.id === "plugin-b")?.loaded),
        { path, response: raw, executed, plugin_report: pluginReport,
          network: network.filter((item) => item.page === "integrity-" + kind) });
      await integrityPage.close();
    } finally {
      await control({ action: "restore", path });
    }
  }
} catch (error) {
  bootstrapError = { name: error.name, message: error.message, stack: error.stack };
  const prerequisite = /Browser executable is missing|Executable doesn't exist|Cannot find package|ENOENT|ERR_MODULE_NOT_FOUND/.test(String(error));
  cases.set("fixture.execution", {
    id: "fixture.execution", status: prerequisite ? "blocked" : "failed",
    expected: "The locked build and real browser execute the acceptance fixture", actual: bootstrapError,
  });
  console.error(`[${prerequisite ? "BLOCKED" : "FAIL"}] ${error.stack ?? error}`);
} finally {
  if (browser) {
    try { await browser.close(); } catch (error) {
      cases.set("fixture.cleanup.browser", { id: "fixture.cleanup.browser", status: "failed", expected: "The browser closes", actual: String(error) });
    }
  }
  if (fixture) {
    try { await fixture.close(); } catch (error) {
      cases.set("fixture.cleanup.server", { id: "fixture.cleanup.server", status: "failed", expected: "The HTTP fixture closes", actual: String(error) });
    }
  }
  const results = [...cases.values()];
  const verdict = results.some((item) => item.status === "failed") ? "failed" :
    results.some((item) => item.status === "blocked" || item.status === "not-run") ? "blocked" : "passed";
  const evidence = {
    experiment: "F0-E03 React runtime; A08-01 and A08-02",
    started_at: startedAt,
    finished_at: new Date().toISOString(),
    command: [process.execPath, ...process.argv.slice(1)],
    environment: { node: process.version, chrome: browserVersion, chrome_path: process.env.CHROME_BIN ?? process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE ?? process.env.CHROME ?? null },
    lock_sha256: existsSync("pnpm-lock.yaml") ? hash(readFileSync("pnpm-lock.yaml")) : null,
    release: artifactIndex?.release,
    manifests: { L1: manifestL1, L2: manifestL2 },
    artifact_graph: artifactIndex?.graph ?? [],
    artifact_files: artifactIndex?.files ?? {},
    cases: results,
    network,
    uncaught_page_errors: pageErrors,
    expected_integrity_failures: expectedIntegrityFailures,
    verdict,
  };
  mkdirSync(dirname(output), { recursive: true });
  writeFileSync(output, JSON.stringify(evidence, null, 2) + "\n");
  console.log(`verdict=${verdict} cases=${results.length} evidence=${output}`);
  if (verdict !== "passed") process.exitCode = 1;
}
