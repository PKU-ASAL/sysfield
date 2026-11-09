FROM node:22-alpine AS build
WORKDIR /repo
RUN corepack enable && corepack prepare pnpm@10.20.0 --activate
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY apps/ ./apps/
COPY scripts/observation_export.py ./scripts/observation_export.py
RUN pnpm install --frozen-lockfile \
 && pnpm --filter @sysfield/match build

FROM nginx:alpine
COPY --from=build /repo/apps/match/dist /usr/share/nginx/html
# Build artifacts may retain restrictive source permissions when copied by Vite.
RUN find /usr/share/nginx/html -type d -exec chmod 755 {} + \
 && find /usr/share/nginx/html -type f -exec chmod 644 {} +
COPY deploy/nginx.conf /etc/nginx/conf.d/default.conf
