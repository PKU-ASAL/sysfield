import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { SiteShell } from "@sysfield/site-shell";
import { TooltipProvider } from "@sysfield/ui/tooltip";
import "./index.css";
import { BenchmarkPage } from "./features/benchmark/benchmark-page";
createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <TooltipProvider>
      <SiteShell active="/benchmark/">
        <BenchmarkPage />
      </SiteShell>
    </TooltipProvider>
  </StrictMode>,
);
