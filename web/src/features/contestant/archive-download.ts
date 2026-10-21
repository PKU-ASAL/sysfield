import { UserError } from "../../lib/errors";
import { api } from "../../lib/api";

type Checkpoint = {
  type: "checkpoint";
  count: number;
  complete: boolean;
  next_cursor?: string;
  snapshot: unknown;
};
type DiskWriter = {
  write: (data: Uint8Array) => Promise<void>;
  close: () => Promise<void>;
  abort: () => Promise<void>;
};
type PickerWindow = Window & {
  showSaveFilePicker?: (options: {
    suggestedName: string;
    types: { description: string; accept: Record<string, string[]> }[];
  }) => Promise<{ createWritable: () => Promise<DiskWriter> }>;
};
export type ExportProgress = { bytes: number; records: number; chunks: number };
export function supportsDiskExport() {
  return typeof (window as PickerWindow).showSaveFilePicker === "function";
}

// A disk export keeps only one bounded response in memory. The browser commits
// the target file only after the final verified checkpoint and writer.close().
export async function downloadArchive(
  id: string,
  generation: number,
  progress: (value: ExportProgress) => void,
): Promise<boolean> {
  const filename = `cyberfield-${id}-g${generation}.ndjson`;
  const picker = (window as PickerWindow).showSaveFilePicker;
  let writer: DiskWriter | undefined;
  if (picker) {
    try {
      // Invoke before any network await to preserve the user's click activation.
      const handle = await picker.call(window, {
        suggestedName: filename,
        types: [
          {
            description: "观测归档 NDJSON",
            accept: { "application/x-ndjson": [".ndjson"] },
          },
        ],
      });
      writer = await handle.createWritable();
    } catch (error) {
      if (error instanceof DOMException && error.name === "AbortError")
        return false;
      throw error;
    }
  }
  const chunks: Uint8Array[] = [];
  const encoder = new TextEncoder();
  let totalBytes = 0,
    records = 0,
    cursor = "",
    snapshot = "";
  const seen = new Set<string>();
  try {
    for (let index = 0; index < 100000; index++) {
      const query = new URLSearchParams({ generation: String(generation) });
      if (cursor) query.set("cursor", cursor);
      const response = await api.getRaw(
        `/v1/assignments/${encodeURIComponent(id)}/observations/export?${query}`,
      );
      if (
        !response.headers.get("content-type")?.includes("application/x-ndjson")
      )
        throw new UserError("归档响应格式无效");
      const body = await response.text();
      if (!body.endsWith("\n")) throw new UserError("归档下载中断");
      const data = encoder.encode(body);
      if (data.byteLength > 70 * 1024 * 1024)
        throw new UserError("归档单批响应超过安全上限");
      const lines = body.slice(0, -1).split("\n");
      let checkpoint: Checkpoint | undefined;
      let count = 0;
      for (const [position, line] of lines.entries()) {
        const frame: unknown = JSON.parse(line);
        if (!frame || typeof frame !== "object" || !("type" in frame))
          throw new UserError("归档记录无效");
        if (frame.type === "checkpoint" && position === lines.length - 1)
          checkpoint = frame as Checkpoint;
        else if (frame.type === "event" && !checkpoint) count++;
        else throw new UserError("归档下载不完整");
      }
      if (
        !checkpoint ||
        checkpoint.count !== count ||
        typeof checkpoint.complete !== "boolean" ||
        !checkpoint.snapshot ||
        typeof checkpoint.snapshot !== "object"
      )
        throw new UserError("归档数据校验失败");
      const digest = JSON.stringify(checkpoint.snapshot);
      if (snapshot && snapshot !== digest)
        throw new UserError("归档快照已变化");
      snapshot = digest;
      if (
        !checkpoint.complete &&
        (!count || !checkpoint.next_cursor || seen.has(checkpoint.next_cursor))
      )
        throw new UserError("归档续传失败");
      if (checkpoint.complete && checkpoint.next_cursor)
        throw new UserError("归档结束标记无效");
      totalBytes += data.byteLength;
      if (writer) await writer.write(data);
      else {
        if (totalBytes > 64 * 1024 * 1024)
          throw new UserError(
            "当前浏览器不支持直接写入磁盘，内存下载限 64 MiB；请使用 Chrome 或 Edge 打开本页，导出时选择保存位置，或使用命令行导出。",
          );
        chunks.push(data);
      }
      records += count;
      progress({ bytes: totalBytes, records, chunks: index + 1 });
      if (checkpoint.complete) {
        if (writer) await writer.close();
        else {
          const url = URL.createObjectURL(
            new Blob(chunks, { type: "application/x-ndjson" }),
          );
          const anchor = document.createElement("a");
          anchor.href = url;
          anchor.download = filename;
          anchor.click();
          window.setTimeout(() => URL.revokeObjectURL(url), 1000);
        }
        return true;
      }
      cursor = checkpoint.next_cursor!;
      seen.add(cursor);
    }
    throw new UserError("归档超过批次数安全上限，未生成完整文件");
  } catch (error) {
    if (writer) await writer.abort().catch(() => undefined);
    throw error;
  }
}
