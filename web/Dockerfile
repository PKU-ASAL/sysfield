# ---- build stage：node 构建 Vite + React + Tailwind 前端 ----
FROM node:22-alpine AS build
WORKDIR /app

# 先拷依赖清单，缓存 npm 层；npm ci 用锁文件保证可复现。
COPY web/package.json web/package-lock.json ./
RUN npm ci

COPY web/ ./
# Embed the canonical CLI in the UI download; no second maintained copy.
COPY scripts/observation_export.py /scripts/observation_export.py
RUN npm run build

# ---- runtime stage：nginx 托管 dist + 反代 /v1 到 cyberfieldd ----
FROM nginx:alpine
COPY --from=build /app/dist /usr/share/nginx/html
COPY web/nginx.conf /etc/nginx/conf.d/default.conf
