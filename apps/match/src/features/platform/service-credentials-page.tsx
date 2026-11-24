import { useState } from "react";
import { useSearchParams } from "react-router-dom";
import { useAuthSession } from "../auth/session";
import { useResource } from "../../hooks/use-resource";
import { adminApi } from "../../lib/api";
import { UserError, errorMessage } from "../../lib/errors";
import { Page, ResourceState, Choice, CopyValue } from "../../components/page";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Card, CardHeader, CardTitle, CardContent } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
} from "@/components/ui/dialog";
import type { ColumnDef } from "@tanstack/react-table";
import { CursorPagination, DataTable } from "../../components/data-table";
import type { CampaignList } from "../../types";

interface ServiceCredential {
  id: string;
  name: string;
  subject_id: string;
  campaign_id: string;
  issuer_id: string;
  scopes: string[];
  expires_at: string;
  status: string;
}
// B 榜发布方必须与评分凭据的服务身份逐字相同，所以身份只允许英文标识。
const SERVICE_IDENTITY = /^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/;

export function ServiceCredentialsPage() {
  const auth = useAuthSession();
  const [params, setParams] = useSearchParams();
  const campaign = params.get("campaign") ?? "";
  return (
    <ServiceCredentialContent
      key={`${auth.user?.id}:${campaign}`}
      campaign={campaign}
      superAdmin={auth.user?.role === "super_admin"}
      onCampaign={(id) => setParams(id ? { campaign: id } : {})}
    />
  );
}
function ServiceCredentialContent({
  campaign,
  superAdmin,
  onCampaign,
}: {
  campaign: string;
  superAdmin: boolean;
  onCampaign: (id: string) => void;
}) {
  const campaigns = useResource("service-credential-campaigns", () =>
    adminApi.get<CampaignList>("/v1/campaigns"),
  );
  const [cursors, setCursors] = useState<string[]>([""]);
  const after = cursors[cursors.length - 1] ?? "";
  const allowed = superAdmin || !!campaign;
  const list = useResource(
    `managed-services:${campaign}:${after}:${allowed}`,
    () =>
      allowed
        ? adminApi.get<{ credentials: ServiceCredential[]; next?: string }>(
            `/v1/platform/service-credentials?campaign_id=${encodeURIComponent(campaign)}&after=${encodeURIComponent(after)}&limit=50`,
          )
        : Promise.resolve({ credentials: [] }),
  );
  const [name, setName] = useState("");
  const [service, setService] = useState("");
  const [scope, setScope] = useState(
    campaign ? "analysis:observations:read" : "scenario:read",
  );
  const [days, setDays] = useState("7");
  const [secret, setSecret] = useState("");
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [revoking, setRevoking] = useState<ServiceCredential | null>(null);
  const [reason, setReason] = useState("");
  const columns: ColumnDef<ServiceCredential>[] = [
    { id: "name", header: "名称", cell: ({ row }) => row.original.name },
    {
      id: "service",
      header: "服务 / 范围",
      cell: ({ row }) => (
        <div className="flex flex-col whitespace-normal">
          <span>{row.original.subject_id}</span>
          <span className="text-xs text-muted-foreground">
            {row.original.campaign_id || "全局"}
          </span>
        </div>
      ),
    },
    {
      id: "scopes",
      header: "权限",
      cell: ({ row }) => (
        <span className="whitespace-normal text-xs">
          {row.original.scopes.join(", ")}
        </span>
      ),
    },
    {
      id: "issuer",
      header: "签发者",
      cell: ({ row }) => <span>{row.original.issuer_id}</span>,
    },
    {
      id: "status",
      header: "状态 / 到期",
      cell: ({ row }) => (
        <div className="flex flex-col">
          <span>{row.original.status}</span>
          <span className="text-xs text-muted-foreground">
            {new Date(row.original.expires_at).toLocaleString()}
          </span>
        </div>
      ),
    },
    {
      id: "actions",
      header: () => <span className="sr-only">操作</span>,
      cell: ({ row }) => (
        <Button
          variant="outline"
          size="sm"
          disabled={pending || row.original.status === "revoked"}
          onClick={() => {
            setRevoking(row.original);
            setReason("");
          }}
        >
          撤销
        </Button>
      ),
    },
  ];
  async function issue() {
    setPending(true);
    setError("");
    try {
      if (!SERVICE_IDENTITY.test(service.trim()))
        throw new UserError(
          "服务身份只能是英文标识（字母、数字、- 和 _，如 detection 或 scorer），不要附带说明文字",
        );
      const n = Number(days);
      if (
        !name.trim() ||
        !service.trim() ||
        !Number.isInteger(n) ||
        n < 1 ||
        n > 30
      )
        throw new UserError("请填写名称、服务身份和 1–30 天有效期");
      const result = await adminApi.post<{ token: string }>("/v1/credentials", {
        name,
        service: service.trim(),
        campaign_id: campaign,
        scopes: scope.split(","),
        expires_at: new Date(Date.now() + n * 86400000).toISOString(),
      });
      setSecret(result.token);
      list.refresh();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setPending(false);
    }
  }
  async function revoke() {
    if (!revoking || !reason.trim()) return;
    setPending(true);
    setError("");
    try {
      await adminApi.post(
        `/v1/platform/service-credentials/${encodeURIComponent(revoking.id)}/revoke`,
        { reason },
      );
      setRevoking(null);
      setReason("");
      list.refresh();
    } catch (e) {
      setError(errorMessage(e));
    } finally {
      setPending(false);
    }
  }
  return (
    <Page
      title="服务凭据"
      description="管理员管理比赛服务；超级管理员管理全局服务。原文仅在签发时显示，轮换请先部署新凭据再撤销旧凭据。"
    >
      <ResourceState resource={campaigns}>
        <Choice
          label="比赛范围"
          value={campaign}
          onChange={onCampaign}
          options={[
            {
              value: "",
              label: superAdmin ? "全部服务（签发为全局）" : "请选择比赛",
            },
            ...(campaigns.data?.campaigns ?? []).map((c) => ({
              value: c.id,
              label: c.name || c.id,
            })),
          ]}
        />
      </ResourceState>
      {error && (
        <p role="alert" className="text-destructive">
          {error}
        </p>
      )}
      {allowed && (
        <Card>
          <CardHeader>
            <CardTitle>签发服务凭据</CardTitle>
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            <Input
              aria-label="凭据名称"
              placeholder="凭据名称"
              value={name}
              onChange={(e) => setName(e.target.value)}
              maxLength={80}
            />
            <Input
              aria-label="服务身份"
              placeholder="服务身份，如 detection 或 scorer"
              value={service}
              onChange={(e) => setService(e.target.value)}
              maxLength={80}
            />
            <Choice
              label="授权用途"
              value={scope}
              onChange={setScope}
              options={
                campaign
                  ? [
                      {
                        value: "analysis:observations:read",
                        label:
                          "检测服务：本场保留遥测只读（含历史、退休和 admin-only）",
                      },
                      {
                        value: "scoring:read,scoring:adjustment:write",
                        label: "评分服务：读取本场 B 榜数据并发布扣减",
                      },
                    ]
                  : [
                      { value: "scenario:read", label: "全局赛题只读" },
                      { value: "scenario:publish", label: "全局赛题发布" },
                    ]
              }
            />
            <Input
              aria-label="有效天数"
              type="number"
              min={1}
              max={30}
              value={days}
              onChange={(e) => setDays(e.target.value)}
            />
            <Button disabled={pending} onClick={issue}>
              签发
            </Button>
          </CardContent>
        </Card>
      )}
      <ResourceState resource={list}>
        {!allowed ? (
          <p>请选择需要管理的比赛。</p>
        ) : (
          <div className="flex flex-col gap-3">
            {list.data?.credentials.length === 0 && <p>此范围暂无服务凭据。</p>}
            {list.data && list.data.credentials.length > 0 && (
              <DataTable
                columns={columns}
                data={list.data.credentials}
                getRowId={(c) => c.id}
                pagination="none"
                minTableWidth={720}
                label="服务凭据"
              />
            )}
            <CursorPagination
              label="服务凭据分页"
              page={cursors.length}
              hasNext={!!list.data?.next}
              onPrevious={() => setCursors((c) => c.slice(0, -1))}
              onNext={() => setCursors((c) => [...c, list.data?.next ?? ""])}
              onLatest={() => setCursors([""])}
              summary={
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => list.refresh()}
                >
                  刷新
                </Button>
              }
            />
          </div>
        )}
      </ResourceState>
      <Dialog
        open={!!secret}
        onOpenChange={(open) => {
          if (!open) setSecret("");
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>保存新凭据</DialogTitle>
            <DialogDescription>
              只显示一次。请保存到服务的私有配置，不放入仓库或日志。关闭后无法恢复原文。
            </DialogDescription>
          </DialogHeader>
          <CopyValue value={secret} label="复制新凭据" />
        </DialogContent>
      </Dialog>
      <Dialog
        open={!!revoking}
        onOpenChange={(open) => {
          if (!open && !pending) setRevoking(null);
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>撤销服务凭据</DialogTitle>
            <DialogDescription>
              该凭据将不能发起新的授权请求，已完成操作不会回滚。此操作不重置队伍登录或网络接入。
            </DialogDescription>
          </DialogHeader>
          <Input
            aria-label="撤销原因"
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            maxLength={500}
          />
          <Button disabled={pending || !reason.trim()} onClick={revoke}>
            确认撤销
          </Button>
        </DialogContent>
      </Dialog>
    </Page>
  );
}
