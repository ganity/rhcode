"use client";

import { Session } from "@/hooks/useApi";

interface SessionSidebarProps {
  sessions: Session[];
  activeSessionId: string | null;
  onSelect: (id: string) => void;
  onNewSession: () => void;
  onPause: (id: string) => void;
  onResume: (id: string) => void;
  onStop: (id: string) => void;
  onLogout: () => void;
}

const statusColors: Record<string, string> = {
  starting: "bg-yellow-500",
  idle: "bg-green-500",
  working: "bg-blue-500",
  waiting_approval: "bg-orange-500",
  paused: "bg-zinc-500",
  stopped: "bg-zinc-700",
  error: "bg-red-500",
};

const statusLabels: Record<string, string> = {
  starting: "Starting",
  idle: "Idle",
  working: "Working",
  waiting_approval: "Approval",
  paused: "Paused",
  stopped: "Stopped",
  error: "Error",
};

export default function SessionSidebar({
  sessions,
  activeSessionId,
  onSelect,
  onNewSession,
  onPause,
  onResume,
  onStop,
  onLogout,
}: SessionSidebarProps) {
  return (
    <aside className="w-64 border-r border-zinc-800 bg-zinc-900 flex flex-col">
      <div className="p-4 border-b border-zinc-800">
        <h1 className="text-lg font-semibold tracking-tight">rhcode</h1>
        <p className="text-xs text-zinc-500 mt-1">Remote Hosted Coding</p>
      </div>

      <nav className="flex-1 overflow-y-auto p-2 space-y-1">
        {sessions.length === 0 ? (
          <p className="text-sm text-zinc-500 p-2">No active sessions</p>
        ) : (
          sessions.map((sess) => (
            <div
              key={sess.id}
              onClick={() => onSelect(sess.id)}
              className={`p-2.5 rounded-lg cursor-pointer group transition-colors ${
                activeSessionId === sess.id
                  ? "bg-zinc-800 ring-1 ring-zinc-700"
                  : "hover:bg-zinc-800/50"
              }`}
            >
              <div className="flex items-center gap-2">
                <span
                  className={`w-2 h-2 rounded-full ${statusColors[sess.status] || "bg-zinc-600"}`}
                />
                <span className="text-sm font-medium truncate flex-1">
                  {sess.name}
                </span>
                <span className="text-[10px] text-zinc-500 uppercase">
                  {sess.agent_type}
                </span>
              </div>
              <div className="flex items-center gap-2 mt-1.5">
                <span className="text-[11px] text-zinc-500">
                  {statusLabels[sess.status] || sess.status}
                </span>
                <div className="flex-1" />
                <div className="opacity-0 group-hover:opacity-100 transition-opacity flex gap-1">
                  {sess.status === "paused" ? (
                    <button
                      onClick={(e) => {
                        e.stopPropagation();
                        onResume(sess.id);
                      }}
                      className="text-[10px] px-1.5 py-0.5 rounded bg-green-600/20 text-green-400 hover:bg-green-600/30"
                    >
                      Resume
                    </button>
                  ) : sess.status !== "stopped" ? (
                    <button
                      onClick={(e) => {
                        e.stopPropagation();
                        onPause(sess.id);
                      }}
                      className="text-[10px] px-1.5 py-0.5 rounded bg-yellow-600/20 text-yellow-400 hover:bg-yellow-600/30"
                    >
                      Pause
                    </button>
                  ) : null}
                  <button
                    onClick={(e) => {
                      e.stopPropagation();
                      onStop(sess.id);
                    }}
                    className="text-[10px] px-1.5 py-0.5 rounded bg-red-600/20 text-red-400 hover:bg-red-600/30"
                  >
                    Stop
                  </button>
                </div>
              </div>
            </div>
          ))
        )}
      </nav>

      <div className="p-2 border-t border-zinc-800 space-y-1.5">
        <button
          onClick={onNewSession}
          className="w-full rounded-lg bg-blue-600 px-3 py-2 text-sm font-medium hover:bg-blue-500 transition-colors"
        >
          + New Session
        </button>
        <button
          onClick={onLogout}
          className="w-full rounded-lg bg-zinc-800 px-3 py-1.5 text-xs text-zinc-400 hover:bg-zinc-700 hover:text-zinc-300 transition-colors"
        >
          Logout
        </button>
      </div>
    </aside>
  );
}
