import { Page } from "../../components/page";
import { ScenarioCatalog } from "./scenario-catalog";

export function ScenarioListPage() {
  return (
    <Page title="赛题列表" description="管理全局赛题版本，供比赛选用。">
      <ScenarioCatalog />
    </Page>
  );
}
