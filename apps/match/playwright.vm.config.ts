// Operator test configuration: reuse the already-built artifact, isolated port.
import { defineConfig } from "@playwright/test";
export default defineConfig({
  testDir: "./tests",
  timeout: 20000,
  workers: 2,
  use: { baseURL: "http://127.0.0.1:39891", headless: true },
  webServer: {
    command:
      "node node_modules/vite/bin/vite.js preview --host 127.0.0.1 --port 39891 --strictPort",
    url: "http://127.0.0.1:39891",
    reuseExistingServer: false,
    timeout: 30000,
  },
});
