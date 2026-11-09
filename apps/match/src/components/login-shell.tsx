import type { ReactNode } from "react";
import { Brand } from "./brand";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";

// 登录外壳：全屏垂直居中，背景两团极淡色晕 + 上方品牌标识 + 下方登录卡片。
// 管理端与选手端共用，保证两个登录页视觉一致。
export function LoginShell({
  subtitle,
  title,
  description,
  children,
}: {
  subtitle: string;
  title: string;
  description?: string;
  children: ReactNode;
}) {
  return (
    <div className="relative flex min-h-screen flex-col items-center justify-center gap-6 overflow-hidden p-4">
      <div
        aria-hidden
        className="pointer-events-none absolute -top-32 left-1/2 h-72 w-[36rem] -translate-x-1/2 rounded-full bg-primary/10 blur-3xl"
      />
      <div
        aria-hidden
        className="pointer-events-none absolute -bottom-24 right-[-6rem] h-64 w-96 rounded-full bg-chart-5/10 blur-3xl"
      />
      <Brand subtitle={subtitle} className="relative" />
      <Card className="relative w-full max-w-sm">
        <CardHeader>
          <CardTitle>{title}</CardTitle>
          {description ? (
            <CardDescription>{description}</CardDescription>
          ) : null}
        </CardHeader>
        <CardContent>{children}</CardContent>
      </Card>
    </div>
  );
}
