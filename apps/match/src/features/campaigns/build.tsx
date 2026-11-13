import { ReleaseRules, defaultRelease } from "./release-rules";
import type { ReleaseRule } from "../../types";
import { ScenarioRevision } from "../../components/scenario-revision";
import { errorMessage } from "../../lib/errors";
import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type FormEvent,
} from "react";
import { Eye } from "lucide-react";
import { adminApi as api } from "../../lib/api";
import type {
  BuildCampaignRequest,
  BuildCampaignResult,
  ScenarioDetail,
  ScenarioList,
} from "../../types";
import { toISO, toLocalInputValue } from "../../lib/format";
import { cn } from "../../lib/utils";
import { notify } from "../../lib/notify";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from "@/components/ui/field";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";

type NumericValue = number | "";

export default function BuildView({
  onDone,
  onBack,
}: {
  onDone: (campaignId: string) => void;
  onBack: () => void;
}) {
  const [scenarios, setScenarios] = useState<ScenarioList["scenarios"]>([]);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [rules, setRules] = useState<Record<string, ReleaseRule>>({});
  const chosen = [...selected].flatMap((id) => {
    const s = scenarios.find((s) => s.revision_id === id);
    return s
      ? [
          {
            revision_id: id,
            display_name: s.name || id,
            release: rules[id] ?? defaultRelease(),
          },
        ]
      : [];
  });
  const [name, setName] = useState("");
  const [disclosure, setDisclosure] = useState("low");
  const [mode, setMode] = useState<"offensive" | "adversarial">("offensive");
  const [resetMax, setResetMax] = useState<NumericValue>(0);
  const [resetCooldown, setResetCooldown] = useState<NumericValue>(0);
  const [maxTeams, setMaxTeams] = useState<NumericValue>(10);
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

  const loadScenarios = useCallback(async () => {
    const requests = listRequest.current;
    const request = ++requests.version;
    setLoadingScenarios(true);
    setScenarioError(undefined);
    try {
      const data = await api.get<ScenarioList>("/v1/scenarios");
      if (request !== requests.version) return;
      const next = data.scenarios || [];
      setScenarios(next);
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
        notify(e instanceof Error ? e : new Error(String(e)), "error");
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

    if (chosen.length === 0) {
      notify("请至少勾选一个赛题", "error");
      return;
    }
    if (resetMax === "" || resetCooldown === "" || maxTeams === "") {
      notify("请填写所有数字配置", "error");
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
        res.scoring_sync_error
          ? new Error(res.scoring_sync_error)
          : `建赛成功：${res.campaign_id}，请继续添加队伍`,
        res.scoring_sync_error ? "error" : "ok",
      );
      onDone(res.campaign_id);
    } catch (e) {
      notify(e instanceof Error ? e : new Error(String(e)), "error");
    } finally {
      setSubmitting(false);
    }
  }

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
                required
                onChange={(e) =>
                  setResetMax(
                    e.target.value === "" ? "" : Number(e.target.value),
                  )
                }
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
                required
                onChange={(e) =>
                  setResetCooldown(
                    e.target.value === "" ? "" : Number(e.target.value),
                  )
                }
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
                required
                onChange={(e) =>
                  setMaxTeams(
                    e.target.value === "" ? "" : Number(e.target.value),
                  )
                }
              />
            </Field>
          </FieldGroup>

          <Field>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <FieldLabel>赛题（勾选至少一个）</FieldLabel>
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
                    <ScenarioRevision scenario={s} />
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
                  <AlertDescription>
                    {errorMessage(scenarioError)}
                  </AlertDescription>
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

          {chosen.length > 0 && (
            <ReleaseRules
              scenarios={chosen}
              disabled={submitting}
              onChange={(next) => {
                setSelected(new Set(next.map((s) => s.revision_id)));
                setRules(
                  Object.fromEntries(
                    next.map((s) => [
                      s.revision_id,
                      s.release ?? defaultRelease(),
                    ]),
                  ),
                );
              }}
            />
          )}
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
    </Card>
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
