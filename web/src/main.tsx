import { StrictMode, useEffect, lazy, Suspense } from "react";
import { createRoot } from "react-dom/client";
import {
  BrowserRouter,
  Routes,
  Route,
  Navigate,
  useLocation,
} from "react-router-dom";
import "./index.css";
import { AuthProvider } from "./features/auth/session";
import { AuthContinue } from "./features/auth/pages";
const AdminApp = lazy(() => import("./app/AdminApp"));
const PortalApp = lazy(() => import("./app/PortalApp"));
const PortalPages = {
  Home: lazy(() =>
    import("./features/portal/pages").then((m) => ({ default: m.HomePage })),
  ),
  Competitions: lazy(() =>
    import("./features/portal/pages").then((m) => ({
      default: m.CompetitionsPage,
    })),
  ),
  Product: lazy(() =>
    import("./features/portal/pages").then((m) => ({ default: m.ProductPage })),
  ),
  Evaluation: lazy(() =>
    import("./features/portal/pages").then((m) => ({
      default: m.EvaluationPage,
    })),
  ),
  Contribute: lazy(() =>
    import("./features/portal/pages").then((m) => ({
      default: m.ContributePage,
    })),
  ),
  About: lazy(() =>
    import("./features/portal/pages").then((m) => ({ default: m.AboutPage })),
  ),
};
const ContestantApp = lazy(() => import("./app/ContestantApp"));
import { Skeleton } from "./components/ui/skeleton";
import { Toaster } from "./components/ui/toast";
import { TooltipProvider } from "./components/ui/tooltip";
if (localStorage.getItem("cyberfield_theme") !== "light")
  document.documentElement.classList.add("dark");
function NavigationFocus() {
  const location = useLocation();
  useEffect(() => {
    window.scrollTo(0, 0);
    const timer = setTimeout(
      () => document.querySelector<HTMLElement>("h1")?.focus(),
      100,
    );
    return () => clearTimeout(timer);
  }, [location.pathname]);
  return null;
}
createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <BrowserRouter>
      <AuthProvider>
        <Toaster>
          <TooltipProvider>
            <a className="skip-link" href="#main-content">
              跳到主要内容
            </a>
            <NavigationFocus />
            <Suspense
              fallback={<Skeleton className="m-6 h-64" aria-label="加载页面" />}
            >
              <Routes>
                <Route element={<PortalApp />}>
                  <Route path="/" element={<PortalPages.Home />} />
                  <Route
                    path="/competitions"
                    element={<PortalPages.Competitions />}
                  />
                  <Route path="/product" element={<PortalPages.Product />} />
                  <Route
                    path="/benchmark"
                    element={<PortalPages.Evaluation />}
                  />
                  <Route
                    path="/contribute"
                    element={<PortalPages.Contribute />}
                  />
                  <Route path="/about" element={<PortalPages.About />} />
                </Route>
                <Route
                  path="/evaluation"
                  element={<Navigate replace to="/benchmark" />}
                />
                <Route path="/auth/continue" element={<AuthContinue />} />
                <Route path="/admin/*" element={<AdminApp />} />
                <Route path="/*" element={<ContestantApp />} />
              </Routes>
            </Suspense>
          </TooltipProvider>
        </Toaster>
      </AuthProvider>
    </BrowserRouter>
  </StrictMode>,
);
