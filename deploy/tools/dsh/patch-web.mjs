#!/usr/bin/env node
// patch DeepSeek Harness 的两处默认，让 dsh web 能在 bridge 网络下安全暴露：
//
// 1. processLaunchToken 支持 DSH_WEB_TOKEN 环境变量（设了固定 token，否则回退随机）。
// 2. web-app 允许 --host 0.0.0.0（配合 -p 127.0.0.1:3080:3080 只暴露宿主 loopback，
//    token 认证仍在，agent 网络由容器 bridge netns 隔离）。
//
// dsh 原生拒绝 0.0.0.0 是防「把 RCE 暴露到网络」；这里端口严格映射到宿主 loopback
// 且 token 认证保留，暴露面不变，同时换取 agent 网络视野从「宿主全网」收窄到容器 netns。
import { readFileSync, writeFileSync } from 'node:fs'

function fail(msg) {
  console.error(`patch-dsh: ${msg}`)
  process.exit(1)
}

// ---- 1. token：processLaunchToken 读 DSH_WEB_TOKEN ----
const TOKEN_TARGET = process.argv[2]
const tokenBefore = [
  'function processLaunchToken(owner) {',
  '\tconst existing = PROCESS_LAUNCH_TOKENS.get(owner);',
  '\tif (existing !== void 0) return existing;',
  '\tconst created = encodeBase64Url(randomBytes(SECRET_BYTES));',
  '\tPROCESS_LAUNCH_TOKENS.set(owner, created);',
  '\treturn created;',
  '}',
].join('\n')
const tokenAfter = [
  'function processLaunchToken(owner) {',
  '\tconst existing = PROCESS_LAUNCH_TOKENS.get(owner);',
  '\tif (existing !== void 0) return existing;',
  '\tconst fromEnv = process.env.DSH_WEB_TOKEN;',
  '\tconst created = fromEnv && /^[A-Za-z0-9_-]*$/.test(fromEnv) ? fromEnv : encodeBase64Url(randomBytes(SECRET_BYTES));',
  '\tPROCESS_LAUNCH_TOKENS.set(owner, created);',
  '\treturn created;',
  '}',
].join('\n')
{
  const src = readFileSync(TOKEN_TARGET, 'utf8')
  if (!src.includes(tokenBefore)) fail(`processLaunchToken 未匹配，请检查 ${TOKEN_TARGET}`)
  writeFileSync(TOKEN_TARGET, src.replace(tokenBefore, tokenAfter))
  console.log('patch-dsh: processLaunchToken -> DSH_WEB_TOKEN')
}

// ---- 2. host：删掉 web-app 对 --host 0.0.0.0 的拒绝行 ----
const HOST_TARGET = process.argv[3]
{
  const src = readFileSync(HOST_TARGET, 'utf8')
  const lines = src.split('\n')
  const kept = lines.filter((l) => !(l.includes('options.host === "0.0.0.0"') && l.includes('program.error')))
  if (kept.length === lines.length) fail(`未找到 --host 0.0.0.0 拒绝行，请检查 ${HOST_TARGET}`)
  writeFileSync(HOST_TARGET, kept.join('\n'))
  console.log('patch-dsh: 允许 --host 0.0.0.0')
}
