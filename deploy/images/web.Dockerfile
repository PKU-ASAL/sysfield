FROM node:22-alpine AS build
WORKDIR /repo
RUN corepack enable && corepack prepare pnpm@10.20.0 --activate
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY apps/ ./apps/
COPY packages/ ./packages/
COPY scripts/observation_export.py ./scripts/observation_export.py
RUN pnpm install --frozen-lockfile && pnpm build

FROM nginx:alpine
COPY --from=build /repo/apps/website/dist /usr/share/nginx/html
COPY --from=build /repo/apps/match/dist /usr/share/nginx/html/match
COPY --from=build /repo/apps/benchmark/dist /usr/share/nginx/html/benchmark
COPY deploy/nginx.conf /etc/nginx/conf.d/default.conf
