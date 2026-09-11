import * as React from "react";
import { cn } from "../../lib/utils";

// 样式化原生 <select>：行为、无障碍、键盘交互都交给浏览器，只套 shadcn 的 Input 观感。
// v1 不引 Radix Select（避免弹层/定位无法可视化验证），后续需要再换。
const Select = React.forwardRef<HTMLSelectElement, React.SelectHTMLAttributes<HTMLSelectElement>>(
  ({ className, children, ...props }, ref) => (
    <select
      ref={ref}
      className={cn(
        "flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-sm transition-colors focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50",
        className,
      )}
      {...props}
    >
      {children}
    </select>
  ),
);
Select.displayName = "Select";

export { Select };
