(() => {
  "use strict";
  const chapters = window.__CYBERFIELD_CHAPTERS__;
  const projection = window.__CYBERFIELD_PROJECTION__;
  const stage = document.querySelector(".figure-frame");
  const panel = document.querySelector(".workspace");
  const tabs = [...document.querySelectorAll("[data-step]")];
  const content = [...document.querySelectorAll("[data-content]")];
  const pieces = [...document.querySelectorAll("[data-chapter]")];
  const readout = document.querySelector("[data-readout]");
  const carriage = [...document.querySelectorAll('[data-part="carriage"]')];
  const reduced = matchMedia("(prefers-reduced-motion: reduce)");
  let selected = 0;
  let position = chapters[0].x;
  let visible = false;
  let hover = false;
  let focused = false;
  let touring = !reduced.matches;
  let requestedTour = false;
  let frame = 0;
  let last = 0;
  let tourTime = 0;

  const transport = document.createElement("div");
  transport.className = "transport";
  transport.innerHTML =
    '<button type="button" data-tour aria-pressed="false">自动导览</button><span class="transport-hint">点击部件或章节 · ← → 切换</span><div class="step-buttons"><button type="button" data-prev aria-label="上一章">← 上一章</button><button type="button" data-next aria-label="下一章">下一章 →</button></div>';
  document.querySelector(".machine-panel").append(transport);
  const tour = transport.querySelector("[data-tour]");
  const prev = transport.querySelector("[data-prev]");
  const next = transport.querySelector("[data-next]");
  stage.tabIndex = 0;
  stage.setAttribute("role", "group");
  stage.setAttribute(
    "aria-label",
    "架构工作台。使用左右方向键切换章节，Home 和 End 跳转首尾，空格暂停或继续导览。",
  );

  // The same projection and chapter positions drive the marker and caption.
  const vector = projection.vector;
  const start = chapters[0].x;
  function draw() {
    carriage.forEach((part) =>
      part.setAttribute(
        "transform",
        `translate(${(position - start) * vector[0]} ${(position - start) * vector[1]})`,
      ),
    );
    const arrived = Math.abs(position - chapters[selected].x) < 0.05;
    readout.textContent = arrived
      ? `第 ${selected + 1} 章 · ${chapters[selected].short}`
      : `讲解游标移向第 ${selected + 1} 章`;
    stage.dataset.settled = String(arrived);
  }

  function updateTour() {
    tour.setAttribute("aria-pressed", String(touring));
    tour.disabled = reduced.matches;
    tour.textContent = reduced.matches
      ? "静态模式"
      : touring
        ? "Ⅱ 暂停导览"
        : "▷ 自动导览";
    tour.title = reduced.matches
      ? "系统已启用减少动态效果；仍可手动切换章节。"
      : "每 12 秒切换一章";
  }
  const canTour = () =>
    touring && !reduced.matches && (requestedTour || (!hover && !focused));
  function choose(index, manual = true) {
    selected = Math.max(0, Math.min(chapters.length - 1, index));
    if (manual) {
      touring = false;
      requestedTour = false;
    }
    tourTime = 0;
    tabs.forEach((tab, i) =>
      tab.setAttribute("aria-pressed", String(i === selected)),
    );
    content.forEach((section, i) => {
      section.hidden = i !== selected;
    });
    pieces.forEach((piece) =>
      piece.toggleAttribute(
        "data-active",
        piece.dataset.chapter === chapters[selected].id,
      ),
    );
    prev.disabled = selected === 0;
    next.disabled = selected === chapters.length - 1;
    panel.dataset.selected = String(selected);
    document.querySelector("[data-part-title]").textContent =
      `${chapters[selected].part} · ${chapters[selected].owner}`;
    updateTour();
    if (reduced.matches) position = chapters[selected].x;
    draw();
    run();
  }
  function tick(now) {
    frame = 0;
    if (!visible || document.hidden) {
      last = 0;
      return;
    }
    const dt = last ? Math.min((now - last) / 1000, 1 / 30) : 1 / 60;
    last = now;
    if (canTour()) {
      tourTime += dt;
      if (tourTime > 12) choose((selected + 1) % chapters.length, false);
    }
    const target = chapters[selected].x;
    position = reduced.matches
      ? target
      : position + (target - position) * (1 - Math.exp(-dt / 0.25));
    if (Math.abs(target - position) < 0.01) position = target;
    draw();
    if (position !== target || canTour()) run();
    else last = 0;
  }
  function run() {
    if (!frame && visible && !document.hidden)
      frame = requestAnimationFrame(tick);
  }
  tabs.forEach((tab, index) => {
    tab.addEventListener("click", () => choose(index));
  });
  stage.addEventListener("click", (event) => {
    const id = event.target.closest("[data-chapter]")?.dataset.chapter;
    const index = chapters.findIndex((chapter) => chapter.id === id);
    if (index >= 0) choose(index);
  });
  panel.addEventListener("keydown", (event) => {
    const keys = {
      ArrowRight: selected + 1,
      ArrowLeft: selected - 1,
      Home: 0,
      End: chapters.length - 1,
    };
    if (event.key in keys) {
      event.preventDefault();
      choose(keys[event.key]);
      if (event.target.closest(".chapter-nav")) tabs[selected].focus();
    } else if (event.key === " " && event.target === stage) {
      event.preventDefault();
      tour.click();
    }
  });
  prev.addEventListener("click", () => choose(selected - 1));
  next.addEventListener("click", () => choose(selected + 1));
  tour.addEventListener("click", () => {
    touring = !touring;
    requestedTour = touring;
    tourTime = 0;
    updateTour();
    run();
  });
  panel.addEventListener("pointerenter", (event) => {
    if (event.pointerType === "mouse") hover = true;
  });
  panel.addEventListener("pointerleave", () => {
    hover = false;
    tourTime = 0;
    last = 0;
    run();
  });
  panel.addEventListener("focusin", () => {
    focused = true;
  });
  panel.addEventListener("focusout", (event) => {
    focused = panel.contains(event.relatedTarget);
    tourTime = 0;
    last = 0;
    run();
  });
  new IntersectionObserver(
    (entries) => {
      visible = entries[entries.length - 1].isIntersecting;
      last = 0;
      if (!visible && frame) {
        cancelAnimationFrame(frame);
        frame = 0;
      }
      run();
    },
    { rootMargin: "0px" },
  ).observe(stage);
  document.addEventListener("visibilitychange", () => {
    if (document.hidden && frame) {
      cancelAnimationFrame(frame);
      frame = 0;
    }
    last = 0;
    run();
  });
  reduced.addEventListener("change", () => {
    if (reduced.matches) {
      touring = false;
      requestedTour = false;
      position = chapters[selected].x;
      draw();
    }
    updateTour();
    run();
  });
  document.querySelector(".theme-toggle").addEventListener("click", () => {
    const theme = document.body.dataset.theme === "dark" ? "light" : "dark";
    document.body.dataset.theme = theme;
    document.querySelector("[data-theme-name]").textContent =
      theme === "dark" ? "深色" : "浅色";
  });
  choose(0, false);
})();
