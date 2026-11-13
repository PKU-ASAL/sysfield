import { ActionConfirmation } from "../../components/action-confirmation";
import { CopyValue } from "../../components/page";
import { useState } from "react";
import { useAuthSession } from "../auth/session";
import { useResource } from "../../hooks/use-resource";
import { adminApi } from "../../lib/api";
import { Failure, Page, ResourceState } from "../../components/page";
import { DataTable, sortableColumn } from "../../components/data-table";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
} from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

interface AdminRow {
  student_id: string;
  status: string;
  created_at: string;
}
export function AdminManagementPage() {
  const auth = useAuthSession();
  return auth.user?.role === "super_admin" || auth.user?.role === "admin" ? (
    <AdminManagementContent
      key={auth.user.id}
      isSuperAdmin={auth.user.role === "super_admin"}
      oidc={auth.mode !== "local"}
      registrationEnabled={auth.local_registration_enabled === true}
    />
  ) : (
    <Page title="用户管理" description="管理员授权由超级管理员维护。">
      <p className="text-sm text-muted-foreground">
        当前账号可以管理比赛，不能邀请或撤销管理员。
      </p>
    </Page>
  );
}
interface UserRow {
  id: string;
  student_id?: string;
  name: string;
  email: string;
  role: string;
  status: "pending" | "approved" | "suspended";
}
function AdminManagementContent({
  isSuperAdmin,
  oidc,
  registrationEnabled,
}: {
  isSuperAdmin: boolean;
  oidc: boolean;
  registrationEnabled: boolean;
}) {
  const admins = useResource(`platform-admins:${isSuperAdmin}:${oidc}`, () =>
    isSuperAdmin && oidc
      ? adminApi.get<{ admins: AdminRow[] }>("/v1/platform/admins")
      : Promise.resolve({ admins: [] }),
  );
  const users = useResource("platform-users", () =>
    adminApi.get<{ users: UserRow[] }>("/v1/platform/users"),
  );
  const [registrationInvite, setRegistrationInvite] = useState<{
    invitation: string;
    expires_at: string;
  }>();
  const [changingUser, setChangingUser] = useState<UserRow>();
  const [studentID, setStudentID] = useState("");
  const [error, setError] = useState<Error>();
  const [pending, setPending] = useState(false);
  async function invite() {
    setPending(true);
    setError(undefined);
    try {
      await adminApi.post("/v1/platform/admins", {
        student_id: studentID.trim(),
      });
      setStudentID("");
      admins.refresh();
    } catch (e) {
      setError(e instanceof Error ? e : new Error(String(e)));
    } finally {
      setPending(false);
    }
  }
  return (
    <Page title="用户管理">
      <Card>
        <CardHeader>
          <CardTitle>平台注册邀请码</CardTitle>
          <CardDescription>
            单次使用，24 小时有效；用于批准新账号，不是比赛码。
            {!registrationEnabled &&
              "当前自助注册已关闭，注册邀请码暂不可核销；队伍激活邀请不受影响。"}
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <Button
            disabled={pending}
            onClick={async () => {
              setPending(true);
              setError(undefined);
              setRegistrationInvite(undefined);
              try {
                setRegistrationInvite(
                  await adminApi.post<{
                    invitation: string;
                    expires_at: string;
                  }>("/v1/platform/registration-invitations"),
                );
              } catch (cause) {
                setError(
                  cause instanceof Error ? cause : new Error(String(cause)),
                );
              } finally {
                setPending(false);
              }
            }}
          >
            生成注册邀请码
          </Button>
          {registrationInvite && (
            <>
              <CopyValue
                value={registrationInvite.invitation}
                label="复制注册邀请码"
              />
              <p className="text-sm">
                有效期至{" "}
                {new Date(registrationInvite.expires_at).toLocaleString(
                  "zh-CN",
                )}
                ，请先复制保存；刷新或离开页面后无法重新查看原文。
              </p>
            </>
          )}
        </CardContent>
      </Card>
      <h2 className="mb-3 text-lg font-semibold">账户审批</h2>
      <ResourceState resource={users}>
        <DataTable<UserRow, unknown>
          data={users.data?.users ?? []}
          filters={[{ id: "name", label: "姓名", placeholder: "搜索姓名" }]}
          emptyTitle="暂无用户"
          columns={[
            { accessorKey: "name", header: "姓名" },
            { accessorKey: "student_id", header: "学号" },
            { accessorKey: "role", header: "角色" },
            {
              accessorKey: "status",
              header: "状态",
              cell: ({ row }) =>
                ({
                  pending: "待审批",
                  approved: "已批准",
                  suspended: "已暂停",
                })[row.original.status],
            },
            {
              id: "approval",
              header: "操作",
              cell: ({ row }) =>
                row.original.role === "contestant" && (
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={pending}
                    onClick={() => setChangingUser(row.original)}
                  >
                    {row.original.status === "approved" ? "暂停" : "批准"}
                  </Button>
                ),
            },
          ]}
        />
      </ResourceState>
      {changingUser && (
        <ActionConfirmation
          title={`${changingUser.status === "approved" ? "暂停" : "批准"} ${changingUser.name || changingUser.id}？`}
          description={
            changingUser.status === "approved"
              ? "已批准 → 已暂停。该账号的浏览器比赛权限和用户凭据将立即失效；历史记录保留。"
              : `${changingUser.status === "pending" ? "待审批" : "已暂停"} → 已批准。该账号将恢复报名与授权范围内的比赛访问。`
          }
          onClose={() => setChangingUser(undefined)}
          action={async () => {
            await adminApi.patch(
              `/v1/platform/users/${encodeURIComponent(changingUser.id)}/status`,
              {
                status:
                  changingUser.status === "approved" ? "suspended" : "approved",
              },
            );
            users.refresh();
          }}
        />
      )}
      {error && <Failure error={error} />}
      {isSuperAdmin && oidc && (
        <>
          <h2 className="mb-3 mt-8 text-lg font-semibold">管理员邀请</h2>
          <Card>
            <CardHeader>
              <CardTitle>邀请管理员</CardTitle>
              <CardDescription>
                普通管理员可以管理比赛，不能授权其他管理员。
              </CardDescription>
            </CardHeader>
            <CardContent>
              <form
                className="flex max-w-lg items-end gap-2"
                onSubmit={(e) => {
                  e.preventDefault();
                  void invite();
                }}
              >
                <div className="flex flex-1 flex-col gap-2">
                  <label
                    htmlFor="admin-student-id"
                    className="text-sm font-medium"
                  >
                    学号
                  </label>
                  <Input
                    id="admin-student-id"
                    value={studentID}
                    onChange={(e) => setStudentID(e.target.value)}
                    required
                    disabled={pending}
                  />
                </div>
                <Button type="submit" disabled={pending || !studentID.trim()}>
                  {pending ? "邀请中…" : "邀请"}
                </Button>
              </form>
            </CardContent>
          </Card>
          <ResourceState resource={admins}>
            <DataTable<AdminRow, unknown>
              data={admins.data?.admins ?? []}
              filters={[
                { id: "student_id", label: "学号", placeholder: "搜索学号" },
              ]}
              emptyTitle="暂无管理员邀请"
              columns={[
                {
                  accessorKey: "student_id",
                  header: sortableColumn<AdminRow>("学号"),
                  cell: ({ row }) => (
                    <span className="font-mono">{row.original.student_id}</span>
                  ),
                },
                {
                  accessorKey: "status",
                  header: "状态",
                  cell: ({ row }) => (
                    <Badge variant="secondary">
                      {{
                        pending: "待接受",
                        accepted: "已接受",
                        revoked: "已撤销",
                      }[row.original.status] ?? row.original.status}
                    </Badge>
                  ),
                },
                {
                  accessorKey: "created_at",
                  header: "邀请时间",
                  cell: ({ row }) =>
                    new Date(row.original.created_at).toLocaleString("zh-CN"),
                },
                {
                  id: "actions",
                  header: "操作",
                  cell: ({ row }) => (
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={pending || row.original.status === "revoked"}
                      onClick={async () => {
                        setPending(true);
                        setError(undefined);
                        try {
                          await adminApi.del(
                            `/v1/platform/admins/${encodeURIComponent(row.original.student_id)}`,
                          );
                          admins.refresh();
                        } catch (e) {
                          setError(
                            e instanceof Error ? e : new Error(String(e)),
                          );
                        } finally {
                          setPending(false);
                        }
                      }}
                    >
                      撤销
                    </Button>
                  ),
                },
              ]}
            />
          </ResourceState>
        </>
      )}
    </Page>
  );
}
