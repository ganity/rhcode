"use client";

import Link from "next/link";
import { useState } from "react";
import {
  useTasks,
  useProjects,
  useWorkspaces,
  useSkills,
  Task,
  Project,
  Workspace,
  Skill,
} from "@/hooks/useApi";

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

const statusOrder: Record<string, number> = {
  running: 0,
  pending: 1,
  failed: 2,
  completed: 3,
  cancelled: 4,
};

const sortOptions = [
  { value: "newest", label: "最新创建" },
  { value: "oldest", label: "最早创建" },
  { value: "updated", label: "最近更新" },
  { value: "status", label: "按状态分组" },
] as const;

type SortMode = (typeof sortOptions)[number]["value"];

function formatDate(ts: number | null | undefined): string {
  if (!ts) return "-";
  return new Date(ts * 1000).toLocaleString("zh-CN", {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}

function projectName(projects: Project[], id: string) {
  return projects.find((p) => p.id === id)?.name || "未选择项目";
}

function workspaceLabel(workspaces: Workspace[], id?: string) {
  const ws = workspaces.find((w) => w.id === id);
  if (!ws) return "未选择工作区";
  return `${ws.name} · ${ws.path}`;
}

function skillName(skills: Skill[], id?: string) {
  if (!id) return "直接 Prompt";
  return skills.find((skill) => skill.id === id)?.name || id;
}

function taskSearchText(task: Task) {
  return [task.id, task.title, task.description, task.result, task.error]
    .filter(Boolean)
    .join("\n")
    .toLowerCase();
}

function compareTasks(a: Task, b: Task, sortBy: SortMode) {
  if (sortBy === "oldest") {
    return (a.created_at || 0) - (b.created_at || 0);
  }

  if (sortBy === "updated") {
    return (b.updated_at || b.created_at || 0) - (a.updated_at || a.created_at || 0);
  }

  if (sortBy === "status") {
    const rankDiff = (statusOrder[a.status] ?? 99) - (statusOrder[b.status] ?? 99);
    if (rankDiff !== 0) return rankDiff;
    return (b.updated_at || b.created_at || 0) - (a.updated_at || a.created_at || 0);
  }

  return (b.created_at || 0) - (a.created_at || 0);
}

function StatCard({
  label,
  value,
  accent,
}: {
  label: string;
  value: number;
  accent: string;
}) {
  return (
    <div className="rounded-xl border border-zinc-800 dark:border-zinc-800 light:border-zinc-200 bg-zinc-900/70 dark:bg-zinc-900/70 light:bg-white p-3">
      <div className="text-[11px] text-zinc-500">{label}</div>
      <div className={`mt-2 text-xl font-semibold ${accent}`}>{value}</div>
    </div>
  );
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
  const [projectQuery, setProjectQuery] = useState("");
  const [projectPickerOpen, setProjectPickerOpen] = useState(false);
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
  const visibleProjects = projects.filter((p) => {
    const q = projectQuery.trim().toLowerCase();
    if (!q) return true;
    return p.name.toLowerCase().includes(q) || (p.description || "").toLowerCase().includes(q);
  });

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!projectId || !title.trim()) return;
    setLoading(true);
    try {
      await onCreate({
        project_id: projectId,
        title: title.trim(),
        description: description.trim() || undefined,
        input: description.trim() || title.trim(),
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
      setProjectQuery("");
      onClose();
    } finally {
      setLoading(false);
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/60">
      <div className="max-h-[85vh] w-[min(92vw,520px)] overflow-auto rounded-xl border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 bg-zinc-900 dark:bg-zinc-900 light:bg-white shadow-2xl">
        <div className="border-b border-zinc-800 p-4 dark:border-zinc-800 light:border-zinc-200">
          <h2 className="text-sm font-semibold dark:text-zinc-100 light:text-zinc-900">新建任务</h2>
          <p className="mt-1 text-[11px] leading-5 text-zinc-500">
            创建后会自动进入队列，并启动一个新的执行会话；不会在当前聊天会话里执行。
          </p>
        </div>
        <form onSubmit={handleSubmit} className="space-y-3 p-4">
          <div>
            <label className="mb-1 block text-[11px] text-zinc-400">项目 *</label>
            <button
              type="button"
              onClick={() => setProjectPickerOpen(true)}
              className="flex w-full items-center justify-between rounded border border-zinc-700 bg-zinc-800 px-3 py-2 text-left text-sm text-zinc-200 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200 light:border-zinc-300 light:bg-zinc-50 light:text-zinc-800"
            >
              <span className="truncate">{projectId ? projectName(projects, projectId) : "选择项目"}</span>
              <span className="text-zinc-500">⌄</span>
            </button>
            {projectId && (
              <div className="mt-2 text-[11px] text-zinc-500">
                {projects.find((p) => p.id === projectId)?.description || "无项目描述"}
              </div>
            )}
          </div>
          <div>
            <label className="mb-1 block text-[11px] text-zinc-400">标题 *</label>
            <input
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              className="w-full rounded border border-zinc-700 bg-zinc-800 px-3 py-2 text-sm text-zinc-200 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200 light:border-zinc-300 light:bg-zinc-50 light:text-zinc-800"
              placeholder="任务标题"
            />
          </div>
          <div>
            <label className="mb-1 block text-[11px] text-zinc-400">描述 / Prompt</label>
            <textarea
              value={description}
              onChange={(e) => setDescription(e.target.value)}
              rows={3}
              className="w-full resize-none rounded border border-zinc-700 bg-zinc-800 px-3 py-2 text-sm text-zinc-200 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200 light:border-zinc-300 light:bg-zinc-50 light:text-zinc-800"
              placeholder="任务输入..."
            />
          </div>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div>
              <label className="mb-1 block text-[11px] text-zinc-400">工作区</label>
              <select
                value={workspaceId}
                onChange={(e) => setWorkspaceId(e.target.value)}
                className="w-full rounded border border-zinc-700 bg-zinc-800 px-3 py-2 text-sm text-zinc-200 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200 light:border-zinc-300 light:bg-zinc-50 light:text-zinc-800"
              >
                <option value="">选择工作区</option>
                {filteredWorkspaces.map((w) => (
                  <option key={w.id} value={w.id}>
                    {w.name} · {w.path}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label className="mb-1 block text-[11px] text-zinc-400">技能</label>
              <select
                value={skillId}
                onChange={(e) => setSkillId(e.target.value)}
                className="w-full rounded border border-zinc-700 bg-zinc-800 px-3 py-2 text-sm text-zinc-200 dark:border-zinc-700 dark:bg-zinc-800 dark:text-zinc-200 light:border-zinc-300 light:bg-zinc-50 light:text-zinc-800"
              >
                <option value="">直接 prompt</option>
                {skills.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            </div>
          </div>
          <div>
            <label className="mb-1 block text-[11px] text-zinc-400">引擎</label>
            <div className="flex gap-2">
              {(["codex", "claude"] as const).map((t) => (
                <button
                  key={t}
                  type="button"
                  onClick={() => setAgentType(t)}
                  className={`flex-1 rounded border py-1.5 text-xs font-medium transition-colors ${
                    agentType === t
                      ? t === "codex"
                        ? "border-green-500 bg-green-600/20 text-green-400"
                        : "border-blue-500 bg-blue-600/20 text-blue-400"
                      : "border-zinc-700 bg-zinc-800 text-zinc-400 dark:border-zinc-700 dark:bg-zinc-800 light:border-zinc-300 light:bg-zinc-50"
                  }`}
                >
                  {t === "codex" ? "Codex" : "Claude Code"}
                </button>
              ))}
            </div>
          </div>
          <div className="flex gap-2 pt-1">
            <button
              type="button"
              onClick={onClose}
              className="flex-1 rounded border border-zinc-700 py-2 text-sm text-zinc-400 transition-colors hover:bg-zinc-800 dark:border-zinc-700 dark:hover:bg-zinc-800 light:border-zinc-300 light:hover:bg-zinc-50"
            >
              取消
            </button>
            <button
              type="submit"
              disabled={loading || !projectId || !title.trim()}
              className="flex-1 rounded bg-blue-600 py-2 text-sm font-medium transition-colors hover:bg-blue-500 disabled:opacity-40"
            >
              {loading ? "创建中..." : "创建"}
            </button>
          </div>
        </form>
      </div>

      {projectPickerOpen && (
        <div className="fixed inset-0 z-10 bg-black/70 p-3 sm:p-6" onClick={() => setProjectPickerOpen(false)}>
          <div
            className="mx-auto flex h-full max-h-[85vh] w-full max-w-xl flex-col overflow-hidden rounded-2xl border border-zinc-700 bg-zinc-950 shadow-2xl"
            onClick={(e) => e.stopPropagation()}
          >
            <div className="border-b border-zinc-800 p-4">
              <div className="text-sm font-semibold text-zinc-100">选择项目</div>
              <p className="mt-1 text-[11px] leading-5 text-zinc-500">
                项目只做逻辑分组。选择后，下面的工作区会按该项目过滤。
              </p>
              <input
                autoFocus
                value={projectQuery}
                onChange={(e) => setProjectQuery(e.target.value)}
                placeholder="搜索项目名称或描述..."
                className="mt-3 w-full rounded-lg border border-zinc-700 bg-zinc-900 px-3 py-2 text-sm text-zinc-100 outline-none"
              />
            </div>
            <div className="flex-1 overflow-y-auto p-2">
              {visibleProjects.map((p) => {
                const wsCount = workspaces.filter((w) => w.project_id === p.id).length;
                const active = p.id === projectId;
                return (
                  <button
                    key={p.id}
                    type="button"
                    onClick={() => {
                      setProjectId(p.id);
                      setWorkspaceId("");
                      setProjectPickerOpen(false);
                    }}
                    className={`mb-2 w-full rounded-xl border p-3 text-left transition-colors ${
                      active
                        ? "border-blue-500/50 bg-blue-500/10"
                        : "border-zinc-800 bg-zinc-900 hover:bg-zinc-800/60"
                    }`}
                  >
                    <div className="flex items-center justify-between gap-3">
                      <div className="min-w-0">
                        <div className="truncate text-sm font-medium text-zinc-100">{p.name}</div>
                        <div className="mt-1 text-[11px] leading-5 text-zinc-500">{p.description || "无项目描述"}</div>
                      </div>
                      {active && <div className="shrink-0 text-xs text-blue-400">已选择</div>}
                    </div>
                    <div className="mt-2 text-[11px] text-zinc-600">{wsCount} 个工作区</div>
                  </button>
                );
              })}
              {visibleProjects.length === 0 && (
                <div className="flex h-32 items-center justify-center text-sm text-zinc-500">没有匹配的项目</div>
              )}
            </div>
          </div>
        </div>
      )}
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
  const [sortBy, setSortBy] = useState<SortMode>("updated");
  const [query, setQuery] = useState("");
  const [expandedId, setExpandedId] = useState<string | null>(null);

  const statusCounts = tasks.reduce<Record<string, number>>((acc, task) => {
    acc[task.status] = (acc[task.status] || 0) + 1;
    return acc;
  }, {});

  const statusFilters = [
    "all",
    ...Object.keys({ ...statusLabels, ...statusCounts }).sort((a, b) => {
      return (statusOrder[a] ?? 99) - (statusOrder[b] ?? 99) || a.localeCompare(b, "zh-CN");
    }),
  ];

  const trimmedQuery = query.trim().toLowerCase();

  const filtered = tasks
    .filter((task) => (statusFilter === "all" ? true : task.status === statusFilter))
    .filter((task) => (trimmedQuery ? taskSearchText(task).includes(trimmedQuery) : true))
    .sort((a, b) => compareTasks(a, b, sortBy));

  const totalCount = tasks.length;
  const runningCount = statusCounts.running || 0;
  const pendingCount = statusCounts.pending || 0;
  const completedCount = statusCounts.completed || 0;
  const failedCount = statusCounts.failed || 0;

  const hasFilters = statusFilter !== "all" || Boolean(trimmedQuery);

  if (loading) {
    return <div className="flex flex-1 items-center justify-center text-sm text-zinc-500">加载中...</div>;
  }

  return (
    <div className="flex-1 overflow-auto p-4 sm:p-6">
      <div className="mx-auto max-w-6xl">
        <div className="mb-6 flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
          <div>
            <h1 className="text-lg font-bold dark:text-zinc-100 light:text-zinc-900">任务</h1>
            <p className="mt-1 text-xs text-zinc-500">{tasks.length} 个任务 · 创建后自动启动新会话执行</p>
          </div>
          <button
            onClick={() => setShowCreate(true)}
            className="w-full rounded-lg bg-blue-600 px-4 py-2 text-sm font-medium transition-colors hover:bg-blue-500 sm:w-auto"
          >
            + 新建任务
          </button>
        </div>

        <div className="mb-4 grid grid-cols-2 gap-3 lg:grid-cols-5">
          <StatCard label="全部任务" value={totalCount} accent="text-zinc-100 dark:text-zinc-100 light:text-zinc-900" />
          <StatCard label="运行中" value={runningCount} accent="text-blue-400" />
          <StatCard label="等待中" value={pendingCount} accent="text-zinc-300 dark:text-zinc-300 light:text-zinc-700" />
          <StatCard label="已完成" value={completedCount} accent="text-green-400" />
          <StatCard label="失败" value={failedCount} accent="text-red-400" />
        </div>

        <div className="mb-4 rounded-xl border border-zinc-800 dark:border-zinc-800 light:border-zinc-200 bg-zinc-900/60 dark:bg-zinc-900/60 light:bg-white p-3">
          <div className="flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between">
            <div className="flex-1">
              <label className="mb-1 block text-[11px] text-zinc-500">搜索任务</label>
              <input
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder="按任务 ID、标题、描述、结果或错误搜索..."
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950/60 px-3 py-2 text-sm text-zinc-100 outline-none placeholder:text-zinc-500 dark:border-zinc-700 dark:bg-zinc-950/60 light:border-zinc-300 light:bg-zinc-50 light:text-zinc-900"
              />
            </div>
            <div className="w-full lg:w-56">
              <label className="mb-1 block text-[11px] text-zinc-500">排序方式</label>
              <select
                value={sortBy}
                onChange={(e) => setSortBy(e.target.value as SortMode)}
                className="w-full rounded-lg border border-zinc-700 bg-zinc-950/60 px-3 py-2 text-sm text-zinc-100 outline-none dark:border-zinc-700 dark:bg-zinc-950/60 light:border-zinc-300 light:bg-zinc-50 light:text-zinc-900"
              >
                {sortOptions.map((option) => (
                  <option key={option.value} value={option.value}>
                    {option.label}
                  </option>
                ))}
              </select>
            </div>
          </div>
          <div className="mt-3 flex flex-wrap items-center gap-2 text-[11px] text-zinc-500">
            <span>当前结果：{filtered.length}</span>
            {trimmedQuery && <span>关键词：{query.trim()}</span>}
            {statusFilter !== "all" && <span>状态：{statusLabels[statusFilter] || statusFilter}</span>}
            {hasFilters && (
              <button
                type="button"
                onClick={() => {
                  setQuery("");
                  setStatusFilter("all");
                }}
                className="rounded border border-zinc-700 px-2 py-1 text-zinc-300 transition-colors hover:bg-zinc-800 dark:border-zinc-700 light:border-zinc-300 light:text-zinc-700 light:hover:bg-zinc-100"
              >
                清空筛选
              </button>
            )}
          </div>
        </div>

        <div className="mb-4 flex w-full gap-1 overflow-x-auto rounded-lg bg-zinc-900 p-1 dark:bg-zinc-900 light:bg-zinc-100 sm:w-fit">
          {statusFilters.map((status) => {
            const count = status === "all" ? tasks.length : statusCounts[status] || 0;
            return (
              <button
                key={status}
                onClick={() => setStatusFilter(status)}
                className={`rounded px-3 py-1 text-xs font-medium transition-colors ${
                  statusFilter === status
                    ? "bg-zinc-700 shadow-sm dark:bg-zinc-700 dark:text-zinc-100 light:bg-white light:text-zinc-900"
                    : "text-zinc-400"
                }`}
              >
                {status === "all" ? "全部" : statusLabels[status] || status} ({count})
              </button>
            );
          })}
        </div>

        {filtered.length === 0 ? (
          <div className="flex flex-col items-center justify-center rounded-2xl border border-dashed border-zinc-800 bg-zinc-900/40 px-6 py-16 text-center dark:border-zinc-800 dark:bg-zinc-900/40 light:border-zinc-200 light:bg-white">
            <div className="text-base font-medium dark:text-zinc-100 light:text-zinc-900">
              {tasks.length === 0 ? "还没有任务" : "没有匹配的任务"}
            </div>
            <p className="mt-2 max-w-xl text-sm leading-6 text-zinc-500">
              {tasks.length === 0
                ? "你可以先创建一个任务，让系统自动新建会话执行。适合把一次性需求、Prompt 或技能调用放入队列。"
                : "可以尝试更换搜索关键词、切换状态筛选，或清空筛选条件后查看全部任务。"}
            </p>
            <div className="mt-4 flex flex-wrap items-center justify-center gap-2">
              {tasks.length === 0 ? (
                <button
                  onClick={() => setShowCreate(true)}
                  className="rounded-lg bg-blue-600 px-4 py-2 text-sm font-medium transition-colors hover:bg-blue-500"
                >
                  立即创建任务
                </button>
              ) : (
                <button
                  type="button"
                  onClick={() => {
                    setQuery("");
                    setStatusFilter("all");
                  }}
                  className="rounded-lg border border-zinc-700 px-4 py-2 text-sm text-zinc-300 transition-colors hover:bg-zinc-800 dark:border-zinc-700 light:border-zinc-300 light:text-zinc-700 light:hover:bg-zinc-100"
                >
                  查看全部任务
                </button>
              )}
            </div>
          </div>
        ) : (
          <div className="space-y-3">
            {filtered.map((task) => {
              const isExpanded = expandedId === task.id;
              return (
                <div
                  key={task.id}
                  className="rounded-lg border border-zinc-800 bg-zinc-900 dark:border-zinc-800 dark:bg-zinc-900 light:border-zinc-200 light:bg-white"
                >
                  <div
                    className="cursor-pointer p-3 transition-colors hover:bg-zinc-800/50 dark:hover:bg-zinc-800/50 light:hover:bg-zinc-50"
                    onClick={() => setExpandedId(isExpanded ? null : task.id)}
                  >
                    <div className="flex flex-col gap-3 lg:flex-row lg:items-start lg:justify-between">
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <span
                            className={`shrink-0 rounded-full border px-2 py-0.5 text-[10px] font-medium ${statusPalette[task.status] || statusPalette.pending}`}
                          >
                            {statusLabels[task.status] || task.status}
                          </span>
                          <span className="truncate text-sm font-medium dark:text-zinc-100 light:text-zinc-900">{task.title}</span>
                          <span className="rounded bg-zinc-800 px-2 py-0.5 text-[10px] uppercase text-zinc-400 dark:bg-zinc-800 light:bg-zinc-100">
                            {task.agent_type || "codex"}
                          </span>
                          {task.skill_id && (
                            <span className="rounded bg-violet-500/10 px-2 py-0.5 text-[10px] text-violet-300">
                              技能：{skillName(skills, task.skill_id)}
                            </span>
                          )}
                        </div>
                        <div className="mt-2 flex flex-wrap items-center gap-x-4 gap-y-1 text-[11px] text-zinc-500">
                          <span>ID：<span className="font-mono">{task.id}</span></span>
                          <span>项目：{projectName(projects, task.project_id)}</span>
                          <span className="max-w-[24rem] truncate">工作区：{workspaceLabel(workspaces, task.workspace_id)}</span>
                          <span>创建：{formatDate(task.created_at)}</span>
                          <span>更新：{formatDate(task.updated_at || task.created_at)}</span>
                        </div>
                        {task.description && (
                          <p className="mt-2 line-clamp-2 text-xs leading-5 text-zinc-400">{task.description}</p>
                        )}
                      </div>

                      <div className="flex flex-wrap items-center gap-x-3 gap-y-2 text-[11px] text-zinc-500 lg:justify-end">
                        {task.started_at && <span>开始：{formatDate(task.started_at)}</span>}
                        {task.completed_at && <span>完成：{formatDate(task.completed_at)}</span>}
                        {task.session_id && (
                          <Link
                            href={`/sessions/${task.session_id}`}
                            onClick={(e) => e.stopPropagation()}
                            className="text-blue-400 hover:underline"
                          >
                            打开执行会话
                          </Link>
                        )}
                        <span className="text-zinc-600">{isExpanded ? "▲" : "▼"}</span>
                      </div>
                    </div>
                  </div>

                  {isExpanded && (
                    <div className="space-y-3 border-t border-zinc-800/50 p-3 dark:border-zinc-800/50 light:border-zinc-200/50">
                      <div className="grid gap-2 rounded bg-zinc-950/40 p-3 text-[11px] text-zinc-500 sm:grid-cols-2 xl:grid-cols-3">
                        <div>
                          任务 ID：<span className="font-mono text-zinc-300">{task.id}</span>
                        </div>
                        <div>
                          项目：<span className="text-zinc-300">{projectName(projects, task.project_id)}</span>
                        </div>
                        <div>
                          工作区：<span className="break-all font-mono text-zinc-300">{workspaceLabel(workspaces, task.workspace_id)}</span>
                        </div>
                        <div>
                          技能：<span className="text-zinc-300">{skillName(skills, task.skill_id)}</span>
                        </div>
                        <div>
                          类型：<span className="text-zinc-300">{task.kind || "prompt"}</span>
                        </div>
                        <div>
                          引擎：<span className="text-zinc-300">{task.agent_type || "codex"}</span>
                        </div>
                        <div>
                          执行方式：<span className="text-zinc-300">自动新建会话</span>
                        </div>
                        <div>
                          会话：<span className="font-mono text-zinc-300">{task.session_id || "尚未创建"}</span>
                        </div>
                        <div>
                          创建时间：<span className="text-zinc-300">{formatDate(task.created_at)}</span>
                        </div>
                        <div>
                          更新时间：<span className="text-zinc-300">{formatDate(task.updated_at || task.created_at)}</span>
                        </div>
                        <div>
                          开始时间：<span className="text-zinc-300">{formatDate(task.started_at)}</span>
                        </div>
                        <div>
                          完成时间：<span className="text-zinc-300">{formatDate(task.completed_at)}</span>
                        </div>
                      </div>

                      {task.description && (
                        <div>
                          <div className="text-[10px] font-medium text-zinc-500">描述 / Prompt</div>
                          <div className="mt-1 rounded bg-zinc-800/50 p-2 text-xs leading-6 text-zinc-300 dark:bg-zinc-800/50 light:bg-zinc-50">
                            {task.description}
                          </div>
                        </div>
                      )}

                      {task.result && (
                        <div>
                          <span className="text-[10px] font-medium text-green-400">结果</span>
                          <pre className="mt-1 max-h-48 overflow-auto rounded bg-zinc-800/50 p-2 text-[11px] text-zinc-300 whitespace-pre-wrap break-all dark:bg-zinc-800/50 light:bg-zinc-50">
                            {task.result}
                          </pre>
                        </div>
                      )}

                      {task.error && (
                        <div>
                          <span className="text-[10px] font-medium text-red-400">错误</span>
                          <pre className="mt-1 max-h-48 overflow-auto rounded bg-zinc-800/50 p-2 text-[11px] text-red-300 whitespace-pre-wrap break-all dark:bg-zinc-800/50 light:bg-zinc-50">
                            {task.error}
                          </pre>
                        </div>
                      )}

                      <div className="flex gap-2 pt-1">
                        {task.status === "failed" && (
                          <button
                            onClick={() => retryTask(task.id)}
                            className="rounded bg-blue-600/15 px-2 py-1 text-[10px] text-blue-400 transition-colors hover:bg-blue-600/25"
                          >
                            重试
                          </button>
                        )}
                        {(task.status === "running" || task.status === "pending") && (
                          <button
                            onClick={() => cancelTask(task.id)}
                            className="rounded bg-yellow-600/15 px-2 py-1 text-[10px] text-yellow-400 transition-colors hover:bg-yellow-600/25"
                          >
                            取消
                          </button>
                        )}
                        {task.status !== "running" && (
                          <button
                            onClick={() => deleteTask(task.id)}
                            className="rounded bg-red-600/15 px-2 py-1 text-[10px] text-red-400 transition-colors hover:bg-red-600/25"
                          >
                            删除
                          </button>
                        )}
                      </div>
                    </div>
                  )}
                </div>
              );
            })}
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
