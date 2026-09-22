import { fileURLToPath, URL } from "node:url";
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

// 开发期：Vite dev server 把 /v1 与 /health 反代到本机 cyberfieldd（39880），
// 与生产环境 nginx 反代行为一致，前端代码里只用根相对路径，无 CORS。
export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      "@": fileURLToPath(new URL("./src", import.meta.url)),
    },
  },
  server: {
    proxy: {
      "/v1": "http://localhost:39880",
      "/health": "http://localhost:39880",
      "^/auth/(oauth/(login|callback|join)|local/(login|password)|team/(join|logout)|session|select|logout)(\\?|$)":
        "http://localhost:39880",
    },
  },
});
