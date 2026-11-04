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
import { AuthProvider, useAuthSession } from "./features/auth/session";
import { AuthContinue } from "./features/auth/pages";
const AdminApp = lazy(() => import("./app/AdminApp"));
const ContestantApp = lazy(() => import("./app/ContestantApp"));
import { Skeleton } from "@sysfield/ui/skeleton";
import { Toaster } from "@sysfield/ui/toast";
import { TooltipProvider } from "@sysfield/ui/tooltip";
import { readMatchTheme } from "./lib/theme";
if (readMatchTheme() !== "light")
  document.documentElement.classList.add("dark");
function MatchEntry() {
  const location = useLocation();
  const auth = useAuthSession();
  const requested = new URLSearchParams(location.search).get("campaign");
  if (auth.loading)
    return <Skeleton className="m-6 h-64" aria-label="加载页面" />;
  if (
    auth.user &&
    auth.selected &&
    (!requested || requested === auth.selected.campaign_id)
  ) {
    return (
      <Navigate
        replace
        to={`/campaigns/${encodeURIComponent(auth.selected.campaign_id)}/challenges`}
      />
    );
  }
  return (
    <Navigate
      replace
      to={`/auth/continue?return_to=${encodeURIComponent("/match/" + location.search)}`}
    />
  );
}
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
    <BrowserRouter basename="/match">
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
                <Route path="/" element={<MatchEntry />} />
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
