import { useResource } from "../../hooks/use-resource";
import { adminApi, ApiError } from "../../lib/api";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
} from "../../components/ui/card";
import { Badge } from "../../components/ui/badge";

type Inventory = {
  assignment_id: string;
  topology_name: string;
  nodes: {
    resource: string;
    name: string;
    provider: string;
    external_id: string;
    status: string;
    health: string;
    addresses: string[];
  }[];
};

// Admin-only, opt-in endpoint. A default Docker-only deployment returns 404.
export default function EnvironmentInventory({
  assignmentId,
}: {
  assignmentId: string;
}) {
  const resource = useResource(
    `inventory:${assignmentId}`,
    async () => {
      try {
        const inventory = await adminApi.get<Inventory>(
          `/v1/assignments/${encodeURIComponent(assignmentId)}/resources`,
        );
        if (
          !inventory ||
          inventory.assignment_id !== assignmentId ||
          !Array.isArray(inventory.nodes)
        )
          throw new Error("invalid resource inventory");
        return inventory;
      } catch (error) {
        if (error instanceof ApiError && error.status === 404) return null;
        throw error;
      }
    },
    15000,
  );
  if (!resource.data && !resource.error) return null;
  return (
    <Card>
      <CardHeader>
        <CardTitle>节点资源</CardTitle>
        <CardDescription>当前环境的运行类型、资源标识和地址。</CardDescription>
      </CardHeader>
      <CardContent>
        {resource.error ? (
          <p role="alert" className="text-destructive">
            资源清单暂不可用，请稍后重试。
          </p>
        ) : resource.data?.nodes.length ? (
          <div
            className="overflow-x-auto"
            tabIndex={0}
            role="region"
            aria-label="节点资源表格"
          >
            <table
              className="min-w-[40rem] w-full text-left text-sm"
              aria-label="节点资源"
            >
              <thead>
                <tr>
                  {["节点", "运行类型", "状态", "地址", "资源标识"].map(
                    (label) => (
                      <th key={label} className="whitespace-nowrap p-2">
                        {label}
                      </th>
                    ),
                  )}
                </tr>
              </thead>
              <tbody>
                {resource.data.nodes.map((node) => (
                  <tr key={node.resource} className="border-t">
                    <td className="whitespace-nowrap p-2">{node.name}</td>
                    <td className="whitespace-nowrap p-2">
                      {node.provider || "未知"}
                    </td>
                    <td className="p-2">
                      <Badge variant="secondary">{node.status}</Badge>
                    </td>
                    <td className="whitespace-nowrap p-2 font-mono">
                      {node.addresses.join(", ") || "尚未分配"}
                    </td>
                    <td className="max-w-md whitespace-nowrap p-2 font-mono text-xs">
                      {node.external_id || "尚未创建"}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        ) : (
          <p className="text-muted-foreground">当前没有节点资源。</p>
        )}
      </CardContent>
    </Card>
  );
}
