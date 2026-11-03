import { defineConfig } from "@playwright/test";
export default defineConfig({
  testDir: "../../tests/browser",
  use: { baseURL: "http://127.0.0.1:4188" },
  webServer: {
    command: "node ../../scripts/preview-sites.mjs",
    url: "http://127.0.0.1:4188",
    reuseExistingServer: false,
  },
  timeout: 20000,
});
