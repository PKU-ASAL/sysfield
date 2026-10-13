import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type ChangeEvent,
  type FormEvent,
} from "react";
import { Eye, FolderUp, Trash2 } from "lucide-react";
import { adminApi as api } from "../../lib/api";
import type {
  BuildCampaignRequest,
  BuildCampaignResult,
  PublishScenarioResult,
  RemoveScenariosResult,
  ScenarioDetail,
  ScenarioList,
} from "../../types";
import { shortRev, toISO, toLocalInputValue } from "../../lib/format";
import { cn } from "../../lib/utils";
import { notify } from "../../lib/notify";
import { Button, buttonVariants } from "../../components/ui/button";
import {
  Card,
  CardContent,
  CardHeader,
  CardTitle,
} from "../../components/ui/card";
import { Input } from "../../components/ui/input";
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "../../components/ui/field";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "../../components/ui/select";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "../../components/ui/dialog";
import { Alert, AlertDescription, AlertTitle } from "../../components/ui/alert";

export default function BuildView({
  onDone,
  onBack,
}: {
  onDone: (campaignId: string) => void;
  onBack: () => void;
}) {
  const [scenarios, setScenarios] = useState<ScenarioList["scenarios"]>([]);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [name, setName] = useState("");
  const [disclosure, setDisclosure] = useState("low");
  const [mode, setMode] = useState<"offensive" | "adversarial">("offensive");
  const [resetMax, setResetMax] = useState(0);
  const [resetCooldown, setResetCooldown] = useState(0);
  const [maxTeams, setMaxTeams] = useState(10);
  const [windowOpen, setWindowOpen] = useState(() =>
    toLocalInputValue(new Date(Date.now() + 5 * 60 * 1000)),
  );
  const [windowClose, setWindowClose] = useState(() =>
    toLocalInputValue(new Date(Date.now() + 3 * 60 * 60 * 1000)),
  );
  const [submitting, setSubmitting] = useState(false);
  const [detail, setDetail] = useState<ScenarioDetail | null>(null);
  const [loadingScenarios, setLoadingScenarios] = useState(true);
  const [scenarioError, setScenarioError] = useState<Error>();
  const listRequest = useRef({ version: 0 });
  const detailRequest = useRef(0);
  const [importOpen, setImportOpen] = useState(false);
  const [removeOpen, setRemoveOpen] = useState(false);

  const loadScenarios = useCallback(async (selectRevision?: string) => {
    const requests = listRequest.current;
    const request = ++requests.version;
    setLoadingScenarios(true);
    setScenarioError(undefined);
    try {
      const data = await api.get<ScenarioList>("/v1/scenarios");
      if (request !== requests.version) return;
      const next = data.scenarios || [];
      setScenarios(next);
      if (
        selectRevision &&
        next.some((s) => s.revision_id === selectRevision)
      ) {
        setSelected((current) => new Set(current).add(selectRevision));
      }
    } catch (e) {
      if (request !== requests.version) return;
      const error = e instanceof Error ? e : new Error(String(e));
      setScenarioError(error);
      throw error;
    } finally {
      if (request === requests.version) setLoadingScenarios(false);
    }
  }, []);

  async function viewDetail(revisionId: string) {
    const request = ++detailRequest.current;
    try {
      const next = await api.get<ScenarioDetail>(
        `/v1/scenarios/${encodeURIComponent(revisionId)}`,
      );
      if (request === detailRequest.current) setDetail(next);
    } catch (e) {
      if (request === detailRequest.current)
        notify(
          `加载题面失败: ${e instanceof Error ? e.message : String(e)}`,
          "error",
        );
    }
  }

  useEffect(() => {
    void loadScenarios().catch(() => {});
    const requests = listRequest.current;
    const details = detailRequest;
    return () => {
      requests.version++;
      details.current++;
    };
  }, [loadScenarios]);

  async function scenarioPublished(revisionId: string) {
    await loadScenarios(revisionId);
  }

  async function removeScenarios(revisionIds: string[]) {
    const result = await api.del<RemoveScenariosResult>("/v1/scenarios", {
      revision_ids: revisionIds,
    });
    const removed = new Set(result.removed);
    setScenarios((current) =>
      current.filter((scenario) => !removed.has(scenario.revision_id)),
    );
    setSelected((current) => {
      const next = new Set(current);
      for (const revisionId of removed) next.delete(revisionId);
      return next;
    });
    try {
      await loadScenarios();
    } catch (e) {
      notify(
        `赛题已移除，但列表刷新失败: ${e instanceof Error ? e.message : String(e)}`,
        "error",
      );
    }
    notify(`已移除 ${removed.size} 个赛题`);
  }

  function toggle(revisionId: string) {
    setSelected((prev) => {
      const next = new Set(prev);
      if (next.has(revisionId)) next.delete(revisionId);
      else next.add(revisionId);
      return next;
    });
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    const chosen = scenarios
      .filter((s) => selected.has(s.revision_id))
      .map((s) => ({
        revision_id: s.revision_id,
        display_name: s.name || s.revision_id,
      }));

    if (chosen.length === 0) {
      notify("请至少勾选一个赛题", "error");
      return;
    }

    const body: BuildCampaignRequest = {
      name: name.trim(),
      disclosure,
      mode,
      max_teams: maxTeams,
      reset_max: resetMax,
      reset_cooldown_seconds: resetCooldown,
      scenarios: chosen,
      window_open_at: toISO(windowOpen),
      window_close_at: toISO(windowClose),
    };

    setSubmitting(true);
    try {
      const res = await api.post<BuildCampaignResult>("/v1/campaigns", body);
      notify(
        res.scoring_sync_error ??
          `建赛成功：${res.campaign_id}，请继续添加队伍`,
        res.scoring_sync_error ? "error" : "ok",
      );
      onDone(res.campaign_id);
    } catch (e) {
      notify(
        `建赛失败: ${e instanceof Error ? e.message : String(e)}`,
        "error",
      );
    } finally {
      setSubmitting(false);
    }
  }

  const scenariosToRemove = scenarios.filter((scenario) =>
    selected.has(scenario.revision_id),
  );

  return (
    <Card>
      <CardHeader className="flex flex-row items-center justify-between gap-2">
        <CardTitle>新建比赛</CardTitle>
        <Button size="sm" variant="outline" onClick={onBack}>
          返回列表
        </Button>
      </CardHeader>
      <CardContent>
        <form onSubmit={submit} className="flex flex-col gap-4">
          <FieldGroup className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <Field>
              <FieldLabel htmlFor="f-name">名称</FieldLabel>
              <Input
                id="f-name"
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder="如 L1 联测"
                required
              />
              <FieldDescription>
                资源标识由系统生成，名称仅用于展示。
              </FieldDescription>
            </Field>
            <Field>
              <FieldLabel htmlFor="f-mode">比赛模式</FieldLabel>
              <Select
                value={mode}
                onValueChange={(v) => setMode(v as "offensive" | "adversarial")}
              >
                <SelectTrigger id="f-mode" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="offensive">
                      offensive — 红队攻击，蓝队可只读观测
                    </SelectItem>
                    <SelectItem value="adversarial">
                      adversarial — 一红一蓝共享环境
                    </SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
              <FieldDescription>
                模式在提交后冻结；adversarial 对局需由管理员配对红蓝队伍。
              </FieldDescription>
            </Field>
            <Field>
              <FieldLabel htmlFor="f-disclosure">披露档位</FieldLabel>
              <Select
                value={disclosure}
                onValueChange={(v) => setDisclosure(v as string)}
              >
                <SelectTrigger id="f-disclosure" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="low">low — 几乎不给提示</SelectItem>
                    <SelectItem value="mid">mid — 中档提示</SelectItem>
                    <SelectItem value="high">high — 详细提示</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>
            <Field>
              <FieldLabel htmlFor="f-open">开赛时间</FieldLabel>
              <Input
                id="f-open"
                type="datetime-local"
                value={windowOpen}
                onChange={(e) => setWindowOpen(e.target.value)}
                required
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="f-close">结束时间</FieldLabel>
              <Input
                id="f-close"
                type="datetime-local"
                value={windowClose}
                onChange={(e) => setWindowClose(e.target.value)}
                required
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="reset-max">
                每个环境的选手重置次数
              </FieldLabel>
              <Input
                id="reset-max"
                type="number"
                min={0}
                max={10000}
                value={resetMax}
                onChange={(e) => setResetMax(Number(e.target.value))}
              />
              <FieldDescription>
                0
                表示禁用选手申请；对抗模式需管理员审批。开始执行后计一次，失败也计入。
              </FieldDescription>
            </Field>
            <Field>
              <FieldLabel htmlFor="reset-cooldown">
                重置冷却时间（秒）
              </FieldLabel>
              <Input
                id="reset-cooldown"
                type="number"
                min={0}
                max={31536000}
                value={resetCooldown}
                onChange={(e) => setResetCooldown(Number(e.target.value))}
              />
              <FieldDescription>
                从上次开始执行计算，提交比赛后冻结。
              </FieldDescription>
            </Field>
            <Field>
              <FieldLabel htmlFor="f-max-teams">队伍上限</FieldLabel>
              <Input
                id="f-max-teams"
                type="number"
                min={0}
                value={maxTeams}
                onChange={(e) => setMaxTeams(parseInt(e.target.value) || 0)}
              />
            </Field>
          </FieldGroup>

          <Field>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <FieldLabel>赛题（勾选至少一个）</FieldLabel>
              <div className="flex items-center gap-2">
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  onClick={() => setImportOpen(true)}
                >
                  <FolderUp />
                  导入赛题
                </Button>
                <Button
                  type="button"
                  size="sm"
                  variant="destructive"
                  disabled={scenariosToRemove.length === 0}
                  onClick={() => setRemoveOpen(true)}
                >
                  <Trash2 />
                  移除赛题
                </Button>
              </div>
            </div>
            <div className="grid max-h-64 grid-cols-1 gap-2 overflow-y-auto sm:grid-cols-2">
              {scenarios.map((s) => (
                <label
                  key={s.revision_id}
                  className={cn(
                    "flex cursor-pointer items-start gap-2 rounded-md border p-3 text-sm transition-colors",
                    selected.has(s.revision_id)
                      ? "border-primary bg-accent"
                      : "hover:bg-accent/50",
                  )}
                >
                  <input
                    type="checkbox"
                    className="mt-0.5 accent-primary"
                    checked={selected.has(s.revision_id)}
                    onChange={() => toggle(s.revision_id)}
                  />
                  <span className="min-w-0 flex-1">
                    <span className="font-medium">
                      {s.name || s.revision_id}
                    </span>
                    {s.difficulty && (
                      <span className="text-xs text-muted-foreground">
                        {" "}
                        · {s.difficulty}
                      </span>
                    )}
                    <span
                      className="block font-mono text-xs text-muted-foreground"
                      title={s.revision_id}
                    >
                      {shortRev(s.revision_id)}
                    </span>
                  </span>
                  <button
                    type="button"
                    onClick={(e) => {
                      e.preventDefault();
                      e.stopPropagation();
                      viewDetail(s.revision_id);
                    }}
                    className="ml-auto shrink-0 rounded-md p-1 text-muted-foreground transition-colors hover:bg-accent hover:text-foreground"
                    aria-label="查看题面"
                  >
                    <Eye className="size-4" />
                  </button>
                </label>
              ))}
              {loadingScenarios && <p role="status">正在加载赛题…</p>}
              {scenarioError && (
                <Alert variant="destructive">
                  <AlertTitle>赛题列表加载失败</AlertTitle>
                  <AlertDescription>{scenarioError.message}</AlertDescription>
                  <Button
                    type="button"
                    variant="outline"
                    disabled={loadingScenarios}
                    onClick={() => {
                      void loadScenarios().catch(() => {});
                    }}
                  >
                    重试加载
                  </Button>
                </Alert>
              )}
              {!loadingScenarios &&
                !scenarioError &&
                scenarios.length === 0 && (
                  <p className="text-sm text-muted-foreground sm:col-span-2">
                    暂无已发布赛题。
                  </p>
                )}
            </div>
          </Field>

          <Button type="submit" disabled={submitting} className="w-fit">
            {submitting ? "提交中…" : "建赛"}
          </Button>
        </form>
      </CardContent>
      <Dialog
        open={detail !== null}
        onOpenChange={(o) => {
          if (!o) {
            detailRequest.current++;
            setDetail(null);
          }
        }}
      >
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>{detail?.name}</DialogTitle>
            {detail?.description && (
              <DialogDescription>{detail.description}</DialogDescription>
            )}
          </DialogHeader>
          <div className="flex flex-col gap-4">
            {detail?.task_low && (
              <TaskBlock label="low 档题面" text={detail.task_low} />
            )}
            {detail?.task_mid && (
              <TaskBlock label="mid 档题面" text={detail.task_mid} />
            )}
            {detail?.task_high && (
              <TaskBlock label="high 档题面" text={detail.task_high} />
            )}
          </div>
        </DialogContent>
      </Dialog>
      <ScenarioImportDialog
        open={importOpen}
        onOpenChange={setImportOpen}
        onPublished={scenarioPublished}
      />
      <ScenarioRemoveDialog
        open={removeOpen}
        scenarios={scenariosToRemove}
        onOpenChange={setRemoveOpen}
        onRemove={removeScenarios}
      />
    </Card>
  );
}

function ScenarioRemoveDialog({
  open,
  scenarios,
  onOpenChange,
  onRemove,
}: Readonly<{
  open: boolean;
  scenarios: ScenarioList["scenarios"];
  onOpenChange: (open: boolean) => void;
  onRemove: (revisionIds: string[]) => Promise<void>;
}>) {
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<Error>();

  function changeOpen(next: boolean) {
    if (pending) return;
    setError(undefined);
    onOpenChange(next);
  }

  async function remove() {
    setPending(true);
    setError(undefined);
    try {
      await onRemove(scenarios.map((scenario) => scenario.revision_id));
      onOpenChange(false);
    } catch (e) {
      setError(e instanceof Error ? e : new Error(String(e)));
    } finally {
      setPending(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={changeOpen}>
      <DialogContent className="sm:max-w-lg" showCloseButton={!pending}>
        <DialogHeader>
          <DialogTitle>移除 {scenarios.length} 个赛题？</DialogTitle>
          <DialogDescription>
            将删除所选的具体版本。已被任何比赛使用的赛题无法删除；若其中一个无法删除，本次操作不会删除任何赛题。
          </DialogDescription>
        </DialogHeader>
        <ul className="max-h-60 overflow-y-auto rounded-md border p-3 text-sm">
          {scenarios.map((scenario) => (
            <li
              key={scenario.revision_id}
              className="flex items-baseline justify-between gap-4 py-1"
            >
              <span className="min-w-0 truncate font-medium">
                {scenario.name || "未命名赛题"}
              </span>
              <span
                className="shrink-0 font-mono text-xs text-muted-foreground"
                title={scenario.revision_id}
              >
                {shortRev(scenario.revision_id)}
              </span>
            </li>
          ))}
        </ul>
        {error && (
          <Alert variant="destructive">
            <AlertTitle>移除失败</AlertTitle>
            <AlertDescription className="break-words">
              {error.message}
            </AlertDescription>
          </Alert>
        )}
        <DialogFooter>
          <Button
            type="button"
            variant="outline"
            disabled={pending}
            onClick={() => changeOpen(false)}
          >
            取消
          </Button>
          <Button
            type="button"
            variant="destructive"
            disabled={pending || scenarios.length === 0}
            onClick={remove}
          >
            {pending ? "移除中…" : "确认移除"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

type BundleEntry = {
  path: string;
  file: File;
};

type BundleSelection = {
  name: string;
  entries: BundleEntry[];
  totalSize: number;
};

const ignoredBundleDirectories = new Set([".git", "__pycache__"]);
const directoryPickerProps = { webkitdirectory: "" };

function readBundle(files: FileList | null): BundleSelection {
  const selected = Array.from(files ?? []);
  if (selected.length === 0) throw new Error("请选择赛题 bundle 文件夹");

  const roots = new Set<string>();
  const paths = new Set<string>();
  const entries: BundleEntry[] = [];

  for (const file of selected) {
    const parts = file.webkitRelativePath.split("/");
    if (
      parts.length < 2 ||
      parts.some((part) => !part || part === "." || part === "..")
    ) {
      throw new Error("无法读取所选文件夹的相对路径，请重新选择 bundle 文件夹");
    }
    roots.add(parts[0]);
    const relativeParts = parts.slice(1);
    if (relativeParts.some((part) => ignoredBundleDirectories.has(part)))
      continue;

    const path = relativeParts.join("/");
    if (paths.has(path)) throw new Error(`bundle 中存在重复路径：${path}`);
    paths.add(path);
    entries.push({ path, file });
  }

  if (roots.size !== 1) throw new Error("请选择一个完整的赛题 bundle 文件夹");
  if (entries.length === 0) throw new Error("赛题 bundle 中没有可导入的文件");
  if (
    !entries.some(({ path }) => path.startsWith("sysbox/") && path.length > 7)
  ) {
    throw new Error("赛题 bundle 必须包含非空的 sysbox/ 子目录");
  }

  entries.sort((a, b) => a.path.localeCompare(b.path));
  return {
    name: roots.values().next().value ?? "bundle",
    entries,
    totalSize: entries.reduce((total, entry) => total + entry.file.size, 0),
  };
}

function fileAsBase64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = () =>
      reject(reader.error ?? new Error(`读取文件失败：${file.name}`));
    reader.onload = () => {
      const dataURL = typeof reader.result === "string" ? reader.result : "";
      const separator = dataURL.indexOf(",");
      if (separator < 0) {
        reject(new Error(`编码文件失败：${file.name}`));
        return;
      }
      resolve(dataURL.slice(separator + 1));
    };
    reader.readAsDataURL(file);
  });
}

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MiB`;
}

function ScenarioImportDialog({
  open,
  onOpenChange,
  onPublished,
}: Readonly<{
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onPublished: (revisionId: string) => Promise<void>;
}>) {
  const [bundle, setBundle] = useState<BundleSelection>();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<Error>();
  const [result, setResult] = useState<PublishScenarioResult>();
  const [refreshed, setRefreshed] = useState(false);

  function reset() {
    setBundle(undefined);
    setError(undefined);
    setResult(undefined);
    setRefreshed(false);
  }

  function changeOpen(next: boolean) {
    if (pending) return;
    if (!next) reset();
    onOpenChange(next);
  }

  function chooseBundle(event: ChangeEvent<HTMLInputElement>) {
    setError(undefined);
    setResult(undefined);
    setRefreshed(false);
    try {
      setBundle(readBundle(event.target.files));
    } catch (e) {
      setBundle(undefined);
      setError(e instanceof Error ? e : new Error(String(e)));
    }
  }

  async function publish() {
    if (!bundle) return;
    setPending(true);
    setError(undefined);
    try {
      const encoded = await Promise.all(
        bundle.entries.map(
          async ({ path, file }) => [path, await fileAsBase64(file)] as const,
        ),
      );
      const published = await api.post<PublishScenarioResult>("/v1/scenarios", {
        files: Object.fromEntries(encoded),
      });
      setResult(published);
      await onPublished(published.revision_id);
      setRefreshed(true);
    } catch (e) {
      setError(e instanceof Error ? e : new Error(String(e)));
    } finally {
      setPending(false);
    }
  }

  async function retryRefresh() {
    if (!result) return;
    setPending(true);
    setError(undefined);
    try {
      await onPublished(result.revision_id);
      setRefreshed(true);
    } catch (e) {
      setError(e instanceof Error ? e : new Error(String(e)));
    } finally {
      setPending(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={changeOpen}>
      <DialogContent className="sm:max-w-xl" showCloseButton={!pending}>
        <DialogHeader>
          <DialogTitle>导入赛题</DialogTitle>
          <DialogDescription>
            选择包含 sysbox/ 子目录的赛题 bundle
            文件夹。文件将在确认后发布为不可变版本。
          </DialogDescription>
        </DialogHeader>

        {result ? (
          <Alert>
            <AlertTitle>赛题导入成功</AlertTitle>
            <AlertDescription>
              版本{" "}
              <span className="font-mono">{shortRev(result.revision_id)}</span>{" "}
              {refreshed
                ? "已发布，赛题列表已刷新。"
                : "已发布，等待刷新赛题列表。"}
            </AlertDescription>
          </Alert>
        ) : (
          <div className="flex flex-col gap-4">
            <Field>
              <FieldLabel htmlFor="scenario-bundle">
                赛题 bundle 文件夹
              </FieldLabel>
              <div className="flex min-w-0 items-center gap-3">
                <div className="relative rounded-lg focus-within:ring-3 focus-within:ring-ring/50">
                  <div
                    aria-hidden="true"
                    className={cn(
                      buttonVariants({ variant: "outline" }),
                      "pointer-events-none",
                      pending && "opacity-50",
                    )}
                  >
                    <FolderUp />
                    选择文件夹
                  </div>
                  <Input
                    id="scenario-bundle"
                    type="file"
                    multiple
                    disabled={pending}
                    className="absolute inset-0 h-full cursor-pointer opacity-0"
                    {...directoryPickerProps}
                    onChange={chooseBundle}
                  />
                </div>
                <span className="min-w-0 truncate text-sm text-muted-foreground">
                  {bundle?.name ?? "未选择文件夹"}
                </span>
              </div>
            </Field>

            {bundle && (
              <div className="flex flex-col gap-2 rounded-md border p-3">
                <div className="flex flex-wrap justify-between gap-2 text-sm">
                  <span className="font-medium">{bundle.name}</span>
                  <span className="text-muted-foreground">
                    {bundle.entries.length} 个文件 ·{" "}
                    {formatBytes(bundle.totalSize)}
                  </span>
                </div>
                <ul className="max-h-52 overflow-y-auto rounded-md bg-muted p-2 font-mono text-xs text-muted-foreground">
                  {bundle.entries.map(({ path, file }) => (
                    <li
                      key={path}
                      className="flex justify-between gap-4 py-0.5"
                    >
                      <span className="min-w-0 break-all">{path}</span>
                      <span className="shrink-0">{formatBytes(file.size)}</span>
                    </li>
                  ))}
                </ul>
              </div>
            )}
          </div>
        )}

        {error && (
          <Alert variant="destructive">
            <AlertTitle>
              {result ? "赛题已发布，列表刷新失败" : "导入失败"}
            </AlertTitle>
            <AlertDescription className="break-words">
              {error.message}
            </AlertDescription>
          </Alert>
        )}

        <DialogFooter>
          {result ? (
            <>
              {!refreshed && (
                <Button disabled={pending} onClick={retryRefresh}>
                  {pending ? "刷新中…" : "重试刷新"}
                </Button>
              )}
              <Button disabled={pending} onClick={() => changeOpen(false)}>
                完成
              </Button>
            </>
          ) : (
            <>
              <Button
                variant="outline"
                disabled={pending}
                onClick={() => changeOpen(false)}
              >
                取消
              </Button>
              <Button disabled={!bundle || pending} onClick={publish}>
                {pending ? "导入中…" : "确认导入"}
              </Button>
            </>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function TaskBlock({ label, text }: Readonly<{ label: string; text: string }>) {
  return (
    <div className="flex flex-col gap-1">
      <div className="text-sm font-medium">{label}</div>
      <pre className="whitespace-pre-wrap rounded-md bg-muted p-3 text-xs leading-relaxed text-muted-foreground">
        {text}
      </pre>
    </div>
  );
}
