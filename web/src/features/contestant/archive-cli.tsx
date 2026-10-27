import exportTool from "../../../../scripts/observation_export.py?raw";
import { Button } from "../../components/ui/button";
import { AgentCredentials } from "./agent-credentials";

function shellQuote(value: string) {
  return "'" + value.replace(/'/g, "'\\''") + "'";
}

export function ArchiveCLI({
  assignmentId,
  generation,
  disabled,
}: {
  assignmentId: string;
  generation: number;
  disabled: boolean;
}) {
  const token = `cyberfield-export-${assignmentId}.token`;
  const output = `archive-${assignmentId}-G${generation}`;
  const command = [
    "# 在自己的电脑执行（macOS / Linux / WSL，需 Python 3）。",
    "# 先将下方下载的工具和凭据文件放入同一个目录，再在该目录打开终端。",
    "umask 077",
    `chmod 600 ${shellQuote(token)}`,
    "python3 ./cyberfield-observation-export.py \\",
    `  --base-url ${shellQuote(window.location.origin)} \\`,
    `  --assignment ${shellQuote(assignmentId)} \\`,
    `  --generation ${generation} \\`,
    `  --token-file ${shellQuote("./" + token)} \\`,
    `  --output ${shellQuote("./" + output)}`,
    "# 网络中断时重复上面命令：校验已有完整分块后继续同一个快照。",
    '# 只有输出 {"complete": true, ...} 才是整个快照导出完成。',
    `# 结果：${output}/chunk-*.ndjson（含事件及校验 checkpoint），export.json 为续传元数据。`,
  ].join("\n");
  return (
    <details className="w-full min-w-0 border-t pt-3">
      <summary className="cursor-pointer font-medium">
        命令行导出（大归档 / 断点续传）
      </summary>
      <div className="mt-3 flex min-w-0 flex-col gap-3 text-sm">
        <p>1. 下载导出工具（无需克隆仓库或安装第三方 Python 包）。</p>
        <Button
          variant="outline"
          className="self-start"
          onClick={() => {
            const url = URL.createObjectURL(
              new Blob([exportTool], { type: "text/x-python" }),
            );
            const link = document.createElement("a");
            link.href = url;
            link.download = "cyberfield-observation-export.py";
            link.click();
            setTimeout(() => URL.revokeObjectURL(url), 1000);
          }}
        >
          下载命令行导出工具
        </Button>
        <p>
          2. 创建只读导出凭据并下载文件。使用这里生成的 API
          凭据，不要使用队伍登录 Token；不需要管理员账号或服务器 SSH。
        </p>
        <AgentCredentials
          assignmentId={assignmentId}
          disabled={disabled}
          purpose="export"
        />
        <p>
          3. 在终端执行以下完整命令（当前选择 G{generation}
          ）。切换代次后命令自动更新；不同代次使用不同输出目录。
        </p>
        <pre
          aria-label="归档导出完整命令"
          className="max-w-full overflow-x-auto rounded bg-muted p-3 text-xs"
        >
          <code>{command}</code>
        </pre>
        <p>
          地址使用当前页面的站点来源；若为
          127.0.0.1，运行命令的电脑必须保持通往平台的 SSH
          隧道。远程访问请使用平台可信 HTTPS 地址，勿将凭据发送给其他站点。
        </p>
        <p>
          工具逐批验证快照、事件位置及 checkpoint，不受浏览器 64 MiB
          上限限制。重跑已完成目录不会刷新快照；导出新快照请换一个新目录。401/403
          请检查凭据、席位授权、有效期及环境是否已重置；404/409
          请联系管理员检查归档状态，不要将失败当作空归档。
        </p>
        <p>
          导出后在上方撤销凭据，并妥善保管本地日志。蓝队通过本观测工作区查询/导出；Grafana
          当前仅对平台管理员开放。
        </p>
      </div>
    </details>
  );
}
