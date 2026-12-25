import path from "node:path";
import tailwindcss from "@tailwindcss/vite";
import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      "@": path.resolve(__dirname, "./src"),
    },
  },
  server: {
    port: 5173,
    proxy: {
      "/v1": {
        target: "http://127.0.0.1:8080",
        changeOrigin: true,
      },
    },
  },
  build: {
    outDir: "dist",
    emptyOutDir: true,
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (!id.includes("node_modules")) return undefined;
          if (id.includes("/react/") || id.includes("/react-dom/") || id.includes("/scheduler/")) return "react";
          if (
            id.includes("/@radix-ui/") ||
            id.includes("/react-remove-scroll") ||
            id.includes("/aria-hidden") ||
            id.includes("/use-callback-ref") ||
            id.includes("/use-sidecar") ||
            id.includes("/get-nonce")
          ) {
            return "radix";
          }
          if (id.includes("/lucide-react/")) return "icons";
          return undefined;
        },
      },
    },
  },
});
