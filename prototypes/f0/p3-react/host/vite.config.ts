import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import { artifactGraph } from "../artifact-graph.mjs";

// The host app treats the shared modules as external and resolves them through
// the import map in index.html, so it never bundles a second React copy.
export default defineConfig({
  plugins: [react(), artifactGraph(process.cwd())],
  build: {
    outDir: "dist",
    emptyOutDir: false,
    rollupOptions: {
      external: ["react", "react/jsx-runtime", "react/jsx-dev-runtime", "react-dom", "react-dom/client", "@fons/web"],
      output: {
        entryFileNames: "assets/[name]-[hash].js",
        chunkFileNames: "assets/[name]-[hash].js",
        assetFileNames: "assets/[name]-[hash][extname]"
      }
    }
  }
});
