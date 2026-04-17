"use client";

import { Session } from "@/hooks/useApi";

interface StatusBarProps {
  session: Session | null;
}

const statusColors: Record<string, string> = {
  starting: "text-yellow-400",
  idle: "text-green-400",
  working: "text-blue-400",
  waiting_approval: "text-orange-400",
  paused: "text-zinc-400",
  stopped: "text-zinc-500",
  error: "text-red-400",
};

export default function StatusBar({ session }: StatusBarProps) {
  if (!session) {
    return (
      <header className="h-10 border-b border-zinc-800 flex items-center px-4 text-sm text-zinc-500 shrink-0">
        rhcode — Select or create a session
      </header>
    );
  }

  return (
    <header className="h-10 border-b border-zinc-800 flex items-center px-4 text-sm shrink-0 gap-4">
      <span className="font-medium text-zinc-300">{session.name}</span>
      <span className="text-zinc-600">|</span>
      <span
        className={`${statusColors[session.status] || "text-zinc-400"} text-xs font-medium uppercase`}
      >
        {session.status.replace("_", " ")}
      </span>
      <span className="text-zinc-600">|</span>
      <span className="text-zinc-500 text-xs">
        {session.agent_type === "claude" ? "Claude Code" : "Codex"}
      </span>
      <span className="text-zinc-600">|</span>
      <span className="text-zinc-500 text-xs font-mono truncate">
        {session.workspace}
      </span>
    </header>
  );
}
