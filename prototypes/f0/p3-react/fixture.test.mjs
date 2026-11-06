import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { mkdtemp, mkdir, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { readVerifiedAsset, startFixture } from "./serve.mjs";

const digest = (bytes) => createHash("sha256").update(bytes).digest("hex");
async function setup(t, { control = true } = {}) {
  const root = await mkdtemp(join(tmpdir(), "f0-web-test-"));
  const bytes = {
    "assets/app.js": Buffer.from("export const host = true;\n"),
    "shared/chunks/runtime.js": Buffer.from("globalThis.shared = true;\n"),
    "plugins/a.js": Buffer.from("export const plugin = true;\n")
  };
  const files = Object.fromEntries(Object.entries(bytes).map(([path, data]) => [path, { size: data.length, sha256: digest(data) }]));
  const release = digest(Buffer.from(JSON.stringify(files)));
  const index = { release, files, graph: [{ entry: true, path: "assets/app.js", imports: [], dynamicImports: [], modules: [] }], shared_runtime: { versions: { react: "19.3.1", react_dom: "19.3.1", web_sdk: "0.1.0" }, imports: {} }, plugins: [] };
  for (const [path, data] of Object.entries(bytes)) {
    const target = join(root, "artifacts", release, "content", path);
    await mkdir(join(target, ".."), { recursive: true });
    await writeFile(target, data);
  }
  const fixture = await startFixture({ root, index, enableControl: control });
  t.after(async () => { await fixture.close(); await rm(root, { recursive: true, force: true }); });
  const post = (path, body) => fetch(fixture.url + path, { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify(body) });
  const asset = (path, options) => fetch(fixture.url + "/assets/" + release + "/" + path, options);
  return { ...fixture, root, bytes, files, post, asset };
}

test("a replacement after verification cannot alter the already verified response buffer", async (t) => {
  const f = await setup(t);
  const path = "plugins/a.js";
  const verified = await readVerifiedAsset(f.assetPath(path), f.files[path]);
  await writeFile(f.assetPath(path), "globalThis.corrupt = true;");
  assert.deepEqual(verified, f.bytes[path]);
  await assert.rejects(readVerifiedAsset(f.assetPath(path), f.files[path]), /size|digest/);
});

test("size and same-size digest corruption send no executable bytes, including shared chunks", async (t) => {
  const f = await setup(t);
  for (const path of ["plugins/a.js", "shared/chunks/runtime.js"]) {
    for (const bad of [Buffer.from("globalThis.CORRUPT_SENTINEL=true;"), Buffer.alloc(f.files[path].size, 88)]) {
      await writeFile(f.assetPath(path), bad);
      const response = await f.asset(path);
      assert.equal(response.status, 409);
      const body = await response.text();
      assert.equal(JSON.parse(body).code, "ARTIFACT_INTEGRITY");
      assert.ok(!body.includes("CORRUPT_SENTINEL"));
      assert.notEqual(body, bad.toString());
      await writeFile(f.assetPath(path), f.bytes[path]);
    }
    const good = await f.asset(path);
    assert.equal(good.status, 200);
    assert.deepEqual(Buffer.from(await good.arrayBuffer()), f.bytes[path]);
    assert.match(good.headers.get("cache-control"), /immutable/);
  }
});

test("HEAD verifies indexed content without a body; unknown disk files and release aliases are refused", async (t) => {
  const f = await setup(t);
  const good = await f.asset("plugins/a.js", { method: "HEAD" });
  assert.equal(good.status, 200);
  assert.equal(await good.text(), "");
  assert.equal(Number(good.headers.get("content-length")), f.files["plugins/a.js"].size);
  await writeFile(join(f.root, "artifacts", f.release, "content", "unindexed.js"), "secret");
  assert.equal((await f.asset("unindexed.js")).status, 404);
  assert.equal((await fetch(f.url + "/assets/" + "0".repeat(64) + "/plugins/a.js")).status, 404);
});

test("L1 to L2 changes ETag and rejects each old write precondition without facts", async (t) => {
  const f = await setup(t);
  const first = await fetch(f.url + "/manifest");
  const etag = first.headers.get("etag");
  assert.match(first.headers.get("cache-control"), /private.*no-cache/);
  const l1 = await first.json();
  assert.equal((await fetch(f.url + "/manifest", { headers: { "if-none-match": etag } })).status, 304);
  await f.post("/__control", { action: "switch", version: "L2" });
  const second = await fetch(f.url + "/manifest", { headers: { "if-none-match": etag } });
  assert.equal(second.status, 200);
  assert.notEqual(second.headers.get("etag"), etag);
  const l2 = await second.json();
  assert.equal(l2.generation, "L2");
  assert.deepEqual(l2.shared_runtime, l1.shared_runtime);
  const current = { client_sdk: "0.1.0", binding_revision: l2.binding_revision, contract_version: l2.contract_version, generation: l2.generation, value: 7 };
  const before = JSON.stringify(f.state.facts);
  for (const old of [{ binding_revision: l1.binding_revision }, { contract_version: l1.contract_version }, { generation: l1.generation }, { client_sdk: "0.0.9" }]) {
    const response = await f.post("/api/command", { ...current, ...old });
    assert.equal(response.status, 409);
    assert.equal(JSON.stringify(f.state.facts), before);
  }
  assert.equal((await f.post("/api/command", current)).status, 200);
  assert.equal(f.state.facts.length, 1);
  assert.equal(f.state.facts[0].generation, "L2");
});

test("a delayed response retains its request generation across replacement", async (t) => {
  const f = await setup(t);
  const response = fetch(f.url + "/api/query?defer=1");
  const deadline = Date.now() + 2000;
  while (!f.state.pendingQueries.size && Date.now() < deadline) await new Promise((done) => setTimeout(done, 5));
  assert.equal(f.state.pendingQueries.size, 1);
  await f.post("/__control", { action: "switch", version: "L2" });
  await f.post("/__control", { action: "releaseQueries" });
  assert.deepEqual(await (await response).json(), { generation: "L1", value: "L1" });
  assert.equal(f.state.version, "L2");
  assert.equal(f.state.pendingQueries.size, 0);
});

test("oversized indexes fail before reading; control is opt in", async (t) => {
  const f = await setup(t, { control: false });
  await assert.rejects(readVerifiedAsset(f.assetPath("plugins/a.js"), { size: 8 * 1024 * 1024 + 1, sha256: "0".repeat(64) }), /invalid asset index/);
  assert.equal((await f.post("/__control", { action: "switch", version: "L2" })).status, 404);
  assert.equal(f.state.version, "L1");
});
