"use client";

import { useEffect, useState } from "react";
import {
  useProjects,
  useWorkspaces,
  useSkills,
  useRuntimeNodes,
  useSchedules,
  useAuditLog,
  useClaudeSettings,
  Project,
  Workspace,
  Skill,
  RuntimeNode,
  Schedule,
  AuditEntry,
} from "@/hooks/useApi";

// ─── Shared UI ───────────────────────────────────────────────────────

function SectionHeader({ title, count, onAdd }: { title: string; count: number; onAdd?: () => void }) {
  return (
    <div className="flex items-center justify-between mb-3">
      <div className="flex items-center gap-2">
        <h3 className="text-sm font-semibold dark:text-zinc-100 light:text-zinc-900">{title}</h3>
        <span className="text-[10px] text-zinc-500 bg-zinc-800 dark:bg-zinc-800 light:bg-zinc-100 px-1.5 py-0.5 rounded">{count}</span>
      </div>
      {onAdd && (
        <button onClick={onAdd} className="text-xs text-blue-400 hover:text-blue-300 transition-colors">
          + 添加
        </button>
      )}
    </div>
  );
}

function DeleteButton({ onClick }: { onClick: () => void }) {
  return (
    <button onClick={onClick} className="text-[10px] px-1.5 py-0.5 rounded text-zinc-500 hover:text-red-400 hover:bg-red-400/10 transition-colors">
      删除
    </button>
  );
}

// ─── Projects Section ────────────────────────────────────────────────

function ProjectsSection() {
  const { projects, createProject, deleteProject } = useProjects();
  const [name, setName] = useState("");
  const [desc, setDesc] = useState("");
  const [showForm, setShowForm] = useState(false);

  const handleCreate = async () => {
    if (!name.trim()) return;
    await createProject({ name: name.trim(), description: desc.trim() });
    setName("");
    setDesc("");
    setShowForm(false);
  };

  return (
    <section>
      <SectionHeader title="项目" count={projects.length} onAdd={() => setShowForm(!showForm)} />
      <div className="space-y-2">
        {projects.map((p) => (
          <div key={p.id} className="flex items-center gap-2 rounded-lg border border-zinc-800 dark:border-zinc-800 light:border-zinc-200 bg-zinc-900 dark:bg-zinc-900 light:bg-white px-3 py-2">
            <div className="flex-1 min-w-0">
              <div className="text-sm font-medium truncate dark:text-zinc-100 light:text-zinc-900">{p.name}</div>
              {p.description && <div className="text-[11px] text-zinc-500 truncate">{p.description}</div>}
            </div>
            <DeleteButton onClick={() => deleteProject(p.id)} />
          </div>
        ))}
        {showForm && (
          <div className="rounded-lg border border-blue-500/20 bg-blue-500/5 p-3 space-y-2">
            <input value={name} onChange={(e) => setName(e.target.value)} placeholder="项目名称" className="w-full bg-zinc-800 dark:bg-zinc-800 light:bg-white border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded px-3 py-1.5 text-sm text-zinc-200 dark:text-zinc-200 light:text-zinc-800" />
            <input value={desc} onChange={(e) => setDesc(e.target.value)} placeholder="描述（可选）" className="w-full bg-zinc-800 dark:bg-zinc-800 light:bg-white border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded px-3 py-1.5 text-sm text-zinc-200 dark:text-zinc-200 light:text-zinc-800" />
            <div className="flex gap-2">
              <button onClick={() => setShowForm(false)} className="text-xs text-zinc-400 px-2 py-1">取消</button>
              <button onClick={handleCreate} disabled={!name.trim()} className="text-xs px-3 py-1 rounded bg-blue-600 hover:bg-blue-500 disabled:opacity-40 transition-colors">创建</button>
            </div>
          </div>
        )}
      </div>
    </section>
  );
}

// ─── Workspaces Section ──────────────────────────────────────────────

function WorkspacesSection() {
  const { projects } = useProjects();
  const [selectedProject, setSelectedProject] = useState<string | null>(null);
  const { workspaces, createWorkspace, deleteWorkspace } = useWorkspaces(selectedProject);
  const [name, setName] = useState("");
  const [path, setPath] = useState("");
  const [showForm, setShowForm] = useState(false);

  const handleCreate = async () => {
    if (!selectedProject || !name.trim() || !path.trim()) return;
    await createWorkspace({
      project_id: selectedProject,
      name: name.trim(),
      path: path.trim(),
      description: "",
    });
    setName("");
    setPath("");
    setShowForm(false);
  };

  return (
    <section>
      <SectionHeader title="工作区" count={workspaces.length} onAdd={() => setShowForm(!showForm)} />
      <div className="mb-3">
        <select
          value={selectedProject || ""}
          onChange={(e) => setSelectedProject(e.target.value || null)}
          className="text-xs bg-zinc-800 dark:bg-zinc-800 light:bg-white border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded px-2 py-1 text-zinc-300 dark:text-zinc-300 light:text-zinc-700"
        >
          <option value="">所有项目</option>
          {projects.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
        </select>
      </div>
      <div className="space-y-2">
        {workspaces.map((w) => (
          <div key={w.id} className="flex items-center gap-2 rounded-lg border border-zinc-800 dark:border-zinc-800 light:border-zinc-200 bg-zinc-900 dark:bg-zinc-900 light:bg-white px-3 py-2">
            <div className="flex-1 min-w-0">
              <div className="text-sm font-medium truncate dark:text-zinc-100 light:text-zinc-900">{w.name}</div>
              <div className="text-[11px] text-zinc-500 font-mono truncate">{w.path}</div>
            </div>
            <DeleteButton onClick={() => deleteWorkspace(w.id)} />
          </div>
        ))}
        {showForm && (
          <div className="rounded-lg border border-blue-500/20 bg-blue-500/5 p-3 space-y-2">
            <select value={selectedProject || ""} onChange={(e) => setSelectedProject(e.target.value)} className="w-full text-xs bg-zinc-800 dark:bg-zinc-800 light:bg-white border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded px-2 py-1.5 text-zinc-300 dark:text-zinc-300 light:text-zinc-700">
              <option value="">选择项目</option>
              {projects.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
            </select>
            <input value={name} onChange={(e) => setName(e.target.value)} placeholder="工作区名称" className="w-full bg-zinc-800 dark:bg-zinc-800 light:bg-white border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded px-3 py-1.5 text-sm text-zinc-200 dark:text-zinc-200 light:text-zinc-800" />
            <input value={path} onChange={(e) => setPath(e.target.value)} placeholder="/path/to/repo" className="w-full bg-zinc-800 dark:bg-zinc-800 light:bg-white border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded px-3 py-1.5 text-sm text-zinc-200 dark:text-zinc-200 light:text-zinc-800 font-mono" />
            <div className="flex gap-2">
              <button onClick={() => setShowForm(false)} className="text-xs text-zinc-400 px-2 py-1">取消</button>
              <button onClick={handleCreate} disabled={!selectedProject || !name.trim() || !path.trim()} className="text-xs px-3 py-1 rounded bg-blue-600 hover:bg-blue-500 disabled:opacity-40 transition-colors">创建</button>
            </div>
          </div>
        )}
      </div>
    </section>
  );
}

// ─── Skills Section ──────────────────────────────────────────────────

function SkillsSection() {
  const { skills, createSkill, deleteSkill } = useSkills();
  const [name, setName] = useState("");
  const [content, setContent] = useState("");
  const [showForm, setShowForm] = useState(false);

  const handleCreate = async () => {
    if (!name.trim() || !content.trim()) return;
    await createSkill({ name: name.trim(), type: "prompt-template", description: "", content: content.trim() });
    setName("");
    setContent("");
    setShowForm(false);
  };

  return (
    <section>
      <SectionHeader title="技能" count={skills.length} onAdd={() => setShowForm(!showForm)} />
      <div className="space-y-2">
        {skills.map((s) => (
          <div key={s.id} className="rounded-lg border border-zinc-800 dark:border-zinc-800 light:border-zinc-200 bg-zinc-900 dark:bg-zinc-900 light:bg-white px-3 py-2">
            <div className="flex items-center justify-between">
              <div className="flex items-center gap-2">
                <span className="text-sm font-medium dark:text-zinc-100 light:text-zinc-900">{s.name}</span>
                <span className="text-[10px] uppercase text-zinc-500">{s.type}</span>
              </div>
              <DeleteButton onClick={() => deleteSkill(s.id)} />
            </div>
            <pre className="text-[11px] text-zinc-500 mt-1 line-clamp-2 whitespace-pre-wrap">{s.content}</pre>
          </div>
        ))}
        {showForm && (
          <div className="rounded-lg border border-blue-500/20 bg-blue-500/5 p-3 space-y-2">
            <input value={name} onChange={(e) => setName(e.target.value)} placeholder="技能名称" className="w-full bg-zinc-800 dark:bg-zinc-800 light:bg-white border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded px-3 py-1.5 text-sm text-zinc-200 dark:text-zinc-200 light:text-zinc-800" />
            <textarea value={content} onChange={(e) => setContent(e.target.value)} rows={4} placeholder="模板内容" className="w-full bg-zinc-800 dark:bg-zinc-800 light:bg-white border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded px-3 py-1.5 text-sm text-zinc-200 dark:text-zinc-200 light:text-zinc-800 resize-none font-mono" />
            <div className="flex gap-2">
              <button onClick={() => setShowForm(false)} className="text-xs text-zinc-400 px-2 py-1">取消</button>
              <button onClick={handleCreate} disabled={!name.trim() || !content.trim()} className="text-xs px-3 py-1 rounded bg-blue-600 hover:bg-blue-500 disabled:opacity-40 transition-colors">创建</button>
            </div>
          </div>
        )}
      </div>
    </section>
  );
}

// ─── Runtime Nodes Section ───────────────────────────────────────────

function RuntimeNodesSection() {
  const { runtimeNodes, createRuntimeNode, deleteRuntimeNode } = useRuntimeNodes();
  const [name, setName] = useState("");
  const [address, setAddress] = useState("");
  const [showForm, setShowForm] = useState(false);

  const handleCreate = async () => {
    if (!name.trim()) return;
    await createRuntimeNode({ name: name.trim(), address: address.trim() || undefined, status: "active" });
    setName("");
    setAddress("");
    setShowForm(false);
  };

  return (
    <section>
      <SectionHeader title="运行时节点" count={runtimeNodes.length} onAdd={() => setShowForm(!showForm)} />
      <div className="space-y-2">
        {runtimeNodes.map((n) => (
          <div key={n.id} className="flex items-center gap-2 rounded-lg border border-zinc-800 dark:border-zinc-800 light:border-zinc-200 bg-zinc-900 dark:bg-zinc-900 light:bg-white px-3 py-2">
            <div className="flex-1 min-w-0">
              <div className="text-sm font-medium dark:text-zinc-100 light:text-zinc-900">{n.name}</div>
              {n.address && <div className="text-[11px] text-zinc-500 font-mono truncate">{n.address}</div>}
            </div>
            <span className="text-[10px] text-zinc-500">{n.status}</span>
            <DeleteButton onClick={() => deleteRuntimeNode(n.id)} />
          </div>
        ))}
        {showForm && (
          <div className="rounded-lg border border-blue-500/20 bg-blue-500/5 p-3 space-y-2">
            <input value={name} onChange={(e) => setName(e.target.value)} placeholder="节点名称" className="w-full bg-zinc-800 dark:bg-zinc-800 light:bg-white border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded px-3 py-1.5 text-sm text-zinc-200 dark:text-zinc-200 light:text-zinc-800" />
            <input value={address} onChange={(e) => setAddress(e.target.value)} placeholder="地址（可选）" className="w-full bg-zinc-800 dark:bg-zinc-800 light:bg-white border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded px-3 py-1.5 text-sm text-zinc-200 dark:text-zinc-200 light:text-zinc-800 font-mono" />
            <div className="flex gap-2">
              <button onClick={() => setShowForm(false)} className="text-xs text-zinc-400 px-2 py-1">取消</button>
              <button onClick={handleCreate} disabled={!name.trim()} className="text-xs px-3 py-1 rounded bg-blue-600 hover:bg-blue-500 disabled:opacity-40 transition-colors">创建</button>
            </div>
          </div>
        )}
      </div>
    </section>
  );
}

// ─── Schedules Section ───────────────────────────────────────────────

function SchedulesSection() {
  const { schedules, createSchedule, deleteSchedule } = useSchedules();
  const [name, setName] = useState("");
  const [cron, setCron] = useState("");
  const [workspace, setWorkspace] = useState("");
  const [prompt, setPrompt] = useState("");
  const [agentType, setAgentType] = useState<"claude" | "codex">("codex");
  const [showForm, setShowForm] = useState(false);

  const handleCreate = async () => {
    if (!name.trim() || !cron.trim() || !workspace.trim()) return;
    await createSchedule({
      name: name.trim(),
      cron_expr: cron.trim(),
      agent_type: agentType,
      workspace: workspace.trim(),
      prompt: prompt.trim() || undefined,
      enabled: true,
    });
    setName("");
    setCron("");
    setWorkspace("");
    setPrompt("");
    setShowForm(false);
  };

  return (
    <section>
      <SectionHeader title="定时任务" count={schedules.length} onAdd={() => setShowForm(!showForm)} />
      <div className="space-y-2">
        {schedules.map((s) => (
          <div key={s.id} className="rounded-lg border border-zinc-800 dark:border-zinc-800 light:border-zinc-200 bg-zinc-900 dark:bg-zinc-900 light:bg-white px-3 py-2">
            <div className="flex items-center justify-between">
              <div className="flex items-center gap-2">
                <span className="text-sm font-medium dark:text-zinc-100 light:text-zinc-900">{s.name}</span>
                <span className={`text-[10px] px-1.5 py-0.5 rounded ${s.enabled ? "bg-green-400/10 text-green-400" : "bg-zinc-600/10 text-zinc-500"}`}>
                  {s.enabled ? "启用" : "禁用"}
                </span>
              </div>
              <DeleteButton onClick={() => deleteSchedule(s.id)} />
            </div>
            <div className="text-[11px] text-zinc-500 mt-1 font-mono">{s.cron_expr}</div>
            <div className="text-[11px] text-zinc-600 mt-0.5">{s.agent_type} · {s.workspace}</div>
          </div>
        ))}
        {showForm && (
          <div className="rounded-lg border border-blue-500/20 bg-blue-500/5 p-3 space-y-2">
            <input value={name} onChange={(e) => setName(e.target.value)} placeholder="任务名称" className="w-full bg-zinc-800 dark:bg-zinc-800 light:bg-white border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded px-3 py-1.5 text-sm text-zinc-200 dark:text-zinc-200 light:text-zinc-800" />
            <input value={cron} onChange={(e) => setCron(e.target.value)} placeholder="Cron 表达式 (如: 0 9 * * 1-5)" className="w-full bg-zinc-800 dark:bg-zinc-800 light:bg-white border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded px-3 py-1.5 text-sm text-zinc-200 dark:text-zinc-200 light:text-zinc-800 font-mono" />
            <input value={workspace} onChange={(e) => setWorkspace(e.target.value)} placeholder="工作目录" className="w-full bg-zinc-800 dark:bg-zinc-800 light:bg-white border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded px-3 py-1.5 text-sm text-zinc-200 dark:text-zinc-200 light:text-zinc-800 font-mono" />
            <textarea value={prompt} onChange={(e) => setPrompt(e.target.value)} rows={2} placeholder="Prompt（可选）" className="w-full bg-zinc-800 dark:bg-zinc-800 light:bg-white border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded px-3 py-1.5 text-sm text-zinc-200 dark:text-zinc-200 light:text-zinc-800 resize-none" />
            <div className="flex gap-2">
              {(["codex", "claude"] as const).map((t) => (
                <button key={t} type="button" onClick={() => setAgentType(t)} className={`flex-1 py-1.5 rounded text-xs font-medium border transition-colors ${agentType === t ? (t === "codex" ? "bg-green-600/20 border-green-500 text-green-400" : "bg-blue-600/20 border-blue-500 text-blue-400") : "bg-zinc-800 border-zinc-700 text-zinc-400"}`}>
                  {t === "codex" ? "Codex" : "Claude"}
                </button>
              ))}
            </div>
            <div className="flex gap-2">
              <button onClick={() => setShowForm(false)} className="text-xs text-zinc-400 px-2 py-1">取消</button>
              <button onClick={handleCreate} disabled={!name.trim() || !cron.trim() || !workspace.trim()} className="text-xs px-3 py-1 rounded bg-blue-600 hover:bg-blue-500 disabled:opacity-40 transition-colors">创建</button>
            </div>
          </div>
        )}
      </div>
    </section>
  );
}

// ─── Audit Log Section ───────────────────────────────────────────────

function ClaudeSection() {
  const { settings, loading, saveSettings } = useClaudeSettings();
  const [baseURL, setBaseURL] = useState("");
  const [authToken, setAuthToken] = useState("");
  const [replaceToken, setReplaceToken] = useState(false);
  const [disableTraffic, setDisableTraffic] = useState(false);
  const [skipPermissions, setSkipPermissions] = useState(true);
  const [saving, setSaving] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);

  useEffect(() => {
    if (settings) {
      setBaseURL(settings.base_url || "");
      setDisableTraffic(settings.disable_nonessential_traffic);
      setSkipPermissions(settings.dangerously_skip_permissions);
    }
  }, [settings]);

  const handleSave = async () => {
    setSaving(true);
    setNotice(null);
    try {
      await saveSettings({
        base_url: baseURL.trim(),
        auth_token: authToken,
        update_auth_token: replaceToken,
        disable_nonessential_traffic: disableTraffic,
        dangerously_skip_permissions: skipPermissions,
      });
      setAuthToken("");
      setReplaceToken(false);
      setNotice("Claude 默认启动配置已保存。新建/恢复的 Claude 会话会使用这些设置。");
    } catch (err) {
      setNotice(err instanceof Error ? err.message : "保存失败");
    } finally {
      setSaving(false);
    }
  };

  return (
    <section>
      <SectionHeader title="Claude" count={1} />
      <div className="rounded-lg border border-zinc-800 dark:border-zinc-800 light:border-zinc-200 bg-zinc-900 dark:bg-zinc-900 light:bg-white p-4 space-y-3">
        <p className="text-xs text-zinc-500">配置服务端 Claude 启动参数。新建、恢复和重建 Claude 会话时都会自动注入。</p>
        <div className="space-y-1">
          <label className="text-[11px] text-zinc-400">Anthropic Base URL</label>
          <input value={baseURL} onChange={(e) => setBaseURL(e.target.value)} placeholder="http://101.200.221.43:8012" className="w-full bg-zinc-800 dark:bg-zinc-800 light:bg-white border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded px-3 py-1.5 text-sm text-zinc-200 dark:text-zinc-200 light:text-zinc-800 font-mono" />
        </div>
        <div className="space-y-1">
          <label className="text-[11px] text-zinc-400">Anthropic Auth Token</label>
          <input value={authToken} onChange={(e) => setAuthToken(e.target.value)} type="password" placeholder={settings?.has_auth_token ? settings.auth_token_masked || "已保存" : "sk-..."} className="w-full bg-zinc-800 dark:bg-zinc-800 light:bg-white border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded px-3 py-1.5 text-sm text-zinc-200 dark:text-zinc-200 light:text-zinc-800 font-mono" />
          <label className="flex items-center gap-2 text-xs text-zinc-400">
            <input type="checkbox" checked={replaceToken} onChange={(e) => setReplaceToken(e.target.checked)} />
            更新保存的 Token
          </label>
        </div>
        <label className="flex items-center gap-2 text-sm text-zinc-300">
          <input type="checkbox" checked={disableTraffic} onChange={(e) => setDisableTraffic(e.target.checked)} />
          设置 `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`
        </label>
        <label className="flex items-center gap-2 text-sm text-zinc-300">
          <input type="checkbox" checked={skipPermissions} onChange={(e) => setSkipPermissions(e.target.checked)} />
          启动时添加 `--dangerously-skip-permissions`
        </label>
        {notice && <div className="text-xs text-zinc-500">{notice}</div>}
        <div className="flex justify-end">
          <button onClick={handleSave} disabled={loading || saving || (replaceToken && !authToken.trim())} className="text-xs px-3 py-1.5 rounded bg-blue-600 hover:bg-blue-500 disabled:opacity-40 transition-colors">
            {saving ? "保存中..." : "保存 Claude 设置"}
          </button>
        </div>
      </div>
    </section>
  );
}

function AuditLogSection() {
  const { entries, loading } = useAuditLog({ limit: 50 });

  return (
    <section>
      <SectionHeader title="审计日志" count={entries.length} />
      {entries.length === 0 ? (
        <p className="text-xs text-zinc-600 py-4 text-center">暂无日志</p>
      ) : (
        <div className="rounded-lg border border-zinc-800 dark:border-zinc-800 light:border-zinc-200 overflow-hidden">
          <table className="w-full text-[11px]">
            <thead>
              <tr className="bg-zinc-800/50 dark:bg-zinc-800/50 light:bg-zinc-50">
                <th className="text-left px-3 py-1.5 text-zinc-400 font-medium">时间</th>
                <th className="text-left px-3 py-1.5 text-zinc-400 font-medium">操作</th>
                <th className="text-left px-3 py-1.5 text-zinc-400 font-medium">执行者</th>
                <th className="text-left px-3 py-1.5 text-zinc-400 font-medium">详情</th>
              </tr>
            </thead>
            <tbody>
              {entries.slice(0, 50).map((entry) => (
                <tr key={entry.id} className="border-t border-zinc-800/50 dark:border-zinc-800/50 light:border-zinc-200/50">
                  <td className="px-3 py-1.5 text-zinc-500 whitespace-nowrap">
                    {new Date(entry.created_at * 1000).toLocaleString("zh-CN", { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", second: "2-digit" })}
                  </td>
                  <td className="px-3 py-1.5 text-zinc-300">{entry.action}</td>
                  <td className="px-3 py-1.5 text-zinc-400">{entry.actor}</td>
                  <td className="px-3 py-1.5 text-zinc-500 truncate max-w-xs">{entry.detail}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

// ─── Main Settings Page ──────────────────────────────────────────────

export default function SettingsPage() {
  return (
    <div className="flex-1 overflow-auto p-6">
      <div className="max-w-3xl mx-auto space-y-8">
        <div>
          <h1 className="text-lg font-bold dark:text-zinc-100 light:text-zinc-900">设置</h1>
          <p className="text-xs text-zinc-500 mt-1">管理项目、工作区、技能、运行时节点和定时任务</p>
        </div>

        <ProjectsSection />
        <WorkspacesSection />
        <SkillsSection />
        <ClaudeSection />
        <RuntimeNodesSection />
        <SchedulesSection />
        <AuditLogSection />
      </div>
    </div>
  );
}
