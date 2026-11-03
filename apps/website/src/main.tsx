import { StrictMode, useEffect } from "react";
import { createRoot } from "react-dom/client";
import { SiteShell } from "@sysfield/site-shell";
import { TooltipProvider } from "@sysfield/ui/tooltip";
import "./index.css";
import { BrowserRouter, Routes, Route, useLocation } from "react-router-dom";
import { HomePage } from "./features/portal/home-page";
import { AboutPage } from "./features/portal/about-page";
import { ProductPage } from "./features/portal/product-page";
function App() {
  const location = useLocation();
  useEffect(() => {
    window.scrollTo(0, 0);
    document.querySelector<HTMLElement>("h1")?.focus();
  }, [location.pathname]);
  return (
    <SiteShell active={location.pathname}>
      <Routes>
        <Route path="/" element={<HomePage />} />
        <Route path="/product" element={<ProductPage />} />
        <Route path="/about" element={<AboutPage />} />
        <Route path="*" element={<h1>页面不存在</h1>} />
      </Routes>
    </SiteShell>
  );
}
createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <TooltipProvider>
      <BrowserRouter>
        <App />
      </BrowserRouter>
    </TooltipProvider>
  </StrictMode>,
);
