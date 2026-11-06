import { createServer } from "node:http";
import { createHash } from "node:crypto";
import { open, readFile, writeFile } from "node:fs/promises";
import { extname, join, resolve } from "node:path";
import { pathToFileURL } from "node:url";

const MAX_ASSET_BYTES = 8 * 1024 * 1024;
const MAX_REQUEST_BYTES = 16 * 1024;
const types = { ".js": "text/javascript; charset=utf-8", ".json": "application/json; charset=utf-8", ".css": "text/css; charset=utf-8", ".html": "text/html; charset=utf-8" };
const hash = (bytes) => createHash("sha256").update(bytes).digest("hex");
const safePath = (path) => typeof path === "string" && path.length > 0 && !path.startsWith("/") && path.split("/").every((part) => /^[A-Za-z0-9._-]+$/.test(part) && part !== "." && part !== "..");

// Read through a single file descriptor into a bounded buffer. Only this exact
// verified buffer can leave the server; never reopen a replaceable filename.
export async function readVerifiedAsset(path, expected) {
  if (!expected || !Number.isSafeInteger(expected.size) || expected.size < 0 || expected.size > MAX_ASSET_BYTES || !/^[a-f0-9]{64}$/.test(expected.sha256)) throw new Error("invalid asset index");
  const file = await open(path, "r");
  try {
    const stat = await file.stat();
    if (!stat.isFile() || stat.size !== expected.size) throw new Error("asset size mismatch");
    const buffer = Buffer.alloc(expected.size + 1);
    let length = 0;
    while (length < buffer.length) {
      const { bytesRead } = await file.read(buffer, length, buffer.length - length, null);
      if (!bytesRead) break;
      length += bytesRead;
    }
    if (length !== expected.size) throw new Error("asset size changed during read");
    const data = buffer.subarray(0, length);
    if (hash(data) !== expected.sha256) throw new Error("asset digest mismatch");
    return data;
  } finally {
    await file.close();
  }
}

function json(res, status, value, headers = {}) {
  const bytes = Buffer.from(JSON.stringify(value));
  res.writeHead(status, { "content-type": "application/json; charset=utf-8", "content-length": bytes.length, "cache-control": "no-store", ...headers });
  res.end(bytes);
}
async function requestJSON(req) {
  const buffers = [];
  let length = 0;
  for await (const part of req) {
    length += part.length;
    if (length > MAX_REQUEST_BYTES) throw new Error("request exceeds 16 KiB");
    buffers.push(part);
  }
  return JSON.parse(Buffer.concat(buffers).toString("utf8"));
}

export async function startFixture({ root = process.cwd(), port = 0, enableControl = false, index: suppliedIndex } = {}) {
  const index = suppliedIndex || JSON.parse(await readFile(join(root, "artifacts/index.json"), "utf8"));
  if (!/^[a-f0-9]{64}$/.test(index.release) || !index.files || Object.keys(index.files).some((path) => !safePath(path))) throw new Error("invalid artifact release index");
  const release = index.release;
  const contentRoot = join(root, "artifacts", release, "content");
  const state = { version: "L1", facts: [], pendingQueries: new Map(), requests: [], sequence: 0 };
  const originals = new Map();
  const assetPath = (path) => {
    if (!safePath(path) || !Object.hasOwn(index.files, path)) throw new Error("asset is not indexed");
    return join(contentRoot, path);
  };
  const manifest = () => ({
    manifest_revision: state.version,
    generation: state.version,
    binding_revision: "binding-" + state.version,
    contract_version: state.version === "L1" ? "1.0.0" : "2.0.0",
    shared_runtime: {
      versions: index.shared_runtime.versions,
      imports: Object.fromEntries(Object.entries(index.shared_runtime.imports).map(([name, path]) => [name, "/assets/" + release + "/" + path]))
    },
    plugins: index.plugins.map((plugin) => ({ ...plugin, entry: "/assets/" + release + "/" + plugin.entry }))
  });
  const server = createServer(async (req, res) => {
    const url = new URL(req.url || "/", "http://127.0.0.1");
    state.requests.push({ method: req.method, path: url.pathname });
    try {
      if (req.method === "GET" && url.pathname === "/manifest") {
        const etag = '"' + hash(Buffer.from(JSON.stringify(manifest()))) + '"';
        const headers = { "cache-control": "private, no-cache", etag };
        if (req.headers["if-none-match"] === etag) {
          res.writeHead(304, headers);
          res.end();
        } else json(res, 200, manifest(), headers);
        return;
      }
      if (req.method === "GET" && url.pathname === "/") {
        const entry = index.graph.find((chunk) => chunk.entry && chunk.path.startsWith("assets/"));
        if (!entry) throw new Error("Host entry is absent from artifact graph");
        const imports = JSON.stringify({ imports: manifest().shared_runtime.imports }).replaceAll("<", "\\u003c");
        const html = Buffer.from('<!doctype html><html><head><meta charset="utf-8"><title>F0 browser fixture</title><script type="importmap">' + imports + '</script></head><body><div id="root"></div><script type="module" src="/assets/' + release + '/' + entry.path + '"></script></body></html>');
        res.writeHead(200, { "content-type": types[".html"], "content-length": html.length, "cache-control": "no-store" });
        res.end(html);
        return;
      }
      if (["GET", "HEAD"].includes(req.method) && url.pathname.startsWith("/assets/")) {
        const prefix = "/assets/" + release + "/";
        const path = url.pathname.slice(prefix.length);
        if (!url.pathname.startsWith(prefix) || !safePath(path) || !Object.hasOwn(index.files, path)) {
          json(res, 404, { code: "ASSET_NOT_FOUND" });
          return;
        }
        let bytes;
        try { bytes = await readVerifiedAsset(assetPath(path), index.files[path]); }
        catch { json(res, 409, { code: "ARTIFACT_INTEGRITY", path }); return; }
        res.writeHead(200, { "content-type": types[extname(path)] || "application/octet-stream", "content-length": bytes.length, "cache-control": "public, max-age=31536000, immutable" });
        res.end(req.method === "HEAD" ? undefined : bytes);
        return;
      }
      if (req.method === "POST" && url.pathname === "/api/command") {
        const body = await requestJSON(req);
        const current = manifest();
        if (body.client_sdk !== index.shared_runtime.versions.web_sdk) { json(res, 409, { code: "UNSUPPORTED_VERSION" }); return; }
        if (body.binding_revision !== current.binding_revision || body.contract_version !== current.contract_version || body.generation !== current.generation) {
          json(res, 409, { code: "STALE_PLAN", current: current.manifest_revision });
          return;
        }
        if (!Number.isSafeInteger(body.value)) { json(res, 400, { code: "INVALID_INPUT" }); return; }
        const fact = { id: state.facts.length + 1, value: body.value, generation: state.version };
        state.facts.push(fact);
        json(res, 200, { code: "OK", fact });
        return;
      }
      if (req.method === "GET" && url.pathname === "/api/facts") { json(res, 200, { facts: state.facts }); return; }
      if (req.method === "GET" && url.pathname === "/api/query") {
        const result = { generation: state.version, value: state.version };
        if (url.searchParams.get("defer") === "1") {
          const id = ++state.sequence;
          const timer = setTimeout(() => { state.pendingQueries.delete(id); if (!res.destroyed) json(res, 504, { code: "QUERY_TIMEOUT" }); }, 15000);
          state.pendingQueries.set(id, () => { clearTimeout(timer); state.pendingQueries.delete(id); if (!res.destroyed) json(res, 200, result); });
          res.on("close", () => { clearTimeout(timer); state.pendingQueries.delete(id); });
        } else json(res, 200, result);
        return;
      }
      if (req.method === "POST" && url.pathname === "/__control" && enableControl) {
        const body = await requestJSON(req);
        if (body.action === "switch" && ["L1", "L2"].includes(body.version)) state.version = body.version;
        else if (body.action === "releaseQueries") for (const finish of [...state.pendingQueries.values()]) finish();
        else if (body.action === "tamper") {
          const path = assetPath(body.path);
          if (!originals.has(body.path)) originals.set(body.path, await readFile(path));
          await writeFile(path, body.bytes ?? Buffer.concat([originals.get(body.path), Buffer.from("\nglobalThis.__corruptExecuted=true;\n")]));
        } else if (body.action === "restore" && originals.has(body.path)) {
          await writeFile(assetPath(body.path), originals.get(body.path));
          originals.delete(body.path);
        } else { json(res, 400, { code: "INVALID_CONTROL" }); return; }
        json(res, 200, { ok: true, version: state.version, pending: state.pendingQueries.size });
        return;
      }
      json(res, 404, { code: "NOT_FOUND" });
    } catch (error) {
      if (!res.headersSent) json(res, 400, { code: "FIXTURE_ERROR", message: String(error.message) });
      else res.destroy(error);
    }
  });
  await new Promise((accept, reject) => { server.once("error", reject); server.listen(port, "127.0.0.1", accept); });
  return {
    server, state, index, release, assetPath, url: "http://127.0.0.1:" + server.address().port,
    close: async () => {
      for (const finish of [...state.pendingQueries.values()]) finish();
      for (const [path, bytes] of originals) await writeFile(assetPath(path), bytes);
      originals.clear();
      server.closeAllConnections();
      await new Promise((done, reject) => server.close((error) => error ? reject(error) : done()));
    }
  };
}

if (process.argv[1] && pathToFileURL(resolve(process.argv[1])).href === import.meta.url) {
  const fixture = await startFixture({ port: Number(process.argv[2] || 4173) });
  console.log("serving verified release " + fixture.release + " at " + fixture.url);
  for (const signal of ["SIGINT", "SIGTERM"]) process.once(signal, async () => { await fixture.close(); process.exit(); });
}
