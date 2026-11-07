import type { ReactNode } from "react";
import { publicLink, type PublicOrigins } from "./links.mjs";
import { Languages, Sun, Moon, Monitor, ChevronDown } from "lucide-react";
export const siteDescriptions = {
  zh: "网络安全竞赛与评测平台",
  en: "Cybersecurity competition and evaluation platform",
} as const;

const competitions = [
  {
    href: "/competitions/geekgame-2026",
    label: "GeekGame 2026",
    meta: "第六届北京大学信息安全综合能力竞赛",
  },
];
const links = [
  { href: "/", label: "比赛" },
  { href: "/benchmark/", label: "评测" },
  { href: "/project", label: "项目" },
  { href: "/about", label: "关于" },
];
export function SiteShell({
  children,
  active,
  locale = "zh",
  preferences = false,
  origins = {},
}: {
  children: ReactNode;
  active: string;
  locale?: "zh" | "en";
  preferences?: boolean;
  origins?: PublicOrigins;
}) {
  const english = locale === "en";
  const localized = (href: string) =>
    publicLink(
      english ? (href === "/" ? "/en/" : "/en" + href) : href,
      origins,
    );
  const titles: Record<string, string> = {
    比赛: "Competition",
    项目: "Projects",
    评测: "Benchmark",
    关于: "About",
  };
  return (
    <div className="portal">
      <a className="skip-link" href="#main-content">
        {english ? "Skip to content" : "跳到主要内容"}
      </a>
      <div className="portal-container">
        <header className="portal-header">
          <a
            href={localized("/")}
            className="portal-brand"
            aria-label={english ? "sysfield home" : "sysfield 首页"}
          >
            <span className="portal-mark" aria-hidden="true">
              <i />
              <i />
              <i />
            </span>
            sysfield
          </a>
          <nav aria-label={english ? "Main navigation" : "网站导航"}>
            <details
              className={`portal-competition-menu ${active === "/" || active.startsWith("/competitions") ? "is-active" : ""}`}
            >
              <summary>
                {english ? "Competition" : "比赛"}
                <ChevronDown size={13} aria-hidden="true" />
              </summary>
              <div className="portal-competition-popover">
                <a href={localized("/")} className="portal-competition-home">
                  {english ? "Overview" : "比赛概览"}
                </a>
                {competitions.map((item) => (
                  <a key={item.href} href={localized(item.href)}>
                    <strong>{item.label}</strong>
                    <small>{english ? "PKU GeekGame 2026" : item.meta}</small>
                  </a>
                ))}
              </div>
            </details>
            {links.slice(1).map((l) => (
              <a
                key={l.href}
                href={localized(l.href)}
                className={active === l.href ? "active" : undefined}
                aria-current={active === l.href ? "page" : undefined}
              >
                {english ? titles[l.label] : l.label}
              </a>
            ))}
          </nav>
          <div className="portal-header-actions">
            {preferences && (
              <div className="portal-preferences">
                <button
                  type="button"
                  className="portal-icon-button portal-theme-control"
                  data-theme-toggle
                  aria-label={english ? "Color theme" : "颜色主题"}
                  title={english ? "Color theme" : "颜色主题"}
                >
                  <Sun size={18} data-theme-icon="light" aria-hidden="true" />
                  <Moon size={18} data-theme-icon="dark" aria-hidden="true" />
                  <Monitor
                    size={18}
                    data-theme-icon="system"
                    aria-hidden="true"
                  />
                </button>
                <a
                  className="portal-icon-button portal-language-control"
                  href={publicLink(
                    english ? active : active === "/" ? "/en/" : "/en" + active,
                    origins,
                  )}
                  hrefLang={english ? "zh-CN" : "en"}
                  lang={english ? "zh-CN" : "en"}
                  aria-label={english ? "切换为中文" : "Switch to English"}
                >
                  <Languages size={18} aria-hidden="true" />
                </a>
              </div>
            )}
          </div>
        </header>
        <main id="main-content">{children}</main>
        <footer className="portal-footer">
          <a href={localized("/")} className="portal-brand">
            sysfield
          </a>
          <span>{siteDescriptions[locale]}</span>
          <nav aria-label={english ? "Footer navigation" : "页脚导航"}>
            {links.map((l) => (
              <a href={localized(l.href)} key={l.href}>
                {english ? titles[l.label] : l.label}
              </a>
            ))}
          </nav>
        </footer>
      </div>
    </div>
  );
}
