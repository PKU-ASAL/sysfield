import { useEffect, useState } from "react";
import { Moon, Sun } from "lucide-react";
import { Button } from "@sysfield/ui/button";

const STORAGE_KEY = "cyberfield_theme";

// 主题切换：切换 <html> 上的 .dark 类，浅色 / 深色（cyberfield 深色科技风）。
export function ThemeToggle() {
  const [dark, setDark] = useState(() =>
    document.documentElement.classList.contains("dark"),
  );

  useEffect(() => {
    document.documentElement.classList.toggle("dark", dark);
    localStorage.setItem(STORAGE_KEY, dark ? "dark" : "light");
  }, [dark]);

  return (
    <Button
      variant="ghost"
      size="icon-sm"
      onClick={() => setDark(!dark)}
      aria-label={dark ? "切换到浅色" : "切换到深色"}
    >
      {dark ? <Sun /> : <Moon />}
    </Button>
  );
}
