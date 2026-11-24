import { useEffect, useRef, useState, type ReactNode } from "react";
import {
  flexRender,
  getCoreRowModel,
  getFilteredRowModel,
  getPaginationRowModel,
  getSortedRowModel,
  type ColumnDef,
  type ColumnFiltersState,
  type SortingState,
  type Table as TableInstance,
  useReactTable,
} from "@tanstack/react-table";
import { ArrowDown, ArrowUp, ArrowUpDown, ListFilter, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { cn } from "cn";
import { Choice } from "./page";
import { Input } from "@/components/ui/input";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from "@/components/ui/empty";

export type DataTableFilter = {
  id: string;
  label: string;
  placeholder?: string;
  options?: { value: string; label: string }[];
};

type DataTableProps<TData, TValue> = {
  columns: ColumnDef<TData, TValue>[];
  data: TData[];
  filters?: DataTableFilter[];
  emptyTitle?: string;
  emptyDescription?: string;
  pageSize?: number;
  getRowId?: (row: TData) => string;
  resizable?: boolean;
  toolbarActions?: ReactNode | ((table: TableInstance<TData>) => ReactNode);
  minTableWidth?: number;
  fillHeight?: boolean;
  /** "client": 本地分页与页大小选择（缺省）。"none": 数据由服务端按游标分页，页脚交给 CursorPagination。 */
  pagination?: "client" | "none";
  /** 表格本身的可访问名称（屏幕阅读器和按名称查表）。滚动区域固定叫"数据表格"。 */
  label?: string;
  /** 页内表格超出 --table-max-h 后在表格内滚动（缺省）；false 时随内容增高。 */
  capHeight?: boolean;
};

export function DataTable<TData, TValue>({
  columns,
  data,
  filters = [],
  emptyTitle = "没有匹配的数据",
  emptyDescription,
  pageSize = 10,
  getRowId,
  resizable = false,
  toolbarActions,
  minTableWidth,
  fillHeight = false,
  pagination = "client",
  label,
  capHeight = true,
}: DataTableProps<TData, TValue>) {
  const [sorting, setSorting] = useState<SortingState>([]);
  const [columnFilters, setColumnFilters] = useState<ColumnFiltersState>([]);
  const scrollRegion = useRef<HTMLDivElement>(null);
  const table = useReactTable({
    data,
    columns,
    getRowId,
    state: { sorting, columnFilters },
    onSortingChange: (updater) => {
      setSorting(updater);
      table.resetPageIndex();
    },
    onColumnFiltersChange: (updater) => {
      setColumnFilters(updater);
      table.resetPageIndex();
    },
    autoResetPageIndex: false,
    getCoreRowModel: getCoreRowModel(),
    getFilteredRowModel: getFilteredRowModel(),
    getSortedRowModel: getSortedRowModel(),
    ...(pagination === "client" && {
      getPaginationRowModel: getPaginationRowModel(),
    }),
    enableColumnResizing: resizable,
    columnResizeMode: "onChange",
    initialState: { pagination: { pageSize } },
  });
  const pageIndex = table.getState().pagination.pageIndex;
  const currentPageSize = table.getState().pagination.pageSize;
  useEffect(() => {
    if (scrollRegion.current) scrollRegion.current.scrollTop = 0;
  }, [pageIndex, currentPageSize, sorting, columnFilters]);
  const lastPageIndex = Math.max(0, table.getPageCount() - 1);
  useEffect(() => {
    if (pageIndex > lastPageIndex) table.setPageIndex(lastPageIndex);
  }, [pageIndex, lastPageIndex, table]);
  const hasFilters = columnFilters.length > 0;
  const visibleRows = table.getRowModel().rows;
  return (
    <div
      className={cn(
        "flex w-full min-w-0 flex-col gap-2.5",
        fillHeight && "min-h-80 flex-1",
      )}
    >
      {(filters.length > 0 || toolbarActions) && (
        <div
          data-slot="data-table-toolbar"
          className="flex shrink-0 flex-wrap items-center gap-2"
        >
          {filters.length > 0 && (
            <ListFilter aria-hidden="true" className="text-muted-foreground" />
          )}
          {filters.map((filter) => {
            const column = table.getColumn(filter.id);
            if (!column) return null;
            if (filter.options) {
              return (
                <Choice
                  key={filter.id}
                  label={filter.label}
                  value={(column.getFilterValue() as string) ?? ""}
                  onChange={(value) =>
                    column.setFilterValue(value || undefined)
                  }
                  options={[
                    { value: "", label: filter.label },
                    ...filter.options,
                  ]}
                />
              );
            }
            return (
              <Input
                key={filter.id}
                aria-label={filter.label}
                placeholder={filter.placeholder ?? filter.label}
                value={(column.getFilterValue() as string) ?? ""}
                onChange={(event) => column.setFilterValue(event.target.value)}
                className="h-8 w-48"
              />
            );
          })}
          {hasFilters && (
            <Button
              variant="ghost"
              size="sm"
              onClick={() => table.resetColumnFilters()}
            >
              <X data-icon="inline-start" />
              清除筛选
            </Button>
          )}
          {toolbarActions && (
            <div className="ml-auto flex items-center gap-2">
              {typeof toolbarActions === "function"
                ? toolbarActions(table)
                : toolbarActions}
            </div>
          )}
        </div>
      )}
      <div
        ref={scrollRegion}
        className={cn(
          "overflow-auto rounded-md border",
          fillHeight ? "min-h-40 flex-1 basis-0" : capHeight && "max-h-table",
        )}
        tabIndex={0}
        role="region"
        aria-label="数据表格"
      >
        <Table
          aria-label={label}
          containerClassName={fillHeight ? "overflow-visible" : undefined}
          style={
            resizable
              ? {
                  tableLayout: "fixed",
                  width: table.getTotalSize(),
                  minWidth: "100%",
                }
              : minTableWidth
                ? { minWidth: minTableWidth }
                : undefined
          }
        >
          <TableHeader className="sticky top-0 z-10 bg-background">
            {table.getHeaderGroups().map((headerGroup) => (
              <TableRow key={headerGroup.id}>
                {headerGroup.headers.map((header) => (
                  <TableHead
                    key={header.id}
                    className="group/header relative whitespace-nowrap"
                    style={resizable ? { width: header.getSize() } : undefined}
                  >
                    {header.isPlaceholder
                      ? null
                      : flexRender(
                          header.column.columnDef.header,
                          header.getContext(),
                        )}
                    {resizable && header.column.getCanResize() && (
                      <div
                        role="separator"
                        aria-label={`调整 ${header.column.id} 列宽`}
                        aria-orientation="vertical"
                        tabIndex={0}
                        onMouseDown={header.getResizeHandler()}
                        onTouchStart={header.getResizeHandler()}
                        onDoubleClick={() => header.column.resetSize()}
                        onKeyDown={(e) => {
                          if (e.key === "ArrowLeft" || e.key === "ArrowRight") {
                            e.preventDefault();
                            table.setColumnSizing((s) => ({
                              ...s,
                              [header.column.id]: Math.max(
                                60,
                                header.getSize() +
                                  (e.key === "ArrowRight" ? 20 : -20),
                              ),
                            }));
                          }
                        }}
                        className="absolute inset-y-0 right-0 w-2 cursor-col-resize touch-none bg-transparent after:absolute after:inset-y-2 after:right-0 after:w-px after:bg-transparent hover:after:bg-primary focus-visible:after:bg-primary group-hover/header:after:bg-border"
                      />
                    )}
                  </TableHead>
                ))}
              </TableRow>
            ))}
          </TableHeader>
          <TableBody>
            {visibleRows.length ? (
              visibleRows.map((row) => (
                <TableRow
                  key={row.id}

                  data-state={row.getIsSelected() && "selected"}
                >
                  {row.getVisibleCells().map((cell) => (
                    <TableCell key={cell.id} className="overflow-hidden">
                      <div className="min-w-0 overflow-hidden">
                        {flexRender(
                          cell.column.columnDef.cell,
                          cell.getContext(),
                        )}
                      </div>
                    </TableCell>
                  ))}
                </TableRow>
              ))
            ) : (
              <TableRow>
                <TableCell colSpan={columns.length}>
                  <Empty className="border-0 py-10">
                    <EmptyHeader>
                      <EmptyTitle>{emptyTitle}</EmptyTitle>
                      {emptyDescription && (
                        <EmptyDescription>{emptyDescription}</EmptyDescription>
                      )}
                    </EmptyHeader>
                  </Empty>
                </TableCell>
              </TableRow>
            )}
          </TableBody>
        </Table>
      </div>
      {pagination === "client" && (
        <div className="flex shrink-0 flex-wrap items-center justify-between gap-3 text-sm text-muted-foreground">
          <span>
            共 {table.getFilteredRowModel().rows.length} 项 · 第{" "}
            {table.getState().pagination.pageIndex + 1} /{" "}
            {Math.max(1, table.getPageCount())} 页
          </span>
          <div className="flex flex-wrap items-center gap-2">
            <span>每页</span>
            <Choice
              label="每页记录数"
              value={String(table.getState().pagination.pageSize)}
              options={Array.from(new Set([10, 25, 50, 100, pageSize]))
                .sort((left, right) => left - right)
                .map((size) => ({ value: String(size), label: `${size} 条` }))}
              onChange={(value) => {
                table.setPageSize(Number(value));
                table.resetPageIndex();
              }}
            />
            <Button
              variant="outline"
              size="sm"
              onClick={() => table.previousPage()}
              disabled={!table.getCanPreviousPage()}
            >
              上一页
            </Button>
            <Button
              variant="outline"
              size="sm"
              onClick={() => table.nextPage()}
              disabled={!table.getCanNextPage()}
            >
              下一页
            </Button>
          </div>
        </div>
      )}
    </div>
  );
}

export function sortableColumn<TData>(
  label: string,
): ColumnDef<TData>["header"] {
  return ({ column }) => {
    const sorted = column.getIsSorted();
    const Icon =
      sorted === "asc" ? ArrowUp : sorted === "desc" ? ArrowDown : ArrowUpDown;
    return (
      <Button
        variant="ghost"
        size="sm"
        className="-ml-3"
        onClick={() => column.toggleSorting(sorted === "asc")}
      >
        <span>{label}</span>
        <Icon data-icon="inline-end" />
      </Button>
    );
  };
}

/** 服务端游标分页的页脚：外观和文案与 DataTable 的客户端分页一致（"上一页 / 下一页"，sm 按钮）。
 *  游标只知道有没有下一页，所以显示"第 n 页"而不是总页数。 */
export function CursorPagination({
  page,
  hasNext,
  busy = false,
  onPrevious,
  onNext,
  onLatest,
  label = "分页",
  summary,
  nextLabel = "下一页",
  endNotice,
}: {
  page: number;
  hasNext: boolean;
  busy?: boolean;
  onPrevious: () => void;
  onNext: () => void;
  /** 提供时，在不在第一页时显示"返回最新"。 */
  onLatest?: () => void;
  label?: string;
  summary?: ReactNode;
  /** 下一步动作的文案；缺省"下一页"。 */
  nextLabel?: string;
  /** 没有下一步时显示的说明（替代灰掉的按钮）。 */
  endNotice?: ReactNode;
}) {
  return (
    <nav
      aria-label={label}
      className="flex shrink-0 flex-wrap items-center justify-between gap-3 text-sm text-muted-foreground"
    >
      <span>
        {summary ? <>{summary} · </> : null}第 {page} 页
      </span>
      <div className="flex flex-wrap items-center gap-2">
        {onLatest && page > 1 && (
          <Button variant="ghost" size="sm" disabled={busy} onClick={onLatest}>
            返回最新
          </Button>
        )}
        <Button
          variant="outline"
          size="sm"
          disabled={busy || page <= 1}
          onClick={onPrevious}
        >
          上一页
        </Button>
        {!hasNext && endNotice ? (
          <span>{endNotice}</span>
        ) : (
          <Button
            variant="outline"
            size="sm"
            disabled={busy || !hasNext}
            onClick={onNext}
          >
            {nextLabel}
          </Button>
        )}
      </div>
    </nav>
  );
}
