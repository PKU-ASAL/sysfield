# Public portal implementation plan

Goal: replace the root redirect with a compact competition portal and five public subpages.

Architecture: existing React/Vite and shadcn Base UI; public layout in app, page components in features/portal. Keep authenticated campaign and administrator routes intact. Use preset b1D4twlE's decoded visual direction (Mira, neutral/red, Geist, small radius) without replacing primitive APIs or migrating the application to Next.js.

- [x] Add browser tests for public navigation, anonymous access, and authenticated active/empty/error campaign states; demonstrate the missing root page.
- [x] Add portal shell and scoped light tokens (ivory, #8c0000), preserving console themes.
- [x] Implement home, competitions, product, evaluation, contribution and about pages. Competition reads use the existing session-bound endpoint and useResource identity boundary. Never publish private competition data anonymously; anonymous users receive a login prompt.
- [x] Reuse the established topology as a self-contained, lazy-loaded illustration with reduced-motion support and clear demonstration labeling.
- [x] Run focused Playwright tests, frontend build/lint/format, related authentication/navigation tests, and inspect desktop/mobile screenshots.

Public paths: /, /competitions, /product, /evaluation, /contribute, /about. Existing /campaigns/*, /auth/continue and /admin/* remain unchanged. No backend contracts change. Evaluation and contribution pages document current capabilities and participation, not fabricated benchmark results or unsupported submission flows.

Validation: frontend build, ESLint and changed-file Prettier passed. 35 portal/auth/navigation tests passed. Screenshots inspected at desktop and mobile; no horizontal overflow at 320/390/768/1024/1440px. The initial pre-implementation test attempt could not start its sandboxed web server; subsequent tests ran outside the sandbox. No backend or real-runtime E2E tests were needed for this frontend-only change. Online reference fetches were unavailable due DNS restrictions; preset decoded locally, existing Base UI primitives preserved.
