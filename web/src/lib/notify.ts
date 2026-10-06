import { toast } from "@/components/ui/toast";

// 统一的轻量通知入口：包装 shadcn base 的 toast manager，签名与旧 useToast
// 返回的 (message, kind) 兼容，kind "ok" 映射 success、其余映射 error。
export function notify(
  message: string,
  kind: "ok" | "error" = "ok",
  description?: string,
) {
  toast.add({
    title: message,
    description,
    type: kind === "error" ? "error" : "success",
  });
}
