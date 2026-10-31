import { execFileSync } from "node:child_process";
import { resolve } from "node:path";

const viteBin = resolve(process.cwd(), "node_modules/vite/bin/vite.js");
for (const plugin of ["plugin-a", "plugin-b", "plugin-mismatch", "plugin-future"]) {
  execFileSync(process.execPath, [viteBin, "build"], { cwd: plugin, stdio: "inherit" });
}
