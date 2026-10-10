# Platform feature boundaries

Move platform overview and administrator management out of `web/src/app/AdminApp.tsx` into `web/src/features/platform/overview-page.tsx` and `admin-management-page.tsx`. The app retains authentication entry, navigation, layout, and route composition. Preserve API paths, permission behavior, labels, refresh, pending state, and error handling. Remove imports and unused chart declarations made obsolete by the extraction.

Steps:
1. Add browser characterization tests for administrator invite/revoke, failed mutations, and local-mode restriction; run alongside existing platform navigation and resource tests before refactoring.
2. Add an architectural regression check that the admin app shell neither accesses platform API routes nor writes through `adminApi`; demonstrate it fails on the current inline business implementation. Feature modules must not import the app layer.
3. Extract and format the two feature pages, using direct imports and existing UI primitives. Do not change environment pages or shared hooks.
4. Run architectural and browser checks, TypeScript/Vite production build, and diff checks. Commit independently from the resource inventory fix.

This is a behavior-preserving refactor; it introduces no dependencies, backend changes, or API changes. Broad splitting of unrelated `pages.tsx` files is deferred to their own feature work.

Validation completed:
- Before extraction: architectural check failed on five platform-operation references in AdminApp; the other existing platform/resource checks passed.
- Administrator invite/revoke, failed invite retry, and local-mode characterization tests passed against the original implementation.
- After extraction: all 31 selected architecture, administrator management, platform navigation, resource, browser-history, and authentication checks passed.
- Production TypeScript/Vite build and `git diff --check` passed.
- This branch starts independently from main and does not include the inventory fix; the complete combined browser suite is validated on the integration branch.
