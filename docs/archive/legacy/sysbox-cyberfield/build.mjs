import { readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import * as k from "./vendor/iso-kit.mjs";
import { buildFigure } from "./geometry.mjs";
import { chapters, sources, versionNote } from "./model.mjs";

const HERE = dirname(fileURLToPath(import.meta.url));
const art = buildFigure();
const live = readFileSync(join(HERE, "live.js"), "utf8");
const css = readFileSync(join(HERE, "page.css"), "utf8");
const sourceMarkup = (chapter) =>
  chapter.source
    .map((key) => `<a href="${sources[key].href}">${sources[key].label}</a>`)
    .join("");
const tabs = chapters
  .map(
    (chapter, index) =>
      `<button class="chapter-tab" type="button" data-step="${index}" aria-label="第 ${index + 1} 章：${chapter.short}" aria-pressed="${index === 0}"><span>${String(index + 1).padStart(2, "0")}</span><em>${chapter.short}</em></button>`,
  )
  .join("");
const facts = chapters
  .map(
    (chapter, index) =>
      `<section class="chapter-content" data-content="${index}"${index ? " hidden" : ""}><div class="chapter-meta"><span>SYSFIELD · ${String(index + 1).padStart(2, "0")}</span><span>${chapter.owner}</span></div><h2>${chapter.title}</h2><p class="chapter-lead">${chapter.lead}</p><div class="flow" aria-label="${chapter.flow.join("，然后 ")}">${chapter.flow.map((step, at) => `<span>${step}</span>${at < chapter.flow.length - 1 ? `<b aria-hidden="true">›</b>` : ""}`).join("")}</div><dl class="facts">${chapter.facts.map(([term, desc]) => `<div class="fact"><dt>${term}</dt><dd>${desc}</dd></div>`).join("")}</dl><p class="invariant"><span>边界要点</span>${chapter.invariant}</p><p class="detail">${chapter.detail}</p><nav class="source-links" aria-label="本章源码依据">${sourceMarkup(chapter)}</nav></section>`,
  )
  .join("");
const note = `<details class="version-note"><summary>${versionNote.title}</summary><div>${versionNote.paragraphs.map((paragraph) => `<p>${paragraph}</p>`).join("")}<a href="${sources.sysboxArchitecture.href}">${sources.sysboxArchitecture.label}</a><a href="${sources.compose.href}">${sources.compose.label}</a></div></details>`;

for (const theme of ["dark", "light"]) {
  const html = `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="color-scheme" content="dark light"><title>Sysbox → CyberField 架构工作台</title><style>${k.ISO_CSS}\n${css}</style><noscript><style>.chapter-content[hidden]{display:block!important}.chapter-content{margin-bottom:40px}.chapter-nav,.theme-toggle{display:none}</style></noscript></head><body class="iso" data-theme="${theme}"><main class="shell"><header class="page-head"><a class="back-link" href="../architecture.md">CYBERFIELD / ARCHITECTURE</a><button class="theme-toggle" type="button" aria-label="切换明暗主题" title="切换明暗主题"><span aria-hidden="true">◐</span><span data-theme-name>${theme === "dark" ? "深色" : "浅色"}</span></button><p class="eyebrow">INTERACTIVE SYSTEM MAP <span>·</span> CODE-ALIGNED</p><h1>Sysbox <span>→</span> CyberField</h1><p class="intro">从比赛身份到可验证证据，跟一条实际资源操作的信任边界往下看。</p></header><section class="workspace" aria-label="Sysbox 与 CyberField 交互架构图"><figure class="machine-panel"><div class="panel-overline"><span>FIGURE 01 / 架构工作台</span><span>STATIC SOURCE BASELINE</span></div><div class="figure-frame">${art.svg}</div><figcaption class="machine-caption"><span><b data-part-title>卡片匣 · CyberField</b><small>同一工作台上的职责部件，不代表生产机架或部署数量。</small></span><span data-readout aria-live="polite">第 1 章 · ${chapters[0].short}</span></figcaption><div class="legend"><span><i class="key-static"></i>持久组件</span><span><i class="key-current"></i>当前讲解游标</span><span>点击部件探索</span></div></figure><aside class="chapter-panel"><div class="story-index"><span>READING ORDER</span><span>01 — 06</span></div><nav class="chapter-nav" aria-label="架构讲解章节">${tabs}</nav><div class="chapter-stack">${facts}</div></aside></section><section class="understanding"><div class="section-head"><span>HOW TO READ THE BOUNDARY</span><span>ONE REQUEST · SEVERAL DURABLE FACTS</span></div><div class="flowline"><div><b>01</b><strong>业务事务</strong><small>比赛状态、事件、授权</small></div><i></i><div><b>02</b><strong>持久 journal</strong><small>受理的资源意图与期限</small></div><i></i><div><b>03</b><strong>Sysbox run</strong><small>执行、核对与恢复回执</small></div><i></i><div><b>04</b><strong>外部世界</strong><small>资源 / 接入 / 规范观测</small></div></div><p class="flow-caption">这不是单一数据库事务：每一步都有各自的持久状态和完成证据，控制器重启后可以继续核对。</p></section>${note}<footer class="page-foot"><span>事实依据：CyberField ${"48edb7b"} · Sysbox ${"ac14e01"}</span><span>源码架构示意，不是生产健康状态</span></footer></main><script>window.__CYBERFIELD_CHAPTERS__=${JSON.stringify(chapters)};window.__CYBERFIELD_PROJECTION__=${JSON.stringify({ vector: art.vector })};</script><script>${live.replace(/<\/script/gi, "<\\/script")}</script></body></html>`;
  writeFileSync(
    join(HERE, theme === "dark" ? "index.html" : "index-light.html"),
    html,
  );
}
console.log(`built ${art.count} geometric items · 2 standalone pages`);
