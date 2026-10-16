import { errorMessage } from "../../lib/errors";
import { useEffect, useState } from "react";
import { Copy } from "lucide-react";
import { adminApi } from "../../lib/api";
import { Failure } from "../../components/page";
import { Button } from "../../components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "../../components/ui/dialog";

interface ExportJob {
  id: string;
  campaign_id: string;
  status: "queued" | "running" | "ready" | "failed";
  artifact_bytes?: number;
  artifact_sha256?: string;
  failure?: string;
}

export function ArchiveExportDialog({
  campaignID,
  onClose,
}: {
  campaignID: string | null;
  onClose: () => void;
}) {
  const [job, setJob] = useState<ExportJob>();
  const [token, setToken] = useState("");
  const [pending, setPending] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<Error>();
  useEffect(() => {
    setJob(undefined);
    setToken("");
    setError(undefined);
    if (!campaignID) return;
    let active = true;
    setLoading(true);
    void adminApi
      .get<{ exports: ExportJob[] }>(
        `/v1/campaigns/${encodeURIComponent(campaignID)}/exports`,
      )
      .then((result) => {
        if (active) setJob(result.exports[0]);
      })
      .catch((cause) => {
        if (active)
          setError(cause instanceof Error ? cause : new Error(String(cause)));
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [campaignID]);
  useEffect(() => {
    if (!job || (job.status !== "queued" && job.status !== "running")) return;
    let active = true;
    const timer = window.setInterval(() => {
      void adminApi
        .get<ExportJob>(`/v1/archive-exports/${job.id}`)
        .then((next) => {
          if (active) setJob(next);
        })
        .catch((cause) => {
          if (active)
            setError(cause instanceof Error ? cause : new Error(String(cause)));
        });
    }, 3000);
    return () => {
      active = false;
      window.clearInterval(timer);
    };
  }, [job]);
  async function start() {
    if (!campaignID) return;
    setPending(true);
    setError(undefined);
    try {
      setJob(
        await adminApi.post<ExportJob>(
          `/v1/campaigns/${encodeURIComponent(campaignID)}/exports`,
        ),
      );
    } catch (cause) {
      setError(cause instanceof Error ? cause : new Error(String(cause)));
    } finally {
      setPending(false);
    }
  }
  async function issueToken() {
    if (!job) return;
    setPending(true);
    setError(undefined);
    try {
      const result = await adminApi.post<{ token: string }>(
        `/v1/archive-exports/${job.id}/download-token`,
      );
      setToken(result.token);
    } catch (cause) {
      setError(cause instanceof Error ? cause : new Error(String(cause)));
    } finally {
      setPending(false);
    }
  }
  return (
    <Dialog
      open={campaignID !== null}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent className="sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>归档导出</DialogTitle>
        </DialogHeader>
        <div className="space-y-4 text-sm">
          <p className="font-mono break-all">{campaignID}</p>
          {loading && <p className="text-muted-foreground">读取任务中</p>}
          {!loading && (!job || job.status === "failed") && (
            <Button disabled={pending} onClick={() => void start()}>
              {job?.status === "failed" ? "重新创建导出任务" : "创建导出任务"}
            </Button>
          )}
          {job && (
            <div className="space-y-2">
              <p>
                任务 ID：<span className="font-mono break-all">{job.id}</span>
              </p>
              <p>
                状态：
                {
                  {
                    queued: "排队中",
                    running: "生成中",
                    ready: "已完成",
                    failed: "失败",
                  }[job.status]
                }
              </p>
              {job.failure && (
                <p className="text-destructive break-all">
                  {errorMessage(new Error(job.failure))}
                </p>
              )}
              {job.artifact_sha256 && (
                <p className="font-mono break-all text-xs">
                  SHA-256：{job.artifact_sha256}
                </p>
              )}
              {job.status === "ready" && (
                <Button disabled={pending} onClick={() => void issueToken()}>
                  生成下载凭据
                </Button>
              )}
            </div>
          )}
          {token && (
            <div className="flex items-start gap-2">
              <code className="min-w-0 flex-1 break-all text-xs">{token}</code>
              <Button
                size="icon"
                variant="outline"
                title="复制下载凭据"
                aria-label="复制下载凭据"
                onClick={() => void navigator.clipboard.writeText(token)}
              >
                <Copy />
              </Button>
            </div>
          )}
          {error && <Failure error={error} />}
        </div>
      </DialogContent>
    </Dialog>
  );
}
