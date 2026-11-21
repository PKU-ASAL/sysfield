import { useState, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { ArrowLeft, RefreshCw, Copy } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Alert, AlertTitle, AlertDescription } from "@/components/ui/alert";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Empty,
  EmptyHeader,
  EmptyTitle,
  EmptyDescription,
} from "@/components/ui/empty";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  AlertDialog,
  AlertDialogContent,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogCancel,
  AlertDialogAction,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import { notify } from "../lib/notify";
import { errorMessage } from "../lib/errors";
import { cn } from "cn";

export function Page({
  title,
  description,
  actions,
  children,
  fillHeight = false,
}: {
  title: string;
  description?: string;
  actions?: ReactNode;
  children: ReactNode;
  fillHeight?: boolean;
}) {
  return (
    <section
      data-fill-height={fillHeight || undefined}
      className={cn(
        "flex min-w-0 flex-col gap-5",
        fillHeight && "min-h-[36rem] flex-1 [&>*]:shrink-0",
      )}
    >
      <div className="min-w-0">
        <div className="flex min-w-0 flex-wrap items-center justify-between gap-3">
          <h1 tabIndex={-1} className="text-2xl font-semibold outline-none">
            {title}
          </h1>
          {actions && (
            <div className="flex shrink-0 flex-wrap items-center gap-2">
              {actions}
            </div>
          )}
        </div>
        {description && (
          <p className="mt-1 max-w-2xl line-clamp-2 text-sm leading-5 text-muted-foreground">
            {description}
          </p>
        )}
      </div>
      {children}
    </section>
  );
}
export function LinkButton({
  to,
  children,
  variant = "default",
}: {
  to: string;
  children: ReactNode;
  variant?: "default" | "outline" | "ghost";
}) {
  return (
    <Button
      variant={variant}
      render={<Link to={to} />}
      nativeButton={false}
      role="link"
    >
      {children}
    </Button>
  );
}
export function Blank({
  title,
  description,
}: {
  title: string;
  description?: string;
}) {
  return (
    <Empty className="min-h-48 border">
      <EmptyHeader>
        <EmptyTitle>{title}</EmptyTitle>
        {description && <EmptyDescription>{description}</EmptyDescription>}
      </EmptyHeader>
    </Empty>
  );
}
export function Failure({
  error,
  retry,
}: {
  error: Error;
  retry?: () => void;
}) {
  return (
    <Alert variant="destructive">
      <AlertTitle>{errorMessage(error)}</AlertTitle>
      <AlertDescription>
        {retry && (
          <Button variant="outline" onClick={retry}>
            重试
          </Button>
        )}
      </AlertDescription>
    </Alert>
  );
}
export function ResourceState({
  resource,
  children,
}: {
  resource: {
    data?: unknown;
    error?: Error;
    pending: boolean;
    refreshing: boolean;
    refresh: () => void;
    updated?: number;
  };
  children: ReactNode;
}) {
  if (resource.data === undefined)
    return resource.error ? (
      <Failure error={resource.error} retry={resource.refresh} />
    ) : (
      <div aria-label="正在加载" className="flex flex-col gap-4">
        <Skeleton className="h-20 w-full" />
        <Skeleton className="h-48 w-full" />
      </div>
    );
  return (
    <>
      {resource.error && (
        <Failure error={resource.error} retry={resource.refresh} />
      )}{" "}
      {children}
    </>
  );
}
export function Refresh({
  resource,
  compact = false,
  label = "刷新",
}: {
  resource: { refreshing: boolean; refresh: () => void; updated?: number };
  compact?: boolean;
  label?: string;
}) {
  return (
    <div className="flex flex-wrap items-center gap-3">
      <span className="text-xs text-muted-foreground">
        {resource.updated
          ? `更新于 ${new Date(resource.updated).toLocaleTimeString("zh-CN")}`
          : "等待数据"}
      </span>
      <Button
        variant={compact ? "ghost" : "outline"}
        size={compact ? "icon-sm" : "default"}
        aria-label={compact ? label : undefined}
        title={compact ? label : undefined}
        disabled={resource.refreshing}
        onClick={resource.refresh}
      >
        <RefreshCw data-icon={compact ? undefined : "inline-start"} />
        {!compact && label}
      </Button>
    </div>
  );
}
export function Choice({
  label,
  value,
  options,
  onChange,
}: {
  label: string;
  value: string;
  options: { value: string; label: string }[];
  onChange: (v: string) => void;
}) {
  return (
    <Select
      items={options}
      value={value}
      onValueChange={(v) => v !== null && onChange(v)}
    >
      <SelectTrigger aria-label={label} className="min-w-32 max-w-full">
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectGroup>
          {options.map((o) => (
            <SelectItem key={o.value} value={o.value}>
              {o.label}
            </SelectItem>
          ))}
        </SelectGroup>
      </SelectContent>
    </Select>
  );
}
export function Confirm({
  label,
  title,
  description,
  action,
  disabled = false,
  destructive = false,
}: {
  label: string;
  title: string;
  description: string;
  action: () => Promise<void>;
  disabled?: boolean;
  destructive?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<Error>();
  return (
    <AlertDialog
      open={open}
      onOpenChange={(v) => {
        if (!pending) {
          setOpen(v);
          setError(undefined);
        }
      }}
    >
      <AlertDialogTrigger
        render={
          <Button
            variant={destructive ? "destructive" : "outline"}
            disabled={disabled}
          />
        }
      >
        {label}
      </AlertDialogTrigger>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          <AlertDialogDescription>{description}</AlertDialogDescription>
        </AlertDialogHeader>
        {error && <Failure error={error} />}
        <AlertDialogFooter>
          <AlertDialogCancel disabled={pending}>取消</AlertDialogCancel>
          <AlertDialogAction
            disabled={pending}
            onClick={async () => {
              setPending(true);
              setError(undefined);
              try {
                await action();
                setOpen(false);
              } catch (e) {
                setError(e instanceof Error ? e : new Error(String(e)));
              } finally {
                setPending(false);
              }
            }}
          >
            {pending ? "处理中…" : "确认"}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
export function CopyValue({ value, label }: { value: string; label: string }) {
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <code className="break-all rounded-lg bg-muted p-3 text-sm select-all">
        {value}
      </code>
      <Button
        className="self-start"
        variant="outline"
        onClick={async () => {
          try {
            await navigator.clipboard.writeText(value);
            notify("已复制");
          } catch {
            notify("无法自动复制，请选中上方内容手动复制", "error");
          }
        }}
      >
        <Copy data-icon="inline-start" />
        {label}
      </Button>
    </div>
  );
}
export function Pagination({
  count,
  page,
  size = 15,
  onChange,
}: {
  count: number;
  page: number;
  size?: number;
  onChange: (page: number) => void;
}) {
  const total = Math.max(1, Math.ceil(count / size));
  return (
    <nav
      aria-label="分页"
      className="flex flex-wrap items-center justify-between gap-3 border-t pt-4"
    >
      <span className="text-sm text-muted-foreground">
        共 {count} 项 · 第 {page} / {total} 页
      </span>
      <div className="flex gap-2">
        <Button
          variant="outline"
          disabled={page <= 1}
          onClick={() => onChange(page - 1)}
        >
          上一页
        </Button>
        <Button
          variant="outline"
          disabled={page >= total}
          onClick={() => onChange(page + 1)}
        >
          下一页
        </Button>
      </div>
    </nav>
  );
}
export function useFilters() {
  const [params, setParams] = useSearchParams();
  return {
    params,
    set: (name: string, value: string) =>
      setParams(
        (p) => {
          const n = new URLSearchParams(p);
          if (value) n.set(name, value);
          else n.delete(name);
          if (name !== "page") n.delete("page");
          return n;
        },
        { replace: true },
      ),
  };
}
export function NotFound({ to = "/admin" }: { to?: string }) {
  return (
    <Page
      title="找不到这个页面"
      description="链接可能已失效，请返回入口重新选择。"
      actions={
        <LinkButton to={to}>
          <ArrowLeft data-icon="inline-start" />
          返回入口
        </LinkButton>
      }
    >
      <Blank title="页面不存在" />
    </Page>
  );
}
