import { StrictMode, useEffect } from "react";
import { createRoot } from "react-dom/client";
import { BenchmarkBoard } from "@sysfield/benchmark-view";
import { SiteShell } from "@sysfield/site-shell";
import "./index.css";

const locale =
  location.pathname.startsWith("/en/") ||
  new URLSearchParams(location.search).get("lang") === "en"
    ? "en"
    : "zh";
const origins = {
  website: import.meta.env.PUBLIC_WEBSITE_ORIGIN,
  benchmark: import.meta.env.PUBLIC_BENCHMARK_ORIGIN,
  match: import.meta.env.PUBLIC_MATCH_ORIGIN,
};
const modes = ["system", "light", "dark"];

function BenchmarkApp() {
  useEffect(() => {
    const root = document.documentElement;
    const media = matchMedia("(prefers-color-scheme: dark)");
    const button = document.querySelector<HTMLButtonElement>(
      "[data-theme-toggle]",
    );
    const apply = (value: string) => {
      const preference = modes.includes(value) ? value : "system";
      root.dataset.themePreference = preference;
      root.dataset.theme =
        preference === "dark" || (preference === "system" && media.matches)
          ? "dark"
          : "light";
      if (button)
        button.title = `${locale === "en" ? "Color theme" : "颜色主题"}: ${preference}`;
    };
    const toggle = () => {
      const next =
        modes[
          (modes.indexOf(root.dataset.themePreference || "system") + 1) %
            modes.length
        ];
      apply(next);
      try {
        localStorage.setItem("sysfield-website-theme", next);
      } catch {
        /* Storage may be disabled. */
      }
    };
    const change = () => apply(root.dataset.themePreference || "system");
    const storage = (event: StorageEvent) => {
      if (event.key === "sysfield-website-theme")
        apply(event.newValue || "system");
    };
    apply(root.dataset.themePreference || "system");
    button?.addEventListener("click", toggle);
    media.addEventListener("change", change);
    window.addEventListener("storage", storage);
    return () => {
      button?.removeEventListener("click", toggle);
      media.removeEventListener("change", change);
      window.removeEventListener("storage", storage);
    };
  }, []);
  return (
    <SiteShell
      active="/benchmark/"
      locale={locale}
      origins={origins}
      preferences
    >
      <div className="benchmark-page">
        <header className="portal-page-heading">
          <h1>{locale === "en" ? "Agent benchmark" : "Agent 能力评测"}</h1>
          <p>
            {locale === "en"
              ? "Compare task performance, efficiency and resource costs under shared evaluation conditions."
              : "在统一评测条件下，比较任务表现、执行效率与资源成本。"}
          </p>
        </header>
        <BenchmarkBoard locale={locale} />
      </div>
    </SiteShell>
  );
}

document.documentElement.lang = locale === "en" ? "en" : "zh-CN";
createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <BenchmarkApp />
  </StrictMode>,
);
