import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import { artifactGraph } from "../artifact-graph.mjs";

export default defineConfig({
  plugins: [react(), artifactGraph(process.cwd())],
  build: {
    outDir: "dist",
    emptyOutDir: true,
    lib: {
      entry: "src/index.tsx",
      formats: ["es"],
      fileName: () => "plugin-future.js"
    },
    rollupOptions: {
      external: ["react", "react/jsx-runtime", "react/jsx-dev-runtime", "react-dom", "react-dom/client", "@fons/web"]
    }
  }
});
