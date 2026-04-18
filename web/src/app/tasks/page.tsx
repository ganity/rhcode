"use client";

import { useState } from "react";
import Link from "next/link";
import { useTasks, useProjects, useWorkspaces, useSkills, Task, Project, Workspace, Skill } from "@/hooks/useApi";

const statusPalette: Record<string, string> = {
  pending: "bg-zinc-500/10 text-zinc-400 border-zinc-500/20",
  running: "bg-blue-500/10 text-blue-400 border-blue-500/20",
  completed: "bg-green-500/10 text-green-400 border-green-500/20",
  failed: "bg-red-500/10 text-red-400 border-red-500/20",
  cancelled: "bg-zinc-700/10 text-zinc-500 border-zinc-700/20",
};

const statusLabels: Record<string, string> = {
  pending: "等待中",
  running: "运行中",
  completed: "已完成",
  failed: "失败",
  cancelled: "已取消",
};

function formatDate(ts: number | null | undefined): string {
  if (!ts) return "-";
  return new Date(ts * 1000).toLocaleString("zh-CN", { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });
}

function CreateTaskDialog({
  open,
  onClose,
  projects,
  workspaces,
  skills,
  onCreate,
}: {
  open: boolean;
  onClose: () => void;
  projects: Project[];
  workspaces: Workspace[];
  skills: Skill[];
  onCreate: (payload: Partial<Task>) => Promise<Task>;
}) {
  const [projectId, setProjectId] = useState("");
  const [title, setTitle] = useState("");
  const [description, setDescription] = useState("");
  const [workspaceId, setWorkspaceId] = useState("");
  const [skillId, setSkillId] = useState("");
  const [agentType, setAgentType] = useState<"claude" | "codex">("codex");
  const [loading, setLoading] = useState(false);

  if (!open) return null;

  const filteredWorkspaces = projectId
    ? workspaces.filter((w) => w.project_id === projectId)
    : workspaces;

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!projectId || !title.trim()) return;
    setLoading(true);
    try {
      await onCreate({
        project_id: projectId,
        title: title.trim(),
        description: description.trim() || undefined,
        workspace_id: workspaceId || undefined,
        skill_id: skillId || undefined,
        kind: skillId ? "skill" : "prompt",
        agent_type: agentType,
        status: "pending",
      });
      setTitle("");
      setDescription("");
      setWorkspaceId("");
      setSkillId("");
      onClose();
    } finally {
      setLoading(false);
    }
  };

  return (
    <div className="fixed inset-0 bg-black/60 flex items-center justify-center z-50">
      <div className="bg-zinc-900 dark:bg-zinc-900 light:bg-white border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded-xl w-[480px] shadow-2xl max-h-[80vh] overflow-auto">
        <div className="p-4 border-b border-zinc-800 dark:border-zinc-800 light:border-zinc-200">
          <h2 className="text-sm font-semibold dark:text-zinc-100 light:text-zinc-900">新建任务</h2>
        </div>
        <form onSubmit={handleSubmit} className="p-4 space-y-3">
          <div>
            <label className="block text-[11px] text-zinc-400 mb-1">项目 *</label>
            <select value={projectId} onChange={(e) => setProjectId(e.target.value)} className="w-full bg-zinc-800 dark:bg-zinc-800 light:bg-zinc-50 border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded px-3 py-2 text-sm text-zinc-200 dark:text-zinc-200 light:text-zinc-800">
              <option value="">选择项目</option>
              {projects.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
            </select>
          </div>
          <div>
            <label className="block text-[11px] text-zinc-400 mb-1">标题 *</label>
            <input value={title} onChange={(e) => setTitle(e.target.value)} className="w-full bg-zinc-800 dark:bg-zinc-800 light:bg-zinc-50 border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded px-3 py-2 text-sm text-zinc-200 dark:text-zinc-200 light:text-zinc-800" placeholder="任务标题" />
          </div>
          <div>
            <label className="block text-[11px] text-zinc-400 mb-1">描述 / Prompt</label>
            <textarea value={description} onChange={(e) => setDescription(e.target.value)} rows={3} className="w-full bg-zinc-800 dark:bg-zinc-800 light:bg-zinc-50 border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded px-3 py-2 text-sm text-zinc-200 dark:text-zinc-200 light:text-zinc-800 resize-none" placeholder="任务输入..." />
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div>
              <label className="block text-[11px] text-zinc-400 mb-1">工作区</label>
              <select value={workspaceId} onChange={(e) => setWorkspaceId(e.target.value)} className="w-full bg-zinc-800 dark:bg-zinc-800 light:bg-zinc-50 border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded px-3 py-2 text-sm text-zinc-200 dark:text-zinc-200 light:text-zinc-800">
                <option value="">选择工作区</option>
                {filteredWorkspaces.map((w) => <option key={w.id} value={w.id}>{w.name}</option>)}
              </select>
            </div>
            <div>
              <label className="block text-[11px] text-zinc-400 mb-1">技能</label>
              <select value={skillId} onChange={(e) => setSkillId(e.target.value)} className="w-full bg-zinc-800 dark:bg-zinc-800 light:bg-zinc-50 border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded px-3 py-2 text-sm text-zinc-200 dark:text-zinc-200 light:text-zinc-800">
                <option value="">直接 prompt</option>
                {skills.map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}
              </select>
            </div>
          </div>
          <div>
            <label className="block text-[11px] text-zinc-400 mb-1">引擎</label>
            <div className="flex gap-2">
              {(["codex", "claude"] as const).map((t) => (
                <button
                  key={t}
                  type="button"
                  onClick={() => setAgentType(t)}
                  className={`flex-1 py-1.5 rounded text-xs font-medium border transition-colors ${
                    agentType === t
                      ? t === "codex"
                        ? "bg-green-600/20 border-green-500 text-green-400"
                        : "bg-blue-600/20 border-blue-500 text-blue-400"
                      : "bg-zinc-800 dark:bg-zinc-800 light:bg-zinc-50 border-zinc-700 dark:border-zinc-700 light:border-zinc-300 text-zinc-400"
                  }`}
                >
                  {t === "codex" ? "Codex" : "Claude Code"}
                </button>
              ))}
            </div>
          </div>
          <div className="flex gap-2 pt-1">
            <button type="button" onClick={onClose} className="flex-1 py-2 rounded text-sm text-zinc-400 border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 hover:bg-zinc-800 dark:hover:bg-zinc-800 light:hover:bg-zinc-50 transition-colors">取消</button>
            <button type="submit" disabled={loading || !projectId || !title.trim()} className="flex-1 py-2 rounded text-sm font-medium bg-blue-600 hover:bg-blue-500 disabled:opacity-40 transition-colors">
              {loading ? "创建中..." : "创建"}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}

export default function TasksPage() {
  const { tasks, loading, createTask, retryTask, cancelTask, deleteTask } = useTasks();
  const { projects } = useProjects();
  const { workspaces } = useWorkspaces();
  const { skills } = useSkills();
  const [showCreate, setShowCreate] = useState(false);
  const [statusFilter, setStatusFilter] = useState<string>("all");
  const [expandedId, setExpandedId] = useState<string | null>(null);

  const filtered = statusFilter === "all" ? tasks : tasks.filter((t) => t.status === statusFilter);

  const statusCounts = tasks.reduce<Record<string, number>>((acc, t) => {
    acc[t.status] = (acc[t.status] || 0) + 1;
    return acc;
  }, {});

  if (loading) {
    return (
      <div className="flex-1 flex items-center justify-center text-zinc-500 text-sm">加载中...</div>
    );
  }

  return (
    <div className="flex-1 overflow-auto p-6">
      <div className="max-w-5xl mx-auto">
        {/* Header */}
        <div className="flex items-center justify-between mb-6">
          <div>
            <h1 className="text-lg font-bold dark:text-zinc-100 light:text-zinc-900">任务</h1>
            <p className="text-xs text-zinc-500 mt-1">{tasks.length} 个任务</p>
          </div>
          <button
            onClick={() => setShowCreate(true)}
            className="px-4 py-2 rounded-lg bg-blue-600 hover:bg-blue-500 text-sm font-medium transition-colors"
          >
            + 新建任务
          </button>
        </div>

        {/* Filter */}
        <div className="flex gap-1 mb-4 p-1 bg-zinc-900 dark:bg-zinc-900 light:bg-zinc-100 rounded-lg w-fit">
          <button
            onClick={() => setStatusFilter("all")}
            className={`px-3 py-1 rounded text-xs font-medium transition-colors ${
              statusFilter === "all" ? "bg-zinc-700 dark:bg-zinc-700 light:bg-white dark:text-zinc-100 light:text-zinc-900 shadow-sm" : "text-zinc-400"
            }`}
          >
            全部 ({tasks.length})
          </button>
          {Object.entries(statusCounts).map(([status, count]) => (
            <button
              key={status}
              onClick={() => setStatusFilter(status)}
              className={`px-3 py-1 rounded text-xs font-medium transition-colors ${
                statusFilter === status ? "bg-zinc-700 dark:bg-zinc-700 light:bg-white dark:text-zinc-100 light:text-zinc-900 shadow-sm" : "text-zinc-400"
              }`}
            >
              {statusLabels[status] || status} ({count})
            </button>
          ))}
        </div>

        {/* Task list */}
        {filtered.length === 0 ? (
          <div className="flex flex-col items-center justify-center py-20 text-zinc-500">
            <p className="text-sm">暂无任务</p>
          </div>
        ) : (
          <div className="space-y-2">
            {filtered.map((task) => (
              <div
                key={task.id}
                className="rounded-lg border border-zinc-800 dark:border-zinc-800 light:border-zinc-200 bg-zinc-900 dark:bg-zinc-900 light:bg-white"
              >
                <div
                  className="flex items-center gap-3 p-3 cursor-pointer hover:bg-zinc-800/50 dark:hover:bg-zinc-800/50 light:hover:bg-zinc-50 transition-colors"
                  onClick={() => setExpandedId(expandedId === task.id ? null : task.id)}
                >
                  <span className={`text-[10px] font-medium px-2 py-0.5 rounded-full border ${statusPalette[task.status] || statusPalette.pending}`}>
                    {statusLabels[task.status] || task.status}
                  </span>
                  <span className="text-sm font-medium flex-1 truncate dark:text-zinc-100 light:text-zinc-900">{task.title}</span>
                  <span className="text-[10px] uppercase text-zinc-500">{task.agent_type || "codex"}</span>
                  <span className="text-[11px] text-zinc-600">{formatDate(task.created_at)}</span>
                  {task.session_id && (
                    <Link
                      href={`/sessions/${task.session_id}`}
                      onClick={(e) => e.stopPropagation()}
                      className="text-[10px] text-blue-400 hover:underline"
                    >
                      查看会话
                    </Link>
                  )}
                  <span className="text-zinc-600 text-xs">{expandedId === task.id ? "▲" : "▼"}</span>
                </div>

                {expandedId === task.id && (
                  <div className="border-t border-zinc-800/50 dark:border-zinc-800/50 light:border-zinc-200/50 p-3 space-y-2">
                    {task.description && (
                      <p className="text-xs text-zinc-400">{task.description}</p>
                    )}
                    {task.result && (
                      <div>
                        <span className="text-[10px] text-green-400 font-medium">结果</span>
                        <pre className="mt-1 text-[11px] text-zinc-300 whitespace-pre-wrap break-all max-h-48 overflow-auto bg-zinc-800/50 dark:bg-zinc-800/50 light:bg-zinc-50 rounded p-2">
                          {task.result}
                        </pre>
                      </div>
                    )}
                    {task.error && (
                      <div>
                        <span className="text-[10px] text-red-400 font-medium">错误</span>
                        <pre className="mt-1 text-[11px] text-red-300 whitespace-pre-wrap break-all max-h-48 overflow-auto bg-zinc-800/50 dark:bg-zinc-800/50 light:bg-zinc-50 rounded p-2">
                          {task.error}
                        </pre>
                      </div>
                    )}
                    <div className="flex gap-2 pt-1">
                      {task.status === "failed" && (
                        <button onClick={() => retryTask(task.id)} className="text-[10px] px-2 py-1 rounded bg-blue-600/15 text-blue-400 hover:bg-blue-600/25 transition-colors">重试</button>
                      )}
                      {(task.status === "running" || task.status === "pending") && (
                        <button onClick={() => cancelTask(task.id)} className="text-[10px] px-2 py-1 rounded bg-yellow-600/15 text-yellow-400 hover:bg-yellow-600/25 transition-colors">取消</button>
                      )}
                      {task.status !== "running" && (
                        <button onClick={() => deleteTask(task.id)} className="text-[10px] px-2 py-1 rounded bg-red-600/15 text-red-400 hover:bg-red-600/25 transition-colors">删除</button>
                      )}
                    </div>
                  </div>
                )}
              </div>
            ))}
          </div>
        )}
      </div>

      <CreateTaskDialog
        open={showCreate}
        onClose={() => setShowCreate(false)}
        projects={projects}
        workspaces={workspaces}
        skills={skills}
        onCreate={createTask}
      />
    </div>
  );
}
