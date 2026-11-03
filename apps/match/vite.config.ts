import { fileURLToPath, URL } from "node:url";
import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";

// 开发期：Vite dev server 把 /v1 与 /health 反代到本机 cyberfieldd（39880），
// 与生产环境 nginx 反代行为一致，前端代码里只用根相对路径，无 CORS。
//
// 观测实时流是唯一例外：生产 nginx 把它交给能力网关（cyberfield-gateway:39882），
// 由网关做归属校验并反代 Loki。开发期必须走同一个上游，否则这条路径在本地要么
// 404（cyberfieldd 没有该路由），要么绕过网关的鉴权，测出来的行为和线上不一致。
// 具体规则要排在 /v1 前缀之前，否则会被前缀规则吃掉。
// 两份路由表的一致性由 tests/python/test_web_proxy_routes.py 守着。
export default defineConfig({
  base: "/match/",
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: {
      "@": fileURLToPath(new URL("./src", import.meta.url)),
    },
  },
  server: {
    proxy: {
      "^/v1/assignments/[^/]+/observations/export(\\?|$)":
        "http://localhost:39882",
      "^/v1/assignments/[^/]+/observations/stream(\\?|$)":
        "http://localhost:39882",
      "/v1": "http://localhost:39880",
      "/grafana/": "http://localhost:33000",
      "/health": "http://localhost:39880",
      "^/auth/(oauth/(login|callback|join)|local/(login|register|password)|team/(join|logout)|session|select|logout)(\\?|$)":
        "http://localhost:39880",
    },
  },
});
