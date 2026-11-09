# sysevolve public-site extraction plan

**Status:** extraction completed. The subsequent root-domain cleanup supersedes the original `/match/` routing and app-selector deployment steps; see `docs/app-deployment.md`. Production rollout remains separate.

**Goal:** move public website and benchmark ownership to `/home/jiandong/workspace/oslab/sysarmor/sysevolve-project-page`; keep this repository focused on the competition product.

**Architecture:** one sysevolve public brand, with project pages and a public benchmark. The competition frontend and backend remain independently buildable and deployable. Shared presentation packages have one source owner and versioned artifacts for the other repository.

**Tech stack:** existing Astro, React, Vite, pnpm 10.20.0 and Node.js 22; retain the competition Go/PostgreSQL stack.

## Constraints

- Preserve existing design tokens, primitive APIs, theme behavior, translations, component provenance and asset credits.
- Do not copy `.env`, runtime data, private observations, dependencies, generated output or unrelated untracked files.
- Do not move competition authentication, APIs, scenario bundles, migrations or observation integrations.
- Do not change existing deployment identities, persistent volumes or authentication origin as part of source extraction.
- Public navigation: Home, Projects dropdown, Benchmark, About. Project pages: `/sysfield`, `/sysarmor`, `/sysspear`.
- Home: community introduction, recent activities, horizontally scrollable project cards linking to project pages.
- The second-stage event gets a separate page with invitation-only/not-open status; no broken match CTA. GeekGame links to its official external site.
- Keep repository extraction and public-site redesign as separate reviewable changes.
- The destination is outside this session's writable roots; request tool-level escalation when writing there. No write attempt has been made yet.

## Verified dependency boundaries

| Source | Destination / treatment |
| --- | --- |
| `apps/website` | New repository, `apps/website`; then convert to sysevolve |
| `apps/benchmark` | New repository, keep independently buildable during extraction |
| `packages/benchmark` | New repository, schema and view together |
| `tools/benchmark-publisher` | New repository; retains reviewed-public-JSON input contract |
| `packages/ui/site-shell` | New repository; replace hardcoded sysfield navigation during redesign |
| `packages/ui/components`, `packages/ui/design-tokens` | New repository becomes source owner; match consumes fixed artifacts |
| `tests/browser`, `playwright.sites.config.ts` | Public tests move; split authenticated-route assertions out of mixed tests |
| `scripts/preview-sites.mjs` | New repository; remove dependency on match build output |
| Public parts of `scripts/app_services.py` and `tests/python/test_app_services.py` | Split by public/competition responsibilities |
| `deploy/public.compose.yaml`, `deploy/public.env.example`, public nginx configs | New repository, adapt build contexts and names |
| `deploy/images/apps.Dockerfile` | Split public image targets from competition target |
| `deploy/images/web.Dockerfile`, `deploy/nginx.conf` | Original repository becomes match-only |
| `apps/match`, `services/match`, `campaigns`, `integrations` | Original repository |
| Root manifests, lockfile, Makefile, CI, contributor docs | Separate definitions for each repository |

`apps/match/src/index.css` imports shared base tokens and scans `../../../packages/ui/components/src`. A package migration must update the scan path as well as package.json dependencies. The current match image is generated from the merged nginx config through `deploy/render-match-nginx.mjs`; preserve authenticated proxy rules when making match-only nginx canonical.

## Shared-package delivery

Recommended first step: versioned package tarballs generated from the new repository, with recorded source commit and SHA-256, committed as immutable dependency artifacts in the competition repository. Match uses relative `file:` dependencies resolved by its own lockfile. This avoids requiring a package registry before the extraction can work.

Do not use absolute paths, sibling-directory `link:` dependencies, symlinks into the other repository, or duplicate editable component source. Preserve existing package names for the initial extraction to avoid mixing dependency renaming with source relocation. A registry can later replace artifact delivery without changing ownership.

Before artifact generation, inspect each package's CSS imports and declared dependencies, define an explicit package file allowlist, and test installation in a clean directory. New site source changes do not silently alter the competition UI; an artifact update is an explicit reviewed dependency update.

## Execution sequence

### 1. Establish the extraction baseline

- [ ] Record the original commit, tracked-file manifest and clean/untracked state. Leave `.scratchpad/` untouched.
- [ ] Check parent contributor instructions and recheck destination existence before creating it; never overwrite an existing repository.
- [ ] Copy only selected tracked source and required configuration; record provenance and source commit in a migration manifest.
- [ ] Initialize an independent local Git repository without copying `.git` or configuring/pushing a remote.
- [ ] Create public-only root manifests and a new lockfile, retaining the existing package versions.

Acceptance: the destination contains no competition service, credentials or runtime data and can install without the original checkout.

### 2. Make the public extraction independently buildable

- [ ] Move public deployment, preview, publisher and browser test support with their source.
- [ ] Split combined build/deploy scripts and CI; public builds must not read the original `.env` or copy `scripts/observation_export.py`.
- [ ] Preserve existing public pages first, so extraction failures are distinct from design changes.
- [ ] Run `pnpm install --frozen-lockfile`, `pnpm build`, `pnpm check`, `pnpm lint`, `pnpm test:benchmark` and `pnpm test:sites` in the destination.
- [ ] Validate static image configuration separately from actual production deployment.

Acceptance: public pages, themes, translations, visual assets and benchmark behavior work with the original repository unavailable.

### 3. Replace match's shared-source dependencies

- [ ] Produce immutable UI/token package artifacts and record their provenance.
- [ ] Update `apps/match/package.json`, the root lockfile and Tailwind source scanning to use installed packages.
- [ ] Ensure Docker dependency installation includes the artifacts before `pnpm install --frozen-lockfile`.
- [ ] Run match build, lint, type/format checks and `pnpm --filter @sysfield/match test:browser`.

Acceptance: match builds in isolation without access to the new checkout, and retains its primitive APIs and theme.

### 4. Make this repository competition-only

- [ ] Remove extracted source only after public extraction and shared-package consumption pass their acceptance checks.
- [ ] Make `deploy/images/web.Dockerfile` build only match; make match-only routes canonical in `deploy/nginx.conf` and remove the now-redundant config renderer.
- [ ] Preserve API/authentication/observation proxy contracts, streaming behavior, service names and volume mappings.
- [ ] Update Makefile, app-service CLI, CI and workspace definitions; unsupported public-app selections must fail clearly.
- [ ] Split `tests/python/test_app_services.py` and mixed public browser assertions by ownership. Retain competition redirect and missing-asset tests here.
- [ ] Update README, AGENTS, CONTRIBUTING and current architecture/deployment/frontend guides; keep historical records historical.
- [ ] Run `make build`, `make check`, `make test-unit`, `python3 -m pytest tests/python tests/e2e/unit -q`, and match browser tests. Run database verification if any database-facing code changes; skipped tests are not passes.

Acceptance: default competition builds no longer reference Astro/public apps. A clean checkout builds independently; source extraction performs no live instance mutation.

### 5. Apply sysevolve information architecture in the new repository

- [ ] Convert `/` to community introduction, recent activity and project cards.
- [ ] Move existing product content and demos into `/sysfield`; author other project pages only from verified project material.
- [ ] Configure one sysevolve shell with Home, Projects, Benchmark and About; keep existing design tokens and theme controls.
- [ ] Create `/events/agent-stage-2` with invitation-only/not-open messaging and working external GeekGame link.
- [ ] Replace old public match CTAs with event links until the product is ready.
- [ ] Preserve benchmark unpublished-result state and schema/publisher tests.
- [ ] Update English equivalents, old-route redirects, browser assertions and public link resolution together.

Acceptance: all four navigation entries work, project cards open project pages, the activity opens its event page, and mobile/keyboard horizontal navigation works. No fabricated results or unverified product claims.

### 6. Preview and release handoff

- [ ] Start a new-site preview on a distinct available port; verify it before replacing the existing preview.
- [ ] Report tested routes and material verification limits.
- [ ] Configure the actual community origin when provided; no placeholder production domain is deployed.
- [ ] Document public-domain redirects separately from match's same-origin auth/API configuration.
- [ ] Production DNS, remote repository creation and production rollout are separate actions from this local extraction.

## Completion evidence

- Destination created at `/home/jiandong/workspace/oslab/sysarmor/sysevolve-project-page`, with an independent local Git repository and extraction manifest; no remote configured.
- Website, benchmark, shared presentation source, publisher, public deployment and tests moved. Original workspace now includes only `apps/match`.
- Match consumes reproducible UI/token tarballs with SHA-256 and per-file hashes; no sibling source dependency.
- Existing authenticated nginx proxy suffix preserved; static entry is now match-only. Route contract tests cover legacy entry query preservation and missing assets.
- New public site build, typecheck and lint passed; benchmark schema/publisher tests: 4 passed; browser tests: 33 passed.
- Match browser tests: 290 passed. Original `make build`, `make check`, `make test-unit` passed. Python layers: 596 passed, 3 skipped (not counted as verification).
- Preview: `http://localhost:4323/`, served from the destination. Desktop and mobile appearance inspected.
- No database schema changes, production instance changes, DNS changes, remote repository creation or real infrastructure E2E execution. `.scratchpad/` left untouched.
- sysspear has a factual community-project page; detailed capabilities were not invented without source material.

The original checkboxes above preserve the initial execution checklist. This completion record describes actual verification; production ingress/domain configuration requires the eventual public origin and a separate rollout.


## Follow-on root-domain cleanup (2026-11-09)

The user explicitly removed the compatibility requirement. Competition UI now lives at `/`, with `/admin`, `/campaigns`, and `/auth/continue` rendered directly; `/match` has no route or redirect. Removed app selection CLI, duplicate Web Dockerfile and Compose overlay. `SYSFIELD_AUTH_ORIGIN` is required by both authentication modes and the gateway, supplies the OIDC callback, Grafana root and default health target. Web binds loopback by default; `deploy/nginx/competition.conf.example` documents outer TLS termination. Shared validation rejects non-origin URLs; Grafana cookie security uses configured origin rather than forwarded client headers.

Current documentation is `docs/app-deployment.md`; the earlier extraction checklist remains historical. Root-domain browser regression: 290 passed. Build, static checks, Go unit and focused origin/Grafana tests passed. No live deployment, DNS change or real infrastructure E2E was performed.

## Follow-on local UI ownership

The user chose independent UI ownership for the competition frontend. The 25 used primitives (including transitive dependencies) now live in `apps/match/src/components/ui`; the existing base theme lives in `apps/match/src/styles/tokens.css`. Imports use `@/components/ui/*`. Removed `vendor/sysevolve-ui`, its package dependencies, Docker copy and artifact validation. Unused breadcrumb and public-site theme tokens were not imported. The empty root `tools/` directory was removed; the documentation scanner no longer requires it. The public repository remains unchanged.

Other directory cleanup was assessed only: historical documents remain at their current indexed paths, and user scratch files/runtime state were not deleted.
