import { defineConfig } from "@playwright/test";
export default defineConfig({
  testDir: "./tests/browser",
  projects: [
    {
      name: "website",
      testIgnore: "**/benchmark-standalone.spec.ts",
      use: { baseURL: "http://127.0.0.1:4188" },
    },
    {
      name: "standalone-benchmark",
      testMatch: "**/benchmark-standalone.spec.ts",
      use: { baseURL: "http://127.0.0.1:4189" },
    },
  ],
  webServer: [
    {
      command: "node scripts/preview-sites.mjs",
      url: "http://127.0.0.1:4188",
      reuseExistingServer: false,
    },
    {
      command: "node scripts/preview-sites.mjs",
      env: {
        SYSFIELD_PREVIEW_BENCHMARK: "standalone",
        SYSFIELD_PREVIEW_PORT: "4189",
      },
      url: "http://127.0.0.1:4189/benchmark/",
      reuseExistingServer: false,
    },
  ],
  timeout: 20000,
});
