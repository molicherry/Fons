import { defineConfig } from "vite";
import { artifactGraph } from "../artifact-graph.mjs";

// The shared bundle carries React's CommonJS build into the browser, so the
// Node-only environment probe has to be resolved at build time.
export default defineConfig({
  plugins: [artifactGraph(process.cwd())],
  define: {
    "process.env.NODE_ENV": JSON.stringify("production")
  },
  build: {
    outDir: "dist/shared",
    emptyOutDir: true,
    lib: {
      entry: {
        "react": "src/shared/react.ts",
        "jsx-runtime": "src/shared/jsx-runtime.ts",
        "jsx-dev-runtime": "src/shared/jsx-dev-runtime.ts",
        "react-dom": "src/shared/react-dom.ts",
        "react-dom-client": "src/shared/react-dom-client.ts",
        "web-sdk": "src/shared/web-sdk.ts"
      },
      formats: ["es"]
    },
    rollupOptions: {
      output: {
        entryFileNames: "[name].js",
        chunkFileNames: "chunks/[name]-[hash].js"
      }
    }
  }
});
