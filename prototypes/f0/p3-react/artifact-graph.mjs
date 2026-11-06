import { relative } from "node:path";

// Rollup supplies resolved imports, emitted chunks and original module IDs.
// Keep these build facts instead of attempting to infer an ESM graph with regex.
export function artifactGraph(projectRoot) {
  return {
    name: "f0-artifact-graph",
    generateBundle(_options, bundle) {
      const graph = Object.values(bundle).filter((item) => item.type === "chunk").map((chunk) => ({
        file: chunk.fileName,
        entry: chunk.isEntry,
        imports: chunk.imports,
        dynamicImports: chunk.dynamicImports,
        modules: Object.keys(chunk.modules).map((id) => id.startsWith("\0") ? id : relative(projectRoot, id).replaceAll("\\", "/")),
        exports: chunk.exports
      }));
      this.emitFile({ type: "asset", fileName: "artifact-graph.json", source: JSON.stringify(graph, null, 2) + "\n" });
    }
  };
}
