import type { ReactNode } from "react";
import { Brand } from "./brand";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "./ui/card";

// 登录外壳：全屏垂直居中，上方品牌标识 + 下方登录卡片。管理端与选手端共用，
// 保证两个登录页视觉一致。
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
    <div className="flex min-h-screen flex-col items-center justify-center gap-6 p-4">
      <Brand subtitle={subtitle} />
      <Card className="w-full max-w-sm">
        <CardHeader>
          <CardTitle>{title}</CardTitle>
          {description ? <CardDescription>{description}</CardDescription> : null}
        </CardHeader>
        <CardContent>{children}</CardContent>
      </Card>
    </div>
  );
}
