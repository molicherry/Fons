import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";

// Every shared dependency stays external: the browser resolves it through the
// host import map so both plugins reuse one React instance.
export default defineConfig({
  plugins: [react()],
  build: {
    outDir: "dist",
    emptyOutDir: true,
    lib: {
      entry: "src/index.tsx",
      formats: ["es"],
      fileName: () => "plugin-mismatch.js"
    },
    rollupOptions: {
      external: ["react", "react/jsx-runtime", "react-dom", "react-dom/client", "@fons/web"]
    }
  }
});
