import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { build } from "vite";

const here = path.dirname(fileURLToPath(import.meta.url));
const webRoot = path.resolve(here, "..");
const fixtureRoot = path.resolve(webRoot, "scripts/fixtures/publish-preview");
const outDir = path.join(os.homedir(), ".cache/diffotter-work/publish-preview-fixture");

await build({
  root: fixtureRoot,
  configFile: false,
  base: "./",
  publicDir: path.resolve(webRoot, "public"),
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      "@": path.resolve(webRoot, "src"),
    },
  },
  build: {
    outDir,
    emptyOutDir: true,
    rollupOptions: {
      input: path.resolve(fixtureRoot, "index.html"),
    },
  },
});

console.log(`publish preview fixture built: ${outDir}`);
