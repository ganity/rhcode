"use client";

import Link from "next/link";
import { usePathname } from "next/navigation";
import { useTheme } from "./ThemeProvider";

const NAV_ITEMS = [
  { href: "/sessions", label: "会话", icon: "□" },
  { href: "/tasks", label: "任务", icon: "◎" },
  { href: "/approvals", label: "审批", icon: "⚡" },
  { href: "/settings", label: "设置", icon: "⚙" },
];

export default function NavBar() {
  const pathname = usePathname();
  const { theme, toggle } = useTheme();

  return (
    <nav className="h-12 flex items-center justify-between px-4 border-b border-zinc-800 dark:border-zinc-800 light:border-zinc-200 bg-zinc-900 dark:bg-zinc-900 light:bg-white shrink-0">
      <div className="flex items-center gap-1">
        <Link href="/sessions" className="text-sm font-bold tracking-tight text-zinc-100 dark:text-zinc-100 light:text-zinc-900 mr-6">
          rhcode
        </Link>
        {NAV_ITEMS.map((item) => {
          const active = pathname.startsWith(item.href);
          return (
            <Link
              key={item.href}
              href={item.href}
              className={`px-3 py-1.5 rounded text-xs font-medium transition-colors ${
                active
                  ? "bg-zinc-800 dark:bg-zinc-800 light:bg-zinc-100 text-zinc-100 dark:text-zinc-100 light:text-zinc-900"
                  : "text-zinc-400 dark:text-zinc-400 light:text-zinc-500 hover:text-zinc-200 dark:hover:text-zinc-200 light:hover:text-zinc-700"
              }`}
            >
              <span className="mr-1">{item.icon}</span>
              {item.label}
            </Link>
          );
        })}
      </div>
      <div className="flex items-center gap-3">
        <button
          onClick={toggle}
          className="text-zinc-400 hover:text-zinc-200 dark:hover:text-zinc-200 light:hover:text-zinc-700 text-xs"
          title={theme === "dark" ? "切换亮色" : "切换暗色"}
        >
          {theme === "dark" ? "☀" : "☾"}
        </button>
      </div>
    </nav>
  );
}
