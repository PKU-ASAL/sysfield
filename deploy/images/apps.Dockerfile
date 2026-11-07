FROM node:22-alpine AS dependencies
WORKDIR /repo
ENV ASTRO_TELEMETRY_DISABLED=1
RUN corepack enable && corepack prepare pnpm@10.20.0 --activate
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY apps/ ./apps/
COPY packages/ ./packages/
COPY scripts/observation_export.py ./scripts/observation_export.py
RUN pnpm install --frozen-lockfile
ARG PUBLIC_WEBSITE_ORIGIN=""
ARG PUBLIC_BENCHMARK_ORIGIN=""
ARG PUBLIC_MATCH_ORIGIN=""
ENV PUBLIC_WEBSITE_ORIGIN=$PUBLIC_WEBSITE_ORIGIN PUBLIC_BENCHMARK_ORIGIN=$PUBLIC_BENCHMARK_ORIGIN PUBLIC_MATCH_ORIGIN=$PUBLIC_MATCH_ORIGIN

FROM dependencies AS website-build
RUN pnpm --filter @sysfield/website build
FROM dependencies AS benchmark-build
RUN pnpm --filter @sysfield/benchmark build
FROM dependencies AS match-build
RUN pnpm --filter @sysfield/match build
# Generate the match-only config from the canonical merged proxy configuration.
COPY deploy/nginx.conf deploy/nginx.conf
COPY deploy/render-match-nginx.mjs deploy/render-match-nginx.mjs
RUN node deploy/render-match-nginx.mjs > /repo/match.conf

FROM nginx:alpine AS website
COPY --from=website-build /repo/apps/website/dist /usr/share/nginx/html
COPY deploy/nginx/website.conf /etc/nginx/conf.d/default.conf
RUN find /usr/share/nginx/html -type d -exec chmod 755 {} + && find /usr/share/nginx/html -type f -exec chmod 644 {} +

FROM nginx:alpine AS benchmark
COPY --from=benchmark-build /repo/apps/benchmark/dist /usr/share/nginx/html
COPY deploy/nginx/benchmark.conf /etc/nginx/conf.d/default.conf
RUN find /usr/share/nginx/html -type d -exec chmod 755 {} + && find /usr/share/nginx/html -type f -exec chmod 644 {} +

FROM nginx:alpine AS match
COPY --from=match-build /repo/apps/match/dist /usr/share/nginx/html/match
COPY --from=match-build /repo/match.conf /etc/nginx/conf.d/default.conf
RUN find /usr/share/nginx/html -type d -exec chmod 755 {} + && find /usr/share/nginx/html -type f -exec chmod 644 {} +
