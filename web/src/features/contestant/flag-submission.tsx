import { errorMessage, UserError } from "../../lib/errors";
import { useRef, useState, useEffect } from "react";
import { api, ApiError } from "../../lib/api";
import { useResource } from "../../hooks/use-resource";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
} from "../../components/ui/card";
import { Input } from "../../components/ui/input";
import { Textarea } from "../../components/ui/textarea";
import { Button } from "../../components/ui/button";
import { Badge } from "../../components/ui/badge";

type Progress = {
  items: {
    number: number;
    solved: boolean;
    score: number;
    solved_at?: string;
  }[];
  solved: number;
  score: number;
};
type Entry = {
  flag: string;
  state: "pending" | "correct" | "incorrect" | "already_solved" | "failed";
  score?: number;
  message?: string;
  retry?: boolean;
};
const labels = {
  pending: "等待提交",
  correct: "正确",
  incorrect: "错误",
  already_solved: "已解答",
  failed: "提交失败",
};
export function FlagSubmission({
  assignmentId,
  unavailable,
  onSubmitted,
}: {
  assignmentId: string;
  onSubmitted?: () => void;
  unavailable: string | null;
}) {
  const path = `/v1/contestant/assignments/${encodeURIComponent(assignmentId)}`;
  const progress = useResource(
    path + "/progress",
    () => api.get<Progress>(path + "/progress"),
    15000,
  );
  const [batch, setBatch] = useState(false),
    [input, setInput] = useState("");
  const [entries, setEntries] = useState<Entry[]>([]),
    [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const running = useRef(false),
    mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  async function send(items: Entry[], indices: number[]) {
    if (running.current) return;
    running.current = true;
    setBusy(true);
    setError(undefined);
    let cursor = 0;
    const update = () => {
      if (mounted.current) setEntries(items.map((x) => ({ ...x })));
    };
    async function worker() {
      while (mounted.current && cursor < indices.length) {
        const i = indices[cursor++];
        items[i] = {
          ...items[i],
          state: "pending",
          message: undefined,
          retry: false,
        };
        update();
        try {
          const result = await api.post<{
            status: string;
            awarded_score?: number;
          }>(path + "/submit", { flag: items[i].flag });
          if (
            !["correct", "incorrect", "already_solved"].includes(result.status)
          )
            throw new UserError("无法识别提交结果，请检查比赛状态");
          items[i] = {
            ...items[i],
            state: result.status as Entry["state"],
            score: result.awarded_score,
          };
        } catch (e) {
          items[i] = {
            ...items[i],
            state: "failed",
            message: errorMessage(e),
            retry:
              !(e instanceof ApiError) || e.status >= 500 || e.status === 429,
          };
        }
        update();
      }
    }
    try {
      await Promise.all([worker(), worker()]);
    } finally {
      running.current = false;
      if (mounted.current) {
        setBusy(false);
        progress.refresh();
        onSubmitted?.();
      }
    }
  }
  function submit() {
    if (running.current || unavailable) return;
    const flags = (batch ? input.split(/\r?\n/) : [input])
      .map((x) => x.trim())
      .filter(Boolean);
    if (!flags.length || flags.length > 20) {
      setError("请输入 1–20 个 flag，每行一个。");
      return;
    }
    const rows: Entry[] = flags.map((flag) => ({ flag, state: "pending" }));
    setEntries(rows);
    setInput("");
    void send(
      rows,
      rows.map((_, i) => i),
    );
  }
  return (
    <Card>
      <CardHeader>
        <CardTitle>提交 Flag</CardTitle>
        <CardDescription>
          使用当前队伍身份提交，无需填写 Agent
          凭据。多个计分点分别判定，重复提交不会重复计分。
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        {progress.data?.items && (
          <div className="flex flex-col gap-2">
            <p className="text-sm">
              已完成 {progress.data.solved} / {progress.data.items.length}{" "}
              个计分点 · {progress.data.score} 分
            </p>
            <div className="flex flex-wrap gap-2">
              {progress.data.items.map((item) => (
                <Badge
                  key={item.number}
                  variant={item.solved ? "secondary" : "outline"}
                >
                  计分点 {item.number} ·{" "}
                  {item.solved ? `已解答 ${item.score} 分` : "未解答"}
                </Badge>
              ))}
            </div>
          </div>
        )}
        {progress.error && (
          <div role="alert" className="flex items-center gap-2 text-sm">
            解题进度暂不可用
            <Button size="sm" variant="ghost" onClick={progress.refresh}>
              重试
            </Button>
          </div>
        )}
        <form
          className="flex flex-col gap-3"
          onSubmit={(e) => {
            e.preventDefault();
            submit();
          }}
        >
          <label
            htmlFor={`flag-${assignmentId}`}
            className="text-sm font-medium"
          >
            {batch ? "Flags（每行一个，最多 20 个）" : "Flag"}
          </label>
          {batch ? (
            <Textarea
              id={`flag-${assignmentId}`}
              value={input}
              onChange={(e) => setInput(e.target.value)}
              rows={4}
              disabled={busy || !!unavailable}
              autoComplete="off"
              spellCheck={false}
            />
          ) : (
            <Input
              id={`flag-${assignmentId}`}
              value={input}
              onChange={(e) => setInput(e.target.value)}
              disabled={busy || !!unavailable}
              autoComplete="off"
              spellCheck={false}
            />
          )}
          <div className="flex gap-2">
            <Button
              type="submit"
              disabled={busy || !!unavailable || !input.trim()}
            >
              {busy ? "正在提交…" : batch ? "提交全部" : "提交 Flag"}
            </Button>
            <Button
              type="button"
              variant="outline"
              disabled={busy}
              onClick={() => {
                setBatch(!batch);
                setInput("");
                setError(undefined);
              }}
            >
              {batch ? "单条提交" : "批量提交"}
            </Button>
          </div>
        </form>
        {(error || unavailable) && (
          <p role="alert" className="text-sm text-muted-foreground">
            {error || "当前比赛暂不允许提交，请检查比赛开放状态与时间。"}
          </p>
        )}
        {!!entries.length && (
          <ol
            aria-label="Flag 提交结果"
            aria-live="polite"
            className="flex max-h-72 flex-col divide-y overflow-y-auto"
          >
            {entries.map((entry, i) => (
              <li
                key={i}
                className="flex items-start justify-between gap-3 py-2 text-sm"
              >
                <div className="min-w-0">
                  <p>
                    第 {i + 1} 项 · {labels[entry.state]}
                    {entry.state === "correct"
                      ? ` · +${entry.score ?? 0} 分`
                      : ""}
                  </p>
                  {entry.message && (
                    <p className="break-words text-muted-foreground">
                      {entry.message}
                    </p>
                  )}
                </div>
                {entry.state === "failed" && entry.retry && (
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={busy || !!unavailable}
                    onClick={() =>
                      void send(
                        entries.map((x) => ({ ...x })),
                        [i],
                      )
                    }
                  >
                    重试第 {i + 1} 项
                  </Button>
                )}
              </li>
            ))}
          </ol>
        )}
      </CardContent>
    </Card>
  );
}
