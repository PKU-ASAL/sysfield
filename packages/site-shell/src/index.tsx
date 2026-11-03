import type { ReactNode } from "react";
import { ArrowUpRight } from "lucide-react";
import { Button } from "@sysfield/ui/button";
const links = [
  { href: "/match/", label: "比赛" },
  { href: "/product", label: "产品" },
  { href: "/benchmark/", label: "评测" },
  { href: "/about", label: "关于" },
];
export function SiteShell({
  children,
  active,
}: {
  children: ReactNode;
  active: string;
}) {
  return (
    <div className="portal">
      <a className="skip-link" href="#main-content">
        跳到主要内容
      </a>
      <div className="portal-container">
        <header className="portal-header">
          <a href="/" className="portal-brand" aria-label="sysfield 首页">
            <span className="portal-mark" aria-hidden="true">
              <i />
              <i />
              <i />
            </span>
            sysfield
          </a>
          <nav aria-label="网站导航">
            {links.map((l) => (
              <a
                key={l.href}
                href={l.href}
                className={active === l.href ? "active" : undefined}
                aria-current={active === l.href ? "page" : undefined}
              >
                {l.label}
              </a>
            ))}
          </nav>
          <Button
            nativeButton={false}
            role="link"
            variant="outline"
            render={<a href="/match/auth/continue?choose=1" />}
          >
            参加比赛
            <ArrowUpRight data-icon="inline-end" />
          </Button>
        </header>
        <main id="main-content">{children}</main>
        <footer className="portal-footer">
          <a href="/" className="portal-brand">
            sysfield
          </a>
          <span>网络安全竞赛与观测平台</span>
          <nav aria-label="页脚导航">
            {links.map((l) => (
              <a href={l.href} key={l.href}>
                {l.label}
              </a>
            ))}
          </nav>
        </footer>
      </div>
    </div>
  );
}
