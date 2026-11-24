import { useResource } from "../../hooks/use-resource";
import { adminApi, ApiError } from "../../lib/api";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
} from "@/components/ui/card";
import { Badge } from "@/components/ui/badge";
import type { ColumnDef } from "@tanstack/react-table";
import { DataTable } from "../../components/data-table";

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
type Node = Inventory["nodes"][number];
const nodeColumns: ColumnDef<Node>[] = [
  { id: "name", header: "节点", cell: ({ row }) => row.original.name },
  {
    id: "provider",
    header: "运行类型",
    cell: ({ row }) => row.original.provider || "未知",
  },
  {
    id: "status",
    header: "状态",
    cell: ({ row }) => <Badge variant="secondary">{row.original.status}</Badge>,
  },
  {
    id: "addresses",
    header: "地址",
    cell: ({ row }) => (
      <span className="font-mono">
        {row.original.addresses.join(", ") || "尚未分配"}
      </span>
    ),
  },
  {
    id: "external",
    header: "资源标识",
    cell: ({ row }) => (
      <span className="font-mono text-xs">
        {row.original.external_id || "尚未创建"}
      </span>
    ),
  },
];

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
          <DataTable
            columns={nodeColumns}
            data={resource.data.nodes}
            getRowId={(node) => node.resource}
            pageSize={25}
            minTableWidth={640}
            label="节点资源"
          />
        ) : (
          <p className="text-muted-foreground">当前没有节点资源。</p>
        )}
      </CardContent>
    </Card>
  );
}
