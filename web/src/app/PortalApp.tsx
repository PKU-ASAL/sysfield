import { Link, NavLink, Outlet, Navigate, useLocation } from "react-router-dom";
import { ArrowUpRight } from "lucide-react";
import { Button } from "../components/ui/button";
import { useAuthSession } from "../features/auth/session";
import "../features/portal/portal.css";
export const portalLinks = [
  { to: "/competitions", label: "比赛" },
  { to: "/product", label: "产品" },
  { to: "/evaluation", label: "评测" },
  { to: "/contribute", label: "贡献" },
  { to: "/about", label: "关于" },
];
export default function PortalApp() {
  const auth = useAuthSession();
  const location = useLocation();
  if (
    location.pathname === "/" &&
    new URLSearchParams(location.search).get("campaign")
  ) {
    return (
      <Navigate
        replace
        to={`/auth/continue?return_to=${encodeURIComponent(location.pathname + location.search)}`}
      />
    );
  }
  return (
    <div className="portal">
      <div className="portal-container">
        <header className="portal-header">
          <Link to="/" className="portal-brand" aria-label="CyberField 首页">
            <span className="portal-mark" aria-hidden="true">
              <i />
              <i />
              <i />
            </span>
            CyberField
          </Link>
          <nav aria-label="网站导航">
            {portalLinks.map(({ to, label }) => (
              <NavLink key={to} to={to}>
                {label}
              </NavLink>
            ))}
          </nav>
          <Button
            nativeButton={false}
            role="link"
            variant="outline"
            render={<Link to="/auth/continue" />}
          >
            {auth.user ? "进入工作区" : "登录 / 注册"}
            <ArrowUpRight data-icon="inline-end" />
          </Button>
        </header>
        <main id="main-content">
          <Outlet />
        </main>
        <footer className="portal-footer">
          <Link to="/" className="portal-brand">
            CyberField
          </Link>
          <span>网络安全竞赛与观测平台</span>
          <nav aria-label="页脚导航">
            {portalLinks.map((link) => (
              <Link key={link.to} to={link.to}>
                {link.label}
              </Link>
            ))}
          </nav>
        </footer>
      </div>
    </div>
  );
}
