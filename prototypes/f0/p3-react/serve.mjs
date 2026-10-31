import { createServer } from "node:http";
import { readFile } from "node:fs/promises";
import { extname, join, normalize } from "node:path";

const root = process.cwd();
const hostDist = join(root, "host/dist");
const pluginFiles = {
  "plugin-a": join(root, "plugin-a/dist/plugin-a.js"),
  "plugin-b": join(root, "plugin-b/dist/plugin-b.js"),
  "plugin-mismatch": join(root, "plugin-mismatch/dist/plugin-mismatch.js"),
  "plugin-future": join(root, "plugin-future/dist/plugin-future.js")
};
const types = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".json": "application/json; charset=utf-8",
  ".map": "application/json; charset=utf-8"
};
const port = Number(process.argv[2] || 4173);

createServer(async (req, res) => {
  const url = new URL(req.url || "/", "http://127.0.0.1");
  try {
    if (url.pathname === "/plugins/plugin-tampered.js") {
      // Served bytes differ from the digest recorded in the manifest.
      const original = await readFile(pluginFiles["plugin-a"], "utf8");
      res.writeHead(200, { "content-type": types[".js"] });
      res.end(original + "\n// tampered payload\n");
      return;
    }
    let file = null;
    if (url.pathname.startsWith("/plugins/")) {
      const name = url.pathname.slice("/plugins/".length).replace(/\.js$/, "");
      file = pluginFiles[name] || null;
    } else {
      const rel = url.pathname === "/" ? "/index.html" : url.pathname;
      const candidate = join(hostDist, normalize(rel));
      if (candidate.startsWith(hostDist)) file = candidate;
    }
    if (!file) {
      res.writeHead(404);
      res.end("not found");
      return;
    }
    const data = await readFile(file);
    res.writeHead(200, { "content-type": types[extname(file)] || "application/octet-stream" });
    res.end(data);
  } catch {
    res.writeHead(404);
    res.end("not found");
  }
}).listen(port, "127.0.0.1", () => {
  console.log("serving on http://127.0.0.1:" + port);
});
