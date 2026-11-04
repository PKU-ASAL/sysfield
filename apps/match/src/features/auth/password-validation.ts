import { UserError } from "../../lib/errors";

export function validateNewPassword(password: string): void {
  const bytes = new TextEncoder().encode(password).byteLength;
  if (bytes < 16 || bytes > 1024) {
    throw new UserError("密码长度须在 16 至 1024 字节之间");
  }
}
