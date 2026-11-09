import { errorMessage } from "./errors";
import { toast } from "@/components/ui/toast";

// 统一的轻量通知入口：包装 shadcn base 的 toast manager，签名与旧 useToast
// 返回的 (message, kind) 兼容，kind "ok" 映射 success、其余映射 error。
export function notify(
  message: string | Error,
  kind: "ok" | "error" = "ok",
  description?: string,
) {
  toast.add({
    title: kind === "error" ? errorMessage(message) : String(message),
    description:
      kind === "error" && description ? errorMessage(description) : description,
    type: kind === "error" ? "error" : "success",
  });
}
