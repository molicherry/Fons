import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { existsSync, mkdirSync, readFileSync, readdirSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";

const projects = ["plugin-a", "plugin-b", "plugin-mismatch", "plugin-future"];
const viteBin = resolve("node_modules/vite/bin/vite.js");
for (const project of projects) {
  execFileSync(process.execPath, [viteBin, "build"], { cwd: project, stdio: "inherit" });
}
const sha256 = (bytes) => createHash("sha256").update(bytes).digest("hex");
const files = {};
const contents = new Map();
const graph = [];
function collect(directory, prefix) {
  for (const entry of readdirSync(directory, { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name))) {
    const source = join(directory, entry.name);
    const path = prefix + entry.name;
    if (entry.isDirectory()) collect(source, path + "/");
    else if (entry.isFile()) {
      const bytes = readFileSync(source);
      if (bytes.length > 8 * 1024 * 1024) throw new Error("asset exceeds 8 MiB: " + path);
      files[path] = { size: bytes.length, sha256: sha256(bytes) };
      contents.set(path, bytes);
      if (entry.name === "artifact-graph.json") {
        const base = prefix;
        for (const chunk of JSON.parse(bytes)) {
          graph.push({ ...chunk, path: base + chunk.file, base });
        }
      }
    } else throw new Error("unsupported artifact entry: " + source);
  }
}
collect("host/dist", "");
for (const project of projects) collect(project + "/dist", "plugins/" + project + "/");
for (const entry of graph) {
  for (const field of ["imports", "dynamicImports"]) entry[field] = entry[field].map((name) => contents.has(entry.base + name) ? entry.base + name : name);
}
if ([...contents.values()].reduce((sum, bytes) => sum + bytes.length, 0) > 64 * 1024 * 1024) throw new Error("artifact exceeds 64 MiB");
const orderedFiles = Object.fromEntries(Object.entries(files).sort(([a], [b]) => a.localeCompare(b)));
const release = sha256(Buffer.from(JSON.stringify(orderedFiles)));
const versions = {
  react: JSON.parse(readFileSync("host/node_modules/react/package.json")).version,
  react_dom: JSON.parse(readFileSync("host/node_modules/react-dom/package.json")).version,
  web_sdk: "0.1.0"
};
const shared = {
  react: "shared/react.js", "react/jsx-runtime": "shared/jsx-runtime.js", "react/jsx-dev-runtime": "shared/jsx-dev-runtime.js",
  "react-dom": "shared/react-dom.js", "react-dom/client": "shared/react-dom-client.js", "@fons/web": "shared/web-sdk.js"
};
const plugins = projects.map((id) => ({ ...JSON.parse(readFileSync(id + "/manifest.json", "utf8")), entry: "plugins/" + id + "/" + id + ".js" }));
plugins.push({ id: "plugin-missing", entry: "plugins/plugin-missing.js" });
const index = { schema: 1, release, files: orderedFiles, graph, shared_runtime: { versions, imports: shared }, plugins };
const artifactRoot = resolve("artifacts");
const target = join(artifactRoot, release);
mkdirSync(artifactRoot, { recursive: true });
if (existsSync(target)) {
  for (const [path, expected] of Object.entries(orderedFiles)) {
    const actual = readFileSync(join(target, "content", path));
    if (actual.length !== expected.size || sha256(actual) !== expected.sha256) throw new Error("existing immutable release is corrupt: " + path);
  }
} else {
  const staging = join(artifactRoot, ".staging-" + process.pid);
  rmSync(staging, { recursive: true, force: true });
  for (const [path, bytes] of contents) {
    const dest = join(staging, "content", path);
    mkdirSync(resolve(dest, ".."), { recursive: true });
    writeFileSync(dest, bytes);
  }
  writeFileSync(join(staging, "index.json"), JSON.stringify(index, null, 2) + "\n");
  renameSync(staging, target);
}
writeFileSync(join(artifactRoot, "index.json"), JSON.stringify(index, null, 2) + "\n");
console.log("published immutable release=" + release + " files=" + Object.keys(files).length + " modules=" + graph.length);
