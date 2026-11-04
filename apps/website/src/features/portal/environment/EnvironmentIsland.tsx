import { TooltipProvider } from "@sysfield/ui/tooltip";
import { LocaleProvider, type Locale } from "../../../i18n/locale";
import { EnvironmentFigure } from "./EnvironmentFigure";
export default function EnvironmentIsland({
  locale = "zh",
}: {
  locale?: Locale;
}) {
  return (
    <LocaleProvider locale={locale}>
      <TooltipProvider>
        <EnvironmentFigure />
      </TooltipProvider>
    </LocaleProvider>
  );
}
