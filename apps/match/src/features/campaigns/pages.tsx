import { OpenCampaignDialog } from "./open-dialog";
import { ActionConfirmation } from "../../components/action-confirmation";
import { useMemo, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { Plus, MoreHorizontal, LoaderCircle } from "lucide-react";
import { adminApi } from "../../lib/api";
import { useResource } from "../../hooks/use-resource";
import type {
  CampaignList,
  AssignmentList,
  ScenarioDetail,
  CampaignScenario,
} from "../../types";
import { CAMPAIGN_STATE, fmtTime } from "../../lib/format";
import {
  Page,
  LinkButton,
  ResourceState,
  Refresh,
  Confirm,
} from "../../components/page";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { DataTable } from "../../components/data-table";

import type { ColumnDef } from "@tanstack/react-table";

import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetDescription,
} from "@/components/ui/sheet";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { campaignUrl, useCampaign } from "./context";
import { notify } from "../../lib/notify";
import { ReleaseControl } from "./release-control";
import { ScenarioRetireDialog } from "./scenario-retire-dialog";
import { CampaignScenarioImportDialog } from "./scenario-import-dialog";
import { ArchiveExportDialog } from "./archive-export-dialog";

const archiveDescription =
  "归档后不能重新开赛，接入将撤销，运行资源异步清理。成绩、事件与观测历史保留；只有清理完成才表示资源已释放。";

export function CampaignListPage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const showArchived = searchParams.get("show_archived") === "1";
  const [archiving, setArchiving] =
    useState<CampaignList["campaigns"][number]>();
  const [exportCampaignID, setExportCampaignID] = useState<string | null>(null);
  const resource = useResource(
    "campaigns",
    () => adminApi.get<CampaignList>("/v1/campaigns"),
    15000,
  );
  const visibleCampaigns = useMemo(
    () =>
      (resource.data?.campaigns ?? []).filter(
        (campaign) => showArchived || campaign.state !== "archived",
      ),
    [resource.data, showArchived],
  );
  const archivedCount =
    resource.data?.campaigns.filter((campaign) => campaign.state === "archived")
      .length ?? 0;
  const [opening, setOpening] = useState<{ id: string; name: string }>();
  const refresh = resource.refresh;
  const columns = useMemo<
    ColumnDef<CampaignList["campaigns"][number], unknown>[]
  >(
    () => [
      {
        accessorKey: "name",
        header: "比赛",
        cell: ({ row }) => (
          <div>
            <Link
              className="font-medium hover:underline"
              to={campaignUrl(row.original.id)}
            >
              {row.original.name}
            </Link>
            <p className="text-xs text-muted-foreground">{row.original.id}</p>
          </div>
        ),
      },
      {
        accessorKey: "state",
        header: "状态",
        cell: ({ row }) => (
          <div className="flex flex-wrap gap-1">
            <Badge variant={CAMPAIGN_STATE[row.original.state]?.variant}>
              {CAMPAIGN_STATE[row.original.state]?.label ?? row.original.state}
            </Badge>
            {row.original.state === "archived" && (
              <Badge
                variant={
                  row.original.cleanup_state === "complete" ? "ok" : "warn"
                }
              >
                {row.original.cleanup_state === "complete"
                  ? "资源已清理"
                  : "资源清理中"}
              </Badge>
            )}
          </div>
        ),
      },
      {
        accessorKey: "window_open_at",
        header: "比赛时间",
        cell: ({ row }) => (
          <div className="text-sm">
            {fmtTime(row.original.window_open_at)}
            <p className="text-muted-foreground">
              至 {fmtTime(row.original.window_close_at)}
            </p>
          </div>
        ),
      },
      {
        id: "actions",
        header: "更多",
        cell: ({ row }) => (
          <DropdownMenu>
            <DropdownMenuTrigger
              aria-label={`${row.original.name}的更多操作`}
              render={<Button variant="ghost" size="icon" />}
            >
              <MoreHorizontal />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
              <DropdownMenuGroup>
                <DropdownMenuItem
                  disabled={row.original.state !== "committed"}
                  onClick={() =>
                    setOpening({ id: row.original.id, name: row.original.name })
                  }
                >
                  开赛
                </DropdownMenuItem>
                <DropdownMenuItem
                  disabled={
                    !["committed", "open", "closed"].includes(
                      row.original.state,
                    )
                  }
                  onClick={() => setArchiving(row.original)}
                >
                  归档
                </DropdownMenuItem>
                <DropdownMenuItem
                  disabled={
                    row.original.state !== "archived" ||
                    row.original.cleanup_state !== "complete"
                  }
                  onClick={() => setExportCampaignID(row.original.id)}
                >
                  导出归档
                </DropdownMenuItem>
              </DropdownMenuGroup>
            </DropdownMenuContent>
          </DropdownMenu>
        ),
      },
    ],
    [],
  );

  return (
    <Page
      title="比赛"
      description="从这里进入一场比赛，完成筹备、观察运行状态或回顾成绩。"
      actions={
        <>
          <Button
            variant="outline"
            aria-pressed={showArchived}
            onClick={() => {
              const next = new URLSearchParams(searchParams);
              if (showArchived) next.delete("show_archived");
              else next.set("show_archived", "1");
              setSearchParams(next, { replace: true });
            }}
          >
            {showArchived ? "隐藏已归档" : `显示已归档（${archivedCount}）`}
          </Button>
          <LinkButton to="/admin/campaigns/new">
            <Plus data-icon="inline-start" />
            新建比赛
          </LinkButton>
        </>
      }
    >
      <Refresh resource={resource} />
      <ResourceState resource={resource}>
        <p className="mb-3 text-sm text-muted-foreground">
          {showArchived
            ? "已显示归档比赛，成绩、日志和历史记录均保留。"
            : `已隐藏 ${archivedCount} 场已归档比赛，成绩、日志和历史记录均保留。`}
        </p>
        <DataTable<CampaignList["campaigns"][number], unknown>
          key={showArchived ? "all-campaigns" : "current-campaigns"}
          data={visibleCampaigns}
          getRowId={(row) => row.id}
          filters={[
            { id: "name", label: "比赛", placeholder: "搜索比赛名称" },
            {
              id: "state",
              label: "状态",
              options: Object.entries(CAMPAIGN_STATE)
                .filter(([value]) => showArchived || value !== "archived")
                .map(([value, s]) => ({ value, label: s.label })),
            },
          ]}
          emptyTitle={showArchived ? "暂无比赛" : "暂无未归档比赛"}
          columns={columns}
        />
      </ResourceState>
      {archiving && (
        <ActionConfirmation
          title={`归档 ${archiving.name}？`}
          description={archiveDescription}
          onClose={() => setArchiving(undefined)}
          action={async () => {
            await adminApi.post(
              `/v1/campaigns/${encodeURIComponent(archiving.id)}/archive`,
            );
            resource.refresh();
            notify("归档已受理");
          }}
        />
      )}
      {opening && (
        <OpenCampaignDialog
          {...opening}
          onClose={() => setOpening(undefined)}
          onOpened={refresh}
        />
      )}
      <ArchiveExportDialog
        key={exportCampaignID ?? "closed"}
        campaignID={exportCampaignID}
        onClose={() => setExportCampaignID(null)}
      />
    </Page>
  );
}
export function OverviewPage() {
  const { campaign: c, refresh } = useCampaign();
  const [opening, setOpening] = useState(false);
  const resource = useResource(
    `assignments:${c.id}`,
    () =>
      adminApi.get<AssignmentList>(
        `/v1/campaigns/${encodeURIComponent(c.id)}/assignments`,
      ),
    15000,
  );
  async function act(action: string) {
    await adminApi.post(`/v1/campaigns/${encodeURIComponent(c.id)}/${action}`);
    notify(action === "open" ? "开赛已受理，环境正在准备" : "归档已受理");
    refresh();
    resource.refresh();
  }
  return (
    <Page
      title="比赛概览"
      description={`${c.name} · ${c.id}`}
      actions={
        <>
          {opening && (
            <OpenCampaignDialog
              id={c.id}
              name={c.name}
              onClose={() => setOpening(false)}
              onOpened={() => {
                refresh();
                resource.refresh();
              }}
            />
          )}
          <Badge
            variant={
              (CAMPAIGN_STATE[c.state] ?? { variant: "info" as const }).variant
            }
          >
            {
              (CAMPAIGN_STATE[c.state] ?? { label: c.state || "未知状态" })
                .label
            }
          </Badge>
          {c.state === "committed" && (
            <Button onClick={() => setOpening(true)}>开赛</Button>
          )}{" "}
          {["open", "committed", "closed"].includes(c.state) && (
            <Confirm
              label="归档比赛"
              title={`归档 ${c.name}？`}
              description={archiveDescription}
              destructive
              action={() => act("archive")}
            />
          )}
        </>
      }
    >
      <div />
    </Page>
  );
}
export function ChallengePage() {
  const { campaign, refresh } = useCampaign();
  const [importOpen, setImportOpen] = useState(false);
  const [removing, setRemoving] = useState<CampaignScenario>();
  const editable = ["committed", "open"].includes(campaign.state);
  const [revision, setRevision] = useState<string>();
  const scenarios = [
    ...campaign.scenarios.map((s) => ({ ...s, cleaning: false })),
    ...(campaign.retired_scenarios ?? [])
      .filter((s) => s.cleanup_state === "pending")
      .map((s) => ({ ...s, cleaning: true })),
  ].sort((a, b) => (a.ordinal ?? 0) - (b.ordinal ?? 0));
  const columns = useMemo<ColumnDef<(typeof scenarios)[number], unknown>[]>(
    () => [
      { accessorKey: "display_name", header: "赛题" },
      {
        accessorKey: "revision_id",
        header: "版本",
        cell: ({ row }) => (
          <span className="font-mono text-xs text-muted-foreground">
            {row.original.revision_id}
          </span>
        ),
      },
      {
        id: "actions",
        header: "操作",
        cell: ({ row }) => (
          <div className="flex items-center gap-2">
            <Button
              variant="outline"
              size="sm"
              onClick={() => setRevision(row.original.revision_id)}
            >
              预览题面
            </Button>
            {row.original.cleaning ? (
              <span
                role="status"
                className="inline-flex items-center gap-1.5 text-sm text-muted-foreground"
              >
                <LoaderCircle
                  className="size-3.5 animate-spin"
                  aria-hidden="true"
                />
                移除中…
              </span>
            ) : (
              editable && (
                <Button
                  variant="destructive"
                  size="sm"
                  disabled={campaign.scenarios.length <= 1}
                  onClick={() => setRemoving(row.original)}
                >
                  {campaign.mode === "adversarial" ? "从比赛移除" : "移除赛题"}
                </Button>
              )
            )}
          </div>
        ),
      },
    ],
    [editable, campaign.mode, campaign.scenarios.length],
  );

  return (
    <Page
      title="赛题"
      actions={
        <Button disabled={!editable} onClick={() => setImportOpen(true)}>
          导入赛题
        </Button>
      }
    >
      <DataTable
        data={scenarios}
        getRowId={(row) => row.revision_id}
        emptyTitle="暂无赛题"
        columns={columns}
      />
      <ReleaseControl key={campaign.id} campaign={campaign} refresh={refresh} />
      {importOpen && (
        <CampaignScenarioImportDialog
          existing={campaign.scenarios}
          onClose={() => setImportOpen(false)}
          onImport={() => {
            refresh();
            setImportOpen(false);
            notify(
              campaign.mode === "adversarial"
                ? "赛题已导入比赛，请到对局页添加赛题环境"
                : "导入成功，新增环境保持休眠",
            );
          }}
        />
      )}
      {removing && (
        <ScenarioRetireDialog
          scenario={removing}
          onClose={() => setRemoving(undefined)}
          onRemoved={() => {
            refresh();
            setRemoving(undefined);
            notify("正在移除赛题");
          }}
        />
      )}
      <Sheet
        open={!!revision}
        onOpenChange={(v) => !v && setRevision(undefined)}
      >
        <SheetContent className="overflow-y-auto sm:max-w-xl">
          <SheetHeader>
            <SheetTitle>题面预览</SheetTitle>
            <SheetDescription>管理员可检查各披露档位的内容。</SheetDescription>
          </SheetHeader>
          {revision && <ScenarioPreview revision={revision} />}
        </SheetContent>
      </Sheet>
    </Page>
  );
}
export function ScenarioPreview({ revision }: { revision: string }) {
  const r = useResource(`scenario:${revision}`, () =>
    adminApi.get<ScenarioDetail>(
      `/v1/scenarios/${encodeURIComponent(revision)}`,
    ),
  );
  return (
    <div className="p-5">
      <ResourceState resource={r}>
        {r.data && (
          <div className="flex flex-col gap-6">
            <h2 className="text-lg font-semibold">{r.data.name}</h2>
            <p className="whitespace-pre-wrap text-sm leading-7">
              {r.data.description}
            </p>
            {[
              ["基础提示", r.data.task_low],
              ["适量提示", r.data.task_mid],
              ["详细提示", r.data.task_high],
            ]
              .filter(([, text]) => text)
              .map(([label, text]) => (
                <section key={label}>
                  <h3 className="mb-3 font-medium">{label}</h3>
                  <div className="task-prose">{text}</div>
                </section>
              ))}
          </div>
        )}
      </ResourceState>
    </div>
  );
}
