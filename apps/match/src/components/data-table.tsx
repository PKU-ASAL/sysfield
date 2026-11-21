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
    getPaginationRowModel: getPaginationRowModel(),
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
          fillHeight && "min-h-40 flex-1 basis-0",
        )}
        tabIndex={minTableWidth || fillHeight ? 0 : undefined}
        role={minTableWidth || fillHeight ? "region" : undefined}
        aria-label={minTableWidth || fillHeight ? "数据表格" : undefined}
      >
        <Table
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
          <TableHeader
            className={
              fillHeight ? "sticky top-0 z-10 bg-background" : undefined
            }
          >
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
