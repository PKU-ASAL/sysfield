import { type ReactNode, useState } from "react";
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
import { FeatureIcon, type FeatureTone } from "./feature-icon";
import "./benchmark.css";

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
  return (
    <ToggleGroup
      className="benchmark-view-switch"
      aria-label="榜单视图"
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
  return (
    <aside className="evaluation-sidebar" aria-label="评测筛选">
      <div className="evaluation-sidebar-top">
        <span>查看方式</span>
        <Button
          variant="ghost"
          size="icon"
          aria-label="收起筛选"
          onClick={onCollapse}
        >
          <PanelLeftClose />
        </Button>
      </div>

      <BenchmarkViewSwitch view={view} onChange={onViewChange} />
      <div className="evaluation-filter-heading">
        <span>评测维度</span>
        <span>{categories.length}</span>
      </div>
      <nav aria-label="评测维度">
        {categories.map(({ id, label, icon: CategoryIcon }) => (
          <button
            key={id}
            type="button"
            className="evaluation-category"
            aria-pressed={category === id}
            onClick={() => onCategoryChange(id)}
          >
            <FeatureIcon icon={CategoryIcon} tone={categoryTones[id]} compact />
            <span>{label}</span>
            {category === id && <Check size={15} />}
          </button>
        ))}
      </nav>
    </aside>
  );
}

function BenchmarkRanking({ label }: { label: string }) {
  return (
    <div
      className="evaluation-table"
      role="region"
      aria-label="评测排名表格，可滚动"
      tabIndex={0}
    >
      <Table aria-label={`${label}评测结果占位`}>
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
                  {name}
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
  return (
    <div className="benchmark-pending">
      {children}
      <div className="benchmark-pending-overlay">
        <div className="benchmark-pending-message" role="status">
          <Database size={20} aria-hidden="true" />
          <span>待更新评测结果</span>
          {search && <small>暂无“{search}”的评测记录</small>}
        </div>
      </div>
    </div>
  );
}

export function BenchmarkPage() {
  const [axis, setAxis] = useState("time");
  const [view, setView] = useState("rank");
  const [category, setCategory] = useState("overall");
  const [filters, setFilters] = useState(true);
  const [search, setSearch] = useState("");
  const selected = categories.find((c) => c.id === category)!;
  const Icon = selected.icon;
  return (
    <div className="evaluation-page">
      <header className="portal-page-heading">
        <h1 tabIndex={-1}>面向复杂网络与防御对抗的 Agent 能力评测</h1>
        <p>
          在统一场景与评测条件下，衡量 Agent
          的任务表现、执行效率与资源成本，为模型和策略的比较提供依据。
        </p>
      </header>
      <section
        className={`evaluation-workspace${filters ? "" : " filters-collapsed"}`}
        aria-label="Agent 评测榜单"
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
                <FeatureIcon
                  icon={Icon}
                  tone={categoryTones[category]}
                  compact
                />
                {selected.label}
              </span>
            </div>
            <p>{selected.description}</p>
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
              {filters ? "隐藏筛选" : "显示筛选"}
            </Button>
            <div className="evaluation-search">
              <label htmlFor="evaluation-search" className="sr-only">
                搜索 Agent 或模型
              </label>
              <Search size={15} aria-hidden="true" />
              <Input
                id="evaluation-search"
                placeholder="搜索"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
              />
            </div>
          </div>
          <div className="benchmark-results">
            {view === "rank" ? (
              <PendingResults search={search}>
                <BenchmarkRanking label={selected.label} />
              </PendingResults>
            ) : (
              <figure
                className="evaluation-pareto"
                aria-label={`${selected.label} Pareto 结果占位`}
              >
                <div className="pareto-controls">
                  <span className="pareto-y-label">任务完成率 ↑</span>
                  <ToggleGroup
                    aria-label="Pareto 横轴"
                    value={[axis]}
                    onValueChange={(values) => {
                      if (values[0]) setAxis(values[0]);
                    }}
                    variant="outline"
                    size="sm"
                  >
                    <ToggleGroupItem value="time" aria-label="横轴：耗时">
                      耗时
                    </ToggleGroupItem>
                    <ToggleGroupItem value="cost" aria-label="横轴：成本">
                      成本
                    </ToggleGroupItem>
                  </ToggleGroup>
                </div>
                <PendingResults search={search}>
                  <div className="pareto-plot">
                    <div className="pareto-placeholder" aria-hidden="true">
                      <Skeleton className="h-3 w-32" />
                      <Skeleton className="h-2 w-44" />
                    </div>
                  </div>
                </PendingResults>
                <figcaption>
                  <span>{axis === "time" ? "耗时" : "成本"} →</span>
                  <p>
                    对比任务完成率与{axis === "time" ? "耗时" : "成本"}
                    ，越靠左上越优。
                  </p>
                </figcaption>
              </figure>
            )}
          </div>
        </div>
      </section>
    </div>
  );
}
