# Local UI preview

This server provides sample responses for the existing React app. It binds only
to `127.0.0.1`, uses no real credentials, and does not replace the production API.

Start it alongside Vite:

```sh
node web/demo/server.mjs
npm --prefix web run dev -- --config vite.demo.config.ts --host 127.0.0.1 --port 5182
```

Open one of these routes:

- `http://127.0.0.1:5182/demo/admin`
- `http://127.0.0.1:5182/demo/red`
- `http://127.0.0.1:5182/demo/blue`
