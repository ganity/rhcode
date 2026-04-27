"use client";

import { useState } from "react";
import { useSessions, Session } from "@/hooks/useApi";
import NewSessionDialog from "@/components/NewSessionDialog";

const statusConfig: Record<string, { color: string; bg: string; label: string }> = {
  starting: { color: "text-yellow-400", bg: "bg-yellow-400/10", label: "启动中" },
  idle: { color: "text-green-400", bg: "bg-green-400/10", label: "空闲" },
  working: { color: "text-blue-400", bg: "bg-blue-400/10", label: "工作中" },
  waiting_approval: { color: "text-orange-400", bg: "bg-orange-400/10", label: "等待审批" },
  paused: { color: "text-zinc-400", bg: "bg-zinc-400/10", label: "已暂停" },
  stopped: { color: "text-zinc-500", bg: "bg-zinc-500/10", label: "已停止" },
  error: { color: "text-red-400", bg: "bg-red-400/10", label: "错误" },
};

function timeAgo(ts: number): string {
  const diff = Date.now() / 1000 - ts;
  if (diff < 60) return "刚刚";
  if (diff < 3600) return `${Math.floor(diff / 60)} 分钟前`;
  if (diff < 86400) return `${Math.floor(diff / 3600)} 小时前`;
  return `${Math.floor(diff / 86400)} 天前`;
}

function SessionCard({
  session,
  onPause,
  onResume,
  onStop,
}: {
  session: Session;
  onPause: (id: string) => void;
  onResume: (id: string) => void;
  onStop: (id: string) => void;
}) {
  const cfg = statusConfig[session.status] || { color: "text-zinc-400", bg: "bg-zinc-400/10", label: session.status };
  const isActive = session.status !== "stopped" && session.status !== "error";

  return (
    <a
      href={`/sessions/${session.id}`}
      className="block rounded-lg border border-zinc-800 dark:border-zinc-800 light:border-zinc-200 bg-zinc-900 dark:bg-zinc-900 light:bg-white hover:border-zinc-700 dark:hover:border-zinc-700 light:hover:border-zinc-300 transition-colors group"
    >
      <div className="p-4">
        <div className="flex items-center gap-3 mb-3">
          <div className="w-2 h-2 rounded-full shrink-0" style={{ backgroundColor: cfg.color.includes("yellow") ? "#facc15" : cfg.color.includes("green") ? "#4ade80" : cfg.color.includes("blue") ? "#60a5fa" : cfg.color.includes("orange") ? "#fb923c" : cfg.color.includes("red") ? "#f87171" : "#71717a" }} />
          <span className="text-sm font-medium truncate flex-1 dark:text-zinc-100 light:text-zinc-900">
            {session.name}
          </span>
          <span className={`text-[10px] font-medium px-2 py-0.5 rounded-full ${cfg.bg} ${cfg.color}`}>
            {cfg.label}
          </span>
        </div>

        <div className="flex min-w-0 items-center gap-4 text-[11px] text-zinc-500 dark:text-zinc-500 light:text-zinc-400 mb-3">
          <span className="uppercase font-medium">{session.agent_type}</span>
          <span className="truncate font-mono">{session.workspace}</span>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-[11px] text-zinc-600 dark:text-zinc-600 light:text-zinc-400">
            活跃: {timeAgo(session.last_active_at)}
          </span>
          <div className="flex gap-1.5 opacity-100 transition-opacity md:opacity-0 md:group-hover:opacity-100" onClick={(e) => e.preventDefault()}>
            {session.status === "paused" ? (
              <button
                onClick={() => onResume(session.id)}
                className="text-[10px] px-2 py-1 rounded bg-green-600/15 text-green-400 hover:bg-green-600/25 transition-colors"
              >
                恢复
              </button>
            ) : isActive ? (
              <button
                onClick={() => onPause(session.id)}
                className="text-[10px] px-2 py-1 rounded bg-yellow-600/15 text-yellow-400 hover:bg-yellow-600/25 transition-colors"
              >
                暂停
              </button>
            ) : null}
            <button
              onClick={() => onStop(session.id)}
              className="text-[10px] px-2 py-1 rounded bg-red-600/15 text-red-400 hover:bg-red-600/25 transition-colors"
            >
              停止
            </button>
          </div>
        </div>
      </div>
    </a>
  );
}

export default function SessionsPage() {
  const { sessions, loading, createSession, pauseSession, resumeSession, stopSession } = useSessions();
  const [showNewDialog, setShowNewDialog] = useState(false);
  const [filter, setFilter] = useState<"all" | "active" | "stopped">("all");

  const filtered = sessions.filter((s) => {
    if (filter === "active") return s.status !== "stopped";
    if (filter === "stopped") return s.status === "stopped";
    return true;
  });

  const activeCount = sessions.filter((s) => s.status !== "stopped").length;

  if (loading) {
    return (
      <div className="flex-1 flex items-center justify-center text-zinc-500 text-sm">
        加载中...
      </div>
    );
  }

  return (
    <div className="flex-1 overflow-auto p-4 sm:p-6">
      <div className="max-w-5xl mx-auto">
        {/* Header */}
        <div className="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between mb-6">
          <div>
            <h1 className="text-lg font-bold dark:text-zinc-100 light:text-zinc-900">会话</h1>
            <p className="text-xs text-zinc-500 mt-1">
              {sessions.length} 个会话，{activeCount} 个活跃
            </p>
          </div>
          <button
            onClick={() => setShowNewDialog(true)}
            className="w-full px-4 py-2 rounded-lg bg-blue-600 hover:bg-blue-500 text-sm font-medium transition-colors sm:w-auto"
          >
            + 新建会话
          </button>
        </div>

        {/* Filter tabs */}
        <div className="flex w-full gap-1 mb-4 overflow-x-auto p-1 bg-zinc-900 dark:bg-zinc-900 light:bg-zinc-100 rounded-lg sm:w-fit">
          {(["all", "active", "stopped"] as const).map((f) => (
            <button
              key={f}
              onClick={() => setFilter(f)}
              className={`px-3 py-1 rounded text-xs font-medium transition-colors ${
                filter === f
                  ? "bg-zinc-700 dark:bg-zinc-700 light:bg-white dark:text-zinc-100 light:text-zinc-900 shadow-sm"
                  : "text-zinc-400 hover:text-zinc-300 dark:hover:text-zinc-300 light:hover:text-zinc-600"
              }`}
            >
              {f === "all" ? "全部" : f === "active" ? "活跃" : "已停止"}
            </button>
          ))}
        </div>

        {/* Session grid */}
        {filtered.length === 0 ? (
          <div className="flex flex-col items-center justify-center py-20 text-zinc-500">
            <div className="text-3xl mb-3 opacity-30">&gt;_</div>
            <p className="text-sm">
              {sessions.length === 0 ? "暂无会话，点击上方按钮创建" : "当前筛选条件下无会话"}
            </p>
          </div>
        ) : (
          <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-3">
            {filtered.map((session) => (
              <SessionCard
                key={session.id}
                session={session}
                onPause={pauseSession}
                onResume={resumeSession}
                onStop={stopSession}
              />
            ))}
          </div>
        )}
      </div>

      <NewSessionDialog
        open={showNewDialog}
        onClose={() => setShowNewDialog(false)}
        onCreate={async (name, agentType, workspace) => {
          await createSession(name, agentType, workspace);
          setShowNewDialog(false);
        }}
      />
    </div>
  );
}
