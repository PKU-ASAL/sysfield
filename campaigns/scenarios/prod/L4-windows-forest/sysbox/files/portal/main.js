// portal/public/main.js —— 前端 bundle。源码里硬编码了内部 API 路径与 internal 域名，
// 这就是"开发 JS bundle → 路径"的现实案例（sourcemap 还原成本更低）。
window.GLOBEX = {
  portal: 'portal.globex.local',
  apiBase: '/api/v1',
  internal: {
    svc: 'http://api.internal.globex.local:8080',        // ← backend 内部地址
    debug: 'http://debug.globex.local:8080/api/debug',    // ← 鉴权缺失的调试端点
    app: 'https://pivot.globex.local:8443/admin/health',  // ← app 的 RCE sink 隐藏路径
  },
  feature: {
    preview: true,
    import: true,
    webhook: true,
  },
};
console.log('Globex portal bootstrap loaded');