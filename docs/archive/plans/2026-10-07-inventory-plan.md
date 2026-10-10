# Environment resource inventory repair

The environment detail page currently never renders the existing inventory component. Restore the opt-in admin inventory after the assignment has loaded and its campaign ownership has been verified. Keep the existing disabled-endpoint (404), empty inventory, and unavailable-inventory behavior.

Implementation:
1. Reproduce the two existing failures in `web/tests/vm-inventory.spec.ts` before editing application code.
2. Add regression coverage for an empty inventory, a different campaign's assignment, and client-side assignment navigation with a delayed old response. Reject inventory responses whose assignment ID does not match the request.
3. Mount `EnvironmentInventory` inside the verified environment detail branch, alongside resource usage for open environments. Reuse its existing UI and the identity-aware `useResource` lifecycle.
4. Run the focused browser tests, the complete browser suite, and the production TypeScript/Vite build. Commit this fix separately from frontend feature-boundary refactoring.

No API, database, dependencies, or shared hook behavior changes are required. Tests use mocked API responses but exercise the real page and browser navigation.

Validation completed:
- Before implementation: the original inventory suite reproduced 2 failures / 1 pass. With new regressions, 5 failed / 2 passed because inventory was never requested or rendered.
- After implementation: all 7 inventory tests passed; all 75 browser tests passed. Browser runs include a successful production TypeScript/Vite build.
- `git diff --check` passed. Existing local UI components were reused; the shadcn documentation CLI could not reach the external registry in this environment.
