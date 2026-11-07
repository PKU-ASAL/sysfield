# Independent application deployment implementation plan

Goal: independently build and run website, benchmark and match, with both domain and path routing.
Architecture: static applications use a separate Compose project without match configuration; match reuses the existing instance and Compose services with a web-image override. Public links are build-time configuration; application paths remain stable.

## Constraints

- Preserve existing merged web deployment and cookie/CSRF contracts.
- No cross-application source imports; reuse presentation packages.
- Explicit app selection, bounded process cleanup, no production instance mutations during tests.
- Keep /benchmark/, /en/benchmark/ and /match/ in both routing modes.

## Tasks

- [x] Add failing tests in tests/python/test_app_services.py for app selection, static Compose independence, match override and lifecycle commands; add public-link tests in packages/ui/site-shell/src/links.test.mjs.
- [x] Implement scripts/app_services.py and Makefile development/build/deploy/status/logs/stop entry points. Reuse scripts/compose.py and scripts/instance.py for match, with an explicit override file.
- [x] Add per-app build stages, static Compose services and match web override. Derive match API proxy rules from deploy/nginx.conf so there is one canonical route table. Supply same-domain ingress examples including all match endpoint families.
- [x] Centralize public-link resolution in the shared site shell; pass build-time public origins from each app. Add a production shell to benchmark, namespaced assets, language and theme support.
- [x] Run focused tests, builds, type checks, lint and existing route contracts. Verify production artifacts and record any Docker or browser environment limits.
- [x] Update current contributor, architecture and deployment docs and review the complete diff.

Verification commands: python3 -m pytest tests/python/test_app_services.py tests/python/test_web_proxy_routes.py -q; node --test packages/ui/site-shell/src/links.test.mjs; pnpm build; pnpm check; pnpm lint; pnpm test:sites; pnpm check:docs. Docker checks use isolated static-only projects when available; full match deployment is not executed against an unidentified host.

## Verification evidence

- Three Docker image targets built with Node 22 and pnpm 10.20.0.
- Actual nginx containers verified standalone roots, namespaced assets, 404s, domain routing and path routing on a disposable network; all test containers removed.
- `make dev` exercised all three applications with temporary ports and verified Ctrl+C released every port.
- `make build-apps` built all selected frontends; repository frontend lint and type checks passed.
- Python suites: 575 passed, 3 skipped. Focused selector/proxy tests: 19 passed after review corrections.
- Existing public browser suite: 36 passed; standalone benchmark browser tests: 2 passed.
- Match Compose overlay checked without starting the stack. Real authentication, resource execution and cross-server TLS/DNS were not exercised.
