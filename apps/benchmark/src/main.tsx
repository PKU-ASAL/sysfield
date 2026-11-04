import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { BenchmarkBoard } from "@sysfield/benchmark-view";
import "./index.css";

// Local component preview only. Production routes and chrome belong to website.
const locale =
  new URLSearchParams(location.search).get("lang") === "en" ? "en" : "zh";
createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <main className="portal benchmark-preview">
      <BenchmarkBoard locale={locale} />
    </main>
  </StrictMode>,
);
