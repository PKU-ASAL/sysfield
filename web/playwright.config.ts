import { defineConfig } from "@playwright/test";
export default defineConfig({
  testDir: "./tests",
  timeout: 20000,
  fullyParallel: true,
  use: {
    baseURL: "http://127.0.0.1:4179",
    headless: true,
    screenshot: "only-on-failure",
  },
  webServer: {
    command:
      "npm run build && npm run preview -- --host 127.0.0.1 --port 4179 --strictPort",
    url: "http://127.0.0.1:4179",
    reuseExistingServer: false,
    timeout: 120000,
  },
});
