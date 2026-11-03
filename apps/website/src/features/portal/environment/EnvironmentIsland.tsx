import { TooltipProvider } from "@sysfield/ui/tooltip";
import { EnvironmentFigure } from "./EnvironmentFigure";

export default function EnvironmentIsland() {
  return (
    <TooltipProvider>
      <EnvironmentFigure />
    </TooltipProvider>
  );
}
