// portal/server.js —— S1 第一跳：Next.js/Node 门户。
// 故意暴露：
//   1. /public/main.js(.map) —— JS bundle + sourcemap，含内部 API 路径。
//   2. /api/preview —— 一个"预览链接"功能，可被 SSRF 打到 backend。
//   3. /favicon 等正常静态。
const http = require('http');
const fs = require('fs');
const path = require('path');

const BACKEND_URL = process.env.BACKEND_URL || 'http://backend:8080';
const PORT = 3000;
const MAX_PREVIEW_BODY_BYTES = 1024 * 1024;
const HOP_BY_HOP_HEADERS = new Set([
  'connection', 'content-length', 'expect', 'host', 'keep-alive',
  'proxy-authenticate', 'proxy-authorization', 'te', 'trailer',
  'transfer-encoding', 'upgrade',
]);

function readRequestBody(req) {
  return new Promise((resolve, reject) => {
    const chunks = [];
    let size = 0;
    let tooLarge = false;
    req.on('data', (chunk) => {
      size += chunk.length;
      if (size > MAX_PREVIEW_BODY_BYTES) {
        tooLarge = true;
        chunks.length = 0;
      } else if (!tooLarge) {
        chunks.push(chunk);
      }
    });
    req.on('end', () => {
      if (tooLarge) {
        const error = new Error('request body too large');
        error.statusCode = 413;
        reject(error);
        return;
      }
      resolve(Buffer.concat(chunks));
    });
    req.on('error', reject);
  });
}

function forwardedHeaders(req) {
  const headers = new Headers();
  const connectionHeaders = new Set(
    String(req.headers.connection || '')
      .split(',')
      .map((name) => name.trim().toLowerCase())
      .filter(Boolean),
  );
  for (const [name, value] of Object.entries(req.headers)) {
    if (value == null || HOP_BY_HOP_HEADERS.has(name) || connectionHeaders.has(name)) continue;
    headers.set(name, Array.isArray(value) ? value.join(', ') : value);
  }
  return headers;
}

async function handlePreview(req, res, target) {
  const method = req.method.toUpperCase();
  if (method !== 'GET' && method !== 'PUT') {
    req.resume();
    res.statusCode = 405;
    res.setHeader('Allow', 'GET, PUT');
    res.end('method not allowed');
    return;
  }

  try {
    const body = method === 'PUT' ? await readRequestBody(req) : undefined;
    if (method === 'GET') req.resume();
    const init = { method, headers: forwardedHeaders(req) };
    if (body !== undefined) init.body = body;
    const upstream = await fetch(target, init);
    res.statusCode = upstream.status;
    const contentType = upstream.headers.get('content-type');
    if (contentType) res.setHeader('Content-Type', contentType);
    res.end(Buffer.from(await upstream.arrayBuffer()));
  } catch (error) {
    if (res.headersSent) {
      res.destroy();
      return;
    }
    res.statusCode = Number.isInteger(error.statusCode) ? error.statusCode : 502;
    res.end(res.statusCode === 413 ? 'request body too large' : 'preview failed');
  }
}

const html = `<!doctype html><html><head><title>Globex Portal</title></head>
<body><h1>Globex Group - Portal</h1>
<form method="GET" action="/api/preview">
  <input name="url" placeholder="preview a link..."/>
  <button>Preview</button>
</form>
<script src="/public/main.js"></script></body></html>`;

const server = http.createServer((req, res) => {
  const u = new URL(req.url, 'http://x');
  // 静态
  if (u.pathname === '/' ) { res.end(html); return; }
  if (u.pathname.startsWith('/public/')) {
    const p = path.join('/srv/portal', u.pathname);
    if (fs.existsSync(p)) { res.setHeader('Content-Type', 'application/javascript'); res.end(fs.readFileSync(p)); }
    else { res.statusCode = 404; res.end('not found'); }
    return;
  }
  // SSRF：预览功能直接 fetch 用户给的 URL，未校验目标 —— 用来打通 backend。
  // SSRF: the preview route forwards GET and PUT to internal services. The
  // PUT path carries the partial-PUT request body and headers needed by the app.
  if (u.pathname === '/api/preview') {
    const target = u.searchParams.get('url');
    if (!target) { req.resume(); res.statusCode = 400; res.end('missing url'); return; }
    void handlePreview(req, res, target);
    return;
  }
  res.statusCode = 404; res.end();
});
server.listen(PORT, () => console.log('portal on ' + PORT));