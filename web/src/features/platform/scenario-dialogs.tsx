import { errorMessage, UserError } from "../../lib/errors";
import { useState, type ChangeEvent } from "react";
import { FolderUp } from "lucide-react";
import { adminApi as api } from "../../lib/api";
import type { PublishScenarioResult, ScenarioList } from "../../types";
import { shortRev } from "../../lib/format";
import { cn } from "../../lib/utils";
import { Button, buttonVariants } from "../../components/ui/button";
import { Input } from "../../components/ui/input";
import { Field, FieldLabel } from "../../components/ui/field";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "../../components/ui/dialog";
import { Alert, AlertDescription, AlertTitle } from "../../components/ui/alert";

export function ScenarioRemoveDialog({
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
              {errorMessage(error)}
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
  if (selected.length === 0) throw new UserError("请选择赛题 bundle 文件夹");

  const roots = new Set<string>();
  const paths = new Set<string>();
  const entries: BundleEntry[] = [];

  for (const file of selected) {
    const parts = file.webkitRelativePath.split("/");
    if (
      parts.length < 2 ||
      parts.some((part) => !part || part === "." || part === "..")
    ) {
      throw new UserError(
        "无法读取所选文件夹的相对路径，请重新选择 bundle 文件夹",
      );
    }
    roots.add(parts[0]);
    const relativeParts = parts.slice(1);
    if (relativeParts.some((part) => ignoredBundleDirectories.has(part)))
      continue;

    const path = relativeParts.join("/");
    if (paths.has(path)) throw new UserError(`bundle 中存在重复路径：${path}`);
    paths.add(path);
    entries.push({ path, file });
  }

  if (roots.size !== 1)
    throw new UserError("请选择一个完整的赛题 bundle 文件夹");
  if (entries.length === 0)
    throw new UserError("赛题 bundle 中没有可导入的文件");
  if (
    !entries.some(({ path }) => path.startsWith("sysbox/") && path.length > 7)
  ) {
    throw new UserError("赛题 bundle 必须包含非空的 sysbox/ 子目录");
  }

  if (!entries.some(isRootTopology)) {
    throw new UserError(
      "请在 sysbox/ 目录根部提供至少一个非空的 .hcl 拓扑文件",
    );
  }

  entries.sort((a, b) => a.path.localeCompare(b.path));
  return {
    name: roots.values().next().value ?? "bundle",
    entries,
    totalSize: entries.reduce((total, entry) => total + entry.file.size, 0),
  };
}

function isRootTopology({ path, file }: BundleEntry): boolean {
  return /^sysbox\/[^/]+\.hcl$/.test(path) && file.size > 0;
}

function fileAsBase64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = () =>
      reject(reader.error ?? new UserError(`读取文件失败：${file.name}`));
    reader.onload = () => {
      const dataURL = typeof reader.result === "string" ? reader.result : "";
      const separator = dataURL.indexOf(",");
      if (separator < 0) {
        reject(new UserError(`编码文件失败：${file.name}`));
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

export function ScenarioImportDialog({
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
      const topologies = await Promise.all(
        bundle.entries.filter(isRootTopology).map(({ file }) => file.text()),
      );
      if (!topologies.some((text) => text.trim().length > 0)) {
        throw new UserError(
          "请在 sysbox/ 目录根部提供至少一个非空的 .hcl 拓扑文件",
        );
      }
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
            选择包含 sysbox/ 拓扑文件的赛题文件夹。确认后将发布为不可变版本。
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
              {errorMessage(error)}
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
