import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { resolve } from "node:path";

const plugins = ["plugin-a", "plugin-b", "plugin-mismatch", "plugin-future"];
const viteBin = resolve(process.cwd(), "node_modules/vite/bin/vite.js");
for (const plugin of plugins) {
  execFileSync(process.execPath, [viteBin, "build"], { cwd: plugin, stdio: "inherit" });
}

// The host verifies plugin bytes against this manifest before executing them.
// plugin-tampered.js is listed with a deliberately wrong digest so the host
// must reject it even though the entry exists.
const outDir = resolve(process.cwd(), "host/dist");
mkdirSync(outDir, { recursive: true });
const integrity = {};
for (const plugin of plugins) {
  const file = resolve(process.cwd(), plugin, "dist", plugin + ".js");
  integrity[plugin + ".js"] = "sha256-" + createHash("sha256").update(readFileSync(file)).digest("hex");
}
integrity["plugin-tampered.js"] = "sha256-" + "0".repeat(64);

// Shared runtime entries are served through the import map, so their bytes must
// be covered by the same manifest as the plugins.
for (const name of ["react", "jsx-runtime", "react-dom", "react-dom-client", "web-sdk"]) {
  const file = resolve(process.cwd(), "host", "dist", "shared", name + ".js");
  integrity["shared/" + name + ".js"] = "sha256-" + createHash("sha256").update(readFileSync(file)).digest("hex");
}
writeFileSync(resolve(outDir, "plugins-integrity.json"), JSON.stringify(integrity, null, 2) + "\n");
