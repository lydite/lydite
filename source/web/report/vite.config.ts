import react from "@vitejs/plugin-react";
import { defineConfig } from "vite";
import { viteSingleFile } from "vite-plugin-singlefile";

// The build is one self-contained index.html: the script, the stylesheet and every font are
// inlined, so the page opens offline from a file and the Go binary embeds a single asset.
export default defineConfig({
  plugins: [react(), viteSingleFile()],
  build: { assetsInlineLimit: Number.MAX_SAFE_INTEGER },
});
