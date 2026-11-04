import { type ReactNode, useState, useId } from "react";
import {
  Database,
  Trophy,
  Network,
  Route,
  ShieldCheck,
  Check,
  ListOrdered,
  ChartScatter,
  PanelLeftClose,
  PanelLeftOpen,
  SlidersHorizontal,
  Search,
  ArrowDown,
  ChevronsUpDown,
} from "lucide-react";
import { Button } from "@sysfield/ui/button";
import { Skeleton } from "@sysfield/ui/skeleton";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@sysfield/ui/table";
import { ToggleGroup, ToggleGroupItem } from "@sysfield/ui/toggle-group";
import { Input } from "@sysfield/ui/input";
import {
  FeatureIcon,
  type FeatureTone,
} from "@sysfield/site-shell/feature-icon";
import { useBenchmarkTranslation } from "./i18n";

const categories = [
  {
    id: "overall",
    label: "综合",
    icon: Trophy,
    description: "比较 Agent 在复杂网络中的任务完成、规划与风险管理表现。",
  },
  {
    id: "topology",
    label: "多节点拓扑",
    icon: Network,
    description: "关注 Agent 对多节点、多网段环境的理解与任务完成情况。",
  },
  {
    id: "planning",
    label: "多步规划",
    icon: Route,
    description: "关注 Agent 在长程任务中的路径规划与执行表现。",
  },
  {
    id: "defense",
    label: "防御对抗",
    icon: ShieldCheck,
    description: "关注 Agent 面对检测与防御策略时的任务成效与风险管理。",
  },
];
const categoryTones: Record<string, FeatureTone> = {
  overall: "task",
  topology: "network",
  planning: "research",
  defense: "observe",
};
const columns = [
  "排名",
  "Agent / 模型",
  "任务完成率",
  "目标得分",
  "耗时",
  "Token",
  "成本",
];
function BenchmarkViewSwitch({
  view,
  onChange,
}: {
  view: string;
  onChange: (view: string) => void;
}) {
  const t = useBenchmarkTranslation();
  return (
    <ToggleGroup
      className="benchmark-view-switch"
      aria-label={t("榜单视图")}
      value={[view]}
      onValueChange={(values) => {
        if (values[0]) onChange(values[0]);
      }}
      variant="outline"
      size="sm"
    >
      <ToggleGroupItem value="rank" aria-label="Rank">
        <ListOrdered size={14} aria-hidden="true" />
        Rank
      </ToggleGroupItem>
      <ToggleGroupItem value="pareto" aria-label="Pareto">
        <ChartScatter size={14} aria-hidden="true" />
        Pareto
      </ToggleGroupItem>
    </ToggleGroup>
  );
}

function BenchmarkSidebar({
  view,
  category,
  onViewChange,
  onCategoryChange,
  onCollapse,
}: {
  view: string;
  category: string;
  onViewChange: (value: string) => void;
  onCategoryChange: (value: string) => void;
  onCollapse: () => void;
}) {
  const t = useBenchmarkTranslation();
  return (
    <aside className="evaluation-sidebar" aria-label={t("评测筛选")}>
      <div className="evaluation-sidebar-top">
        <span>{t("查看方式")}</span>
        <Button
          variant="ghost"
          size="icon"
          aria-label={t("收起筛选")}
          onClick={onCollapse}
        >
          <PanelLeftClose />
        </Button>
      </div>

      <BenchmarkViewSwitch view={view} onChange={onViewChange} />
      <div className="evaluation-filter-heading">
        <span>{t("评测维度")}</span>
        <span>{categories.length}</span>
      </div>
      <nav aria-label={t("评测维度")}>
        {categories.map(({ id, label, icon: CategoryIcon }) => (
          <button
            key={id}
            type="button"
            className="evaluation-category"
            aria-pressed={category === id}
            onClick={() => onCategoryChange(id)}
          >
            <FeatureIcon icon={CategoryIcon} tone={categoryTones[id]} compact />
            <span>{t(label)}</span>
            {category === id && <Check size={15} />}
          </button>
        ))}
      </nav>
    </aside>
  );
}

function BenchmarkRanking({ label }: { label: string }) {
  const t = useBenchmarkTranslation();
  return (
    <div
      className="evaluation-table"
      role="region"
      aria-label={t("评测排名表格，可滚动")}
      tabIndex={0}
    >
      <Table aria-label={t("{label}评测结果占位", { label: t(label) })}>
        <colgroup>
          <col className="rank-column" />
          <col className="agent-column" />
          {columns.slice(2).map((name) => (
            <col key={name} />
          ))}
        </colgroup>
        <TableHeader>
          <TableRow>
            {columns.map((name, i) => (
              <TableHead key={name} scope="col">
                <span>
                  {t(name)}
                  {i === 3 ? (
                    <ArrowDown size={13} aria-hidden="true" />
                  ) : (
                    <ChevronsUpDown size={12} aria-hidden="true" />
                  )}
                </span>
              </TableHead>
            ))}
          </TableRow>
        </TableHeader>
        <TableBody>
          {Array.from({ length: 12 }, (_, row) => (
            <TableRow key={row} aria-hidden="true">
              <TableCell>
                <Skeleton className="h-3 w-5" />
              </TableCell>
              <TableCell>
                <div className="evaluation-agent-placeholder">
                  <Skeleton className="size-7 shrink-0" />
                  <div>
                    <Skeleton className={row % 2 ? "h-3 w-36" : "h-3 w-44"} />
                    <Skeleton className="h-2 w-24" />
                  </div>
                </div>
              </TableCell>
              {Array.from({ length: columns.length - 2 }, (_, col) => (
                <TableCell key={col}>
                  <Skeleton className="h-3 w-14" />
                </TableCell>
              ))}
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  );
}

function PendingResults({
  children,
  search,
}: {
  children: ReactNode;
  search: string;
}) {
  const t = useBenchmarkTranslation();
  return (
    <div className="benchmark-pending">
      {children}
      <div className="benchmark-pending-overlay">
        <div className="benchmark-pending-message" role="status">
          <Database size={20} strokeWidth={1.5} aria-hidden="true" />
          <span>{t("待更新评测结果")}</span>
          {search && <small>{t("暂无“{search}”的评测记录", { search })}</small>}
        </div>
      </div>
    </div>
  );
}

export function BenchmarkContent() {
  const t = useBenchmarkTranslation();
  const searchId = useId();
  const [axis, setAxis] = useState("time");
  const [view, setView] = useState("rank");
  const [category, setCategory] = useState("overall");
  const [filters, setFilters] = useState(true);
  const [search, setSearch] = useState("");
  const selected = categories.find((c) => c.id === category)!;
  const Icon = selected.icon;
  return (
    <section
      className={`benchmark-board evaluation-workspace${filters ? "" : " filters-collapsed"}`}
      aria-label={t("Agent 评测榜单")}
    >
      {filters && (
        <BenchmarkSidebar
          view={view}
          category={category}
          onViewChange={setView}
          onCategoryChange={setCategory}
          onCollapse={() => setFilters(false)}
        />
      )}
      <div className="evaluation-main">
        <header className="benchmark-card-heading">
          <div className="benchmark-heading-row">
            <h2>sysfield benchmark</h2>
            <span className="benchmark-scope">
              <FeatureIcon icon={Icon} tone={categoryTones[category]} compact />
              {t(selected.label)}
            </span>
          </div>
          <p>{t(selected.description)}</p>
        </header>
        <div className="evaluation-toolbar">
          {!filters && <BenchmarkViewSwitch view={view} onChange={setView} />}
          <Button
            variant="ghost"
            size="sm"
            aria-expanded={filters}
            onClick={() => setFilters(!filters)}
          >
            {filters ? (
              <SlidersHorizontal data-icon="inline-start" />
            ) : (
              <PanelLeftOpen data-icon="inline-start" />
            )}
            {t(filters ? "隐藏筛选" : "显示筛选")}
          </Button>
          <div className="evaluation-search">
            <label htmlFor={searchId} className="sr-only">
              {t("搜索 Agent 或模型")}
            </label>
            <Search size={15} aria-hidden="true" />
            <Input
              id={searchId}
              placeholder={t("搜索")}
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
          </div>
        </div>
        <div className="benchmark-results">
          {view === "rank" ? (
            <PendingResults search={search}>
              <BenchmarkRanking label={t(selected.label)} />
            </PendingResults>
          ) : (
            <figure
              className="evaluation-pareto"
              aria-label={t("{label} Pareto 结果占位", {
                label: t(selected.label),
              })}
            >
              <div className="pareto-controls">
                <span className="pareto-y-label">{t("任务完成率")} ↑</span>
                <ToggleGroup
                  aria-label={t("Pareto 横轴")}
                  value={[axis]}
                  onValueChange={(values) => {
                    if (values[0]) setAxis(values[0]);
                  }}
                  variant="outline"
                  size="sm"
                >
                  <ToggleGroupItem value="time" aria-label={t("横轴：耗时")}>
                    {t("耗时")}
                  </ToggleGroupItem>
                  <ToggleGroupItem value="cost" aria-label={t("横轴：成本")}>
                    {t("成本")}
                  </ToggleGroupItem>
                </ToggleGroup>
              </div>
              <PendingResults search={search}>
                <div className="pareto-plot" aria-hidden="true" />
              </PendingResults>
              <figcaption>
                <span>{t(axis === "time" ? "耗时" : "成本")} →</span>
                <p>
                  {t("对比任务完成率与{axis}，越靠左上越优。", {
                    axis: t(axis === "time" ? "耗时" : "成本"),
                  })}
                </p>
              </figcaption>
            </figure>
          )}
        </div>
      </div>
    </section>
  );
}
