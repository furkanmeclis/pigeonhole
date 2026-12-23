import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import { assertDemoAllowed } from "./demo-guard.ts";

// Demo (screenshot) builds only in `tauri build --debug`; see demo-guard.ts.
assertDemoAllowed(process.env);

// Tauri expects a fixed dev port (devUrl in src-tauri/tauri.conf.json); the sidecar's
// control API allowlists the http://localhost:1420 origin for dev builds.
export default defineConfig({
  plugins: [react()],
  clearScreen: false,
  server: {
    port: 1420,
    strictPort: true,
    host: "localhost",
    watch: { ignored: ["**/src-tauri/**"] },
  },
  build: {
    target: "safari16",
    outDir: "dist",
    rolldownOptions: {
      // Two pages: the main window and the menu-bar popover (window "tray").
      input: { main: "index.html", tray: "tray.html" },
      output: {
        // Vendor code in its own chunks: it changes less often than the app and keeps the
        // entry chunk small.
        codeSplitting: {
          groups: [
            { name: "react", test: /node_modules[\\/](react|react-dom|scheduler)[\\/]/ },
          ],
        },
      },
    },
  },
});
