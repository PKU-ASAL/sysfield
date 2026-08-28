# CyberField Web Console

The console is a React shell with an isolated Phaser topology scene. React owns
authentication, forms, lifecycle commands, and accessible details. Phaser only
renders public room projections and reports node-selection intents.

```bash
npm ci
npm test
npm run dev
```

Development requests under `/v1` proxy to `http://127.0.0.1:9880`. Production
uses the Compose Nginx service so API and SSE traffic remain same-origin.
