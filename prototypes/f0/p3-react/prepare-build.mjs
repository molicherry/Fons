import { rmSync } from "node:fs";
for (const project of ["host", "plugin-a", "plugin-b", "plugin-mismatch", "plugin-future"]) {
  rmSync(project + "/dist", { recursive: true, force: true });
}
