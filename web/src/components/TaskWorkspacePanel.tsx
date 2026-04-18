"use client";

import { useMemo, useState } from "react";
import {
  Project,
  Skill,
  Task,
  Workspace,
  useProjects,
  useSkills,
  useTasks,
  useWorkspaces,
} from "@/hooks/useApi";

function SectionTitle({ title, meta }: { title: string; meta?: string }) {
  return (
    <div className="flex items-center justify-between mb-2">
      <h3 className="text-xs font-semibold uppercase tracking-[0.2em] text-zinc-500">{title}</h3>
      {meta ? <span className="text-[10px] text-zinc-600">{meta}</span> : null}
    </div>
  );
}

function StatusBadge({ status }: { status: string }) {
  const palette: Record<string, string> = {
    pending: "bg-zinc-800 text-zinc-300",
    running: "bg-blue-500/15 text-blue-300",
    completed: "bg-green-500/15 text-green-300",
    failed: "bg-red-500/15 text-red-300",
    cancelled: "bg-zinc-700 text-zinc-300",
  };
  return (
    <span className={`text-[10px] px-2 py-0.5 rounded-full ${palette[status] || "bg-zinc-800 text-zinc-300"}`}>
      {status}
    </span>
  );
}

export default function TaskWorkspacePanel() {
  const { projects, createProject } = useProjects();
  const [activeProjectId, setActiveProjectId] = useState<string | null>(null);
  const { workspaces, createWorkspace } = useWorkspaces(activeProjectId);
  const { skills, createSkill } = useSkills();
  const { tasks, createTask } = useTasks(activeProjectId);

  const activeProject = useMemo(
    () => projects.find((p) => p.id === activeProjectId) || projects[0] || null,
    [projects, activeProjectId]
  );

  const [projectName, setProjectName] = useState("");
  const [workspaceName, setWorkspaceName] = useState("");
  const [workspacePath, setWorkspacePath] = useState("");
  const [skillName, setSkillName] = useState("");
  const [skillTemplate, setSkillTemplate] = useState("Task: {{ .Task.Title }}\nDescription: {{ .Task.Description }}");
  const [taskTitle, setTaskTitle] = useState("");
  const [taskInput, setTaskInput] = useState("");
  const [taskWorkspaceId, setTaskWorkspaceId] = useState("");
  const [taskSkillId, setTaskSkillId] = useState("");

  return (
    <aside className="w-[380px] border-l border-zinc-800 bg-zinc-950/80 flex flex-col">
      <div className="p-4 border-b border-zinc-800">
        <h2 className="text-sm font-semibold">Task Orchestration</h2>
        <p className="text-xs text-zinc-500 mt-1">Projects, workspaces, skills, and executable tasks.</p>
      </div>

      <div className="flex-1 overflow-y-auto p-4 space-y-6">
        <section>
          <SectionTitle title="Projects" meta={`${projects.length}`} />
          <div className="space-y-2">
            {projects.map((project: Project) => (
              <button
                key={project.id}
                onClick={() => setActiveProjectId(project.id)}
                className={`w-full text-left rounded-lg border px-3 py-2 transition-colors ${
                  activeProject?.id === project.id
                    ? "border-blue-500/50 bg-blue-500/10"
                    : "border-zinc-800 bg-zinc-900 hover:bg-zinc-800/80"
                }`}
              >
                <div className="text-sm font-medium">{project.name}</div>
                {project.description ? <div className="text-xs text-zinc-500 mt-1">{project.description}</div> : null}
              </button>
            ))}
            <div className="flex gap-2">
              <input
                value={projectName}
                onChange={(e) => setProjectName(e.target.value)}
                placeholder="new project"
                className="flex-1 bg-zinc-900 border border-zinc-800 rounded-lg px-3 py-2 text-sm"
              />
              <button
                onClick={async () => {
                  if (!projectName.trim()) return;
                  const project = await createProject({ name: projectName.trim(), description: "" });
                  setProjectName("");
                  setActiveProjectId(project.id);
                }}
                className="px-3 py-2 rounded-lg bg-blue-600 text-sm font-medium hover:bg-blue-500"
              >
                Add
              </button>
            </div>
          </div>
        </section>

        <section>
          <SectionTitle title="Workspaces" meta={activeProject ? activeProject.name : "select project"} />
          <div className="space-y-2">
            {workspaces.map((workspace: Workspace) => (
              <div key={workspace.id} className="rounded-lg border border-zinc-800 bg-zinc-900 px-3 py-2">
                <div className="text-sm font-medium">{workspace.name}</div>
                <div className="text-xs text-zinc-500 mt-1 break-all">{workspace.path}</div>
              </div>
            ))}
            <input
              value={workspaceName}
              onChange={(e) => setWorkspaceName(e.target.value)}
              placeholder="workspace name"
              className="w-full bg-zinc-900 border border-zinc-800 rounded-lg px-3 py-2 text-sm"
            />
            <input
              value={workspacePath}
              onChange={(e) => setWorkspacePath(e.target.value)}
              placeholder="/path/to/repo"
              className="w-full bg-zinc-900 border border-zinc-800 rounded-lg px-3 py-2 text-sm"
            />
            <button
              disabled={!activeProject || !workspaceName.trim() || !workspacePath.trim()}
              onClick={async () => {
                if (!activeProject) return;
                await createWorkspace({
                  project_id: activeProject.id,
                  name: workspaceName.trim(),
                  path: workspacePath.trim(),
                  description: "",
                });
                setWorkspaceName("");
                setWorkspacePath("");
              }}
              className="w-full px-3 py-2 rounded-lg bg-zinc-800 text-sm font-medium hover:bg-zinc-700 disabled:opacity-40"
            >
              Add Workspace
            </button>
          </div>
        </section>

        <section>
          <SectionTitle title="Skills" meta={`${skills.length}`} />
          <div className="space-y-2">
            {skills.map((skill: Skill) => (
              <div key={skill.id} className="rounded-lg border border-zinc-800 bg-zinc-900 px-3 py-2">
                <div className="flex items-center justify-between gap-2">
                  <div className="text-sm font-medium">{skill.name}</div>
                  <span className="text-[10px] uppercase text-zinc-500">{skill.type}</span>
                </div>
                <div className="text-xs text-zinc-500 mt-1 line-clamp-2">{skill.content}</div>
              </div>
            ))}
            <input
              value={skillName}
              onChange={(e) => setSkillName(e.target.value)}
              placeholder="skill name"
              className="w-full bg-zinc-900 border border-zinc-800 rounded-lg px-3 py-2 text-sm"
            />
            <textarea
              value={skillTemplate}
              onChange={(e) => setSkillTemplate(e.target.value)}
              rows={4}
              className="w-full bg-zinc-900 border border-zinc-800 rounded-lg px-3 py-2 text-sm"
            />
            <button
              disabled={!skillName.trim() || !skillTemplate.trim()}
              onClick={async () => {
                await createSkill({
                  name: skillName.trim(),
                  type: "prompt-template",
                  description: "",
                  content: skillTemplate.trim(),
                });
                setSkillName("");
              }}
              className="w-full px-3 py-2 rounded-lg bg-zinc-800 text-sm font-medium hover:bg-zinc-700 disabled:opacity-40"
            >
              Add Skill
            </button>
          </div>
        </section>

        <section>
          <SectionTitle title="Tasks" meta={activeProject ? activeProject.name : "select project"} />
          <div className="space-y-2">
            {tasks.map((task: Task) => (
              <div key={task.id} className="rounded-lg border border-zinc-800 bg-zinc-900 px-3 py-2">
                <div className="flex items-center justify-between gap-2">
                  <div className="text-sm font-medium">{task.title}</div>
                  <StatusBadge status={task.status} />
                </div>
                <div className="text-xs text-zinc-500 mt-1">{task.kind || "prompt"} / {task.agent_type || "codex"}</div>
                {task.result ? <pre className="mt-2 text-[11px] text-zinc-300 whitespace-pre-wrap break-all">{task.result}</pre> : null}
                {task.error ? <pre className="mt-2 text-[11px] text-red-300 whitespace-pre-wrap break-all">{task.error}</pre> : null}
              </div>
            ))}

            <input
              value={taskTitle}
              onChange={(e) => setTaskTitle(e.target.value)}
              placeholder="task title"
              className="w-full bg-zinc-900 border border-zinc-800 rounded-lg px-3 py-2 text-sm"
            />
            <textarea
              value={taskInput}
              onChange={(e) => setTaskInput(e.target.value)}
              rows={3}
              placeholder="task input / prompt"
              className="w-full bg-zinc-900 border border-zinc-800 rounded-lg px-3 py-2 text-sm"
            />
            <select
              value={taskWorkspaceId}
              onChange={(e) => setTaskWorkspaceId(e.target.value)}
              className="w-full bg-zinc-900 border border-zinc-800 rounded-lg px-3 py-2 text-sm"
            >
              <option value="">Select workspace</option>
              {workspaces.map((workspace) => (
                <option key={workspace.id} value={workspace.id}>{workspace.name}</option>
              ))}
            </select>
            <select
              value={taskSkillId}
              onChange={(e) => setTaskSkillId(e.target.value)}
              className="w-full bg-zinc-900 border border-zinc-800 rounded-lg px-3 py-2 text-sm"
            >
              <option value="">Direct prompt task</option>
              {skills.map((skill) => (
                <option key={skill.id} value={skill.id}>{skill.name}</option>
              ))}
            </select>
            <button
              disabled={!activeProject || !taskTitle.trim() || !taskWorkspaceId}
              onClick={async () => {
                if (!activeProject) return;
                await createTask({
                  project_id: activeProject.id,
                  workspace_id: taskWorkspaceId,
                  title: taskTitle.trim(),
                  description: taskInput.trim(),
                  input: taskInput.trim(),
                  kind: taskSkillId ? "skill" : "prompt",
                  skill_id: taskSkillId || "",
                  status: "pending",
                  agent_type: "codex",
                });
                setTaskTitle("");
                setTaskInput("");
                setTaskSkillId("");
              }}
              className="w-full px-3 py-2 rounded-lg bg-blue-600 text-sm font-medium hover:bg-blue-500 disabled:opacity-40"
            >
              Create Task
            </button>
          </div>
        </section>
      </div>
    </aside>
  );
}
