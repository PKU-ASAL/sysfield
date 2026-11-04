import { TooltipProvider } from "@sysfield/ui/tooltip";
import { BenchmarkContent } from "./benchmark-board";
import { BenchmarkLocaleContext, type BenchmarkLocale } from "./i18n";
export type { BenchmarkLocale } from "./i18n";

/** Result workspace only. The host owns routes, language selection and theme tokens. */
export function BenchmarkBoard({
  locale = "zh",
}: {
  locale?: BenchmarkLocale;
}) {
  return (
    <BenchmarkLocaleContext.Provider value={locale}>
      <TooltipProvider>
        <BenchmarkContent />
      </TooltipProvider>
    </BenchmarkLocaleContext.Provider>
  );
}
