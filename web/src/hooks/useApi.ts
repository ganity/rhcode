import { useState, useEffect, useCallback, useRef } from "react";

// ─── Types ───────────────────────────────────────────────────────────

export interface Session {
  id: string;
  name: string;
  agent_type: "claude" | "codex";
  workspace: string;
  status: string;
  agent_session_id?: string;
  approval_mode?: string;
  model?: string;
  created_at: number;
  last_active_at: number;
  paused_at?: number | null;
  runtime?: {
    backend?: string;
    agent_session_id?: string;
    context_usage?: Record<string, unknown>;
    rate_limits?: Record<string, unknown>;
  };
}

export interface ApprovalRequest {
  id: string;
  session_id: string;
  agent_type: string;
  tool: string;
  description: string;
  severity: "low" | "medium" | "high";
  status: "pending" | "approved" | "rejected" | "expired";
  created_at: number;
  expires_at: number;
}

export interface Project {
  id: string;
  name: string;
  description?: string;
  created_at: number;
}

export interface Workspace {
  id: string;
  project_id: string;
  name: string;
  path: string;
  description?: string;
  created_at: number;
}

export interface RuntimeNode {
  id: string;
  name: string;
  address?: string;
  capabilities?: string;
  status: string;
  created_at: number;
}

export interface Skill {
  id: string;
  name: string;
  type: string;
  description?: string;
  content: string;
  created_at: number;
}

export interface Task {
  id: string;
  project_id: string;
  workspace_id?: string;
  runtime_id?: string;
  title: string;
  description?: string;
  kind?: string;
  skill_id?: string;
  input?: string;
  status: string;
  agent_type?: "claude" | "codex";
  session_id?: string;
  result?: string;
  error?: string;
  created_at: number;
  updated_at: number;
  started_at?: number | null;
  completed_at?: number | null;
}

export interface Schedule {
  id: string;
  name: string;
  cron_expr: string;
  agent_type: "claude" | "codex";
  workspace: string;
  prompt?: string;
  enabled: boolean;
  created_at: number;
}

export interface AuditEntry {
  id: number;
  session_id: string;
  action: string;
  actor: string;
  detail: string;
  created_at: number;
}

export type RuntimeEventType =
  | "session_created"
  | "session_updated"
  | "session_deleted"
  | "approval_created"
  | "approval_updated"
  | "task_created"
  | "task_updated"
  | string;

export interface GlobalEvent {
  type: RuntimeEventType;
  session_id?: string;
  [key: string]: unknown;
}

export interface ConsoleEvent {
  id: string;
  session_id: string;
  seq: number;
  type: string;
  source: string;
  role?: string;
  text?: string;
  tool_name?: string;
  status?: string;
  metadata?: Record<string, unknown>;
  created_at: number;
}

export interface AttachmentInput {
  kind: "image" | "file";
  name: string;
  mime_type?: string;
  data: string;
}

export interface ClaudeSettings {
  base_url: string;
  auth_token?: string;
  auth_token_masked?: string;
  has_auth_token: boolean;
  disable_nonessential_traffic: boolean;
  dangerously_skip_permissions: boolean;
}

// ─── Config ──────────────────────────────────────────────────────────

const API_BASE = process.env.NEXT_PUBLIC_API_URL || (typeof window !== "undefined" ? window.location.origin : "");

// ─── Auth helpers ────────────────────────────────────────────────────

export function getAuthToken(): string {
  if (typeof window === "undefined") return "";
  const params = new URLSearchParams(window.location.search);
  const token = params.get("token");
  if (token) {
    localStorage.setItem("rhcode_token", token);
    window.history.replaceState({}, "", window.location.pathname);
    return token;
  }
  return localStorage.getItem("rhcode_token") || "";
}

export function setAuthToken(token: string): void {
  if (typeof window === "undefined") return;
  localStorage.setItem("rhcode_token", token);
}

export function clearAuthToken(): void {
  if (typeof window === "undefined") return;
  localStorage.removeItem("rhcode_token");
}

export async function checkAuth(): Promise<boolean> {
  const token = getAuthToken();
  if (!token) return false;
  try {
    const res = await authFetch(`${API_BASE}/api/sessions`);
    return res.ok;
  } catch {
    return false;
  }
}

// ─── Fetch with auth + 401 auto-redirect ────────────────────────────

let authRedirecting = false;

function authFetch(url: string, init?: RequestInit): Promise<Response> {
  const token = getAuthToken();
  const headers: Record<string, string> = {
    ...(init?.headers as Record<string, string> || {}),
  };
  if (token) {
    headers["Authorization"] = `Bearer ${token}`;
  }
  return fetch(url, { ...init, headers }).then((res) => {
    if (res.status === 401 && !authRedirecting) {
      authRedirecting = true;
      clearAuthToken();
      if (typeof window !== "undefined") {
        const current = window.location.pathname;
        if (current !== "/login") {
          window.location.href = `/login?next=${encodeURIComponent(current)}`;
        }
      }
      setTimeout(() => { authRedirecting = false; }, 2000);
    }
    return res;
  });
}

// ─── WebSocket URL builder ───────────────────────────────────────────

function wsUrlWithAuth(path: string): string {
  const wsBase = API_BASE.replace(/^http/, "ws");
  const token = getAuthToken();
  const separator = path.includes("?") ? "&" : "?";
  return token
    ? `${wsBase}${path}${separator}token=${encodeURIComponent(token)}`
    : `${wsBase}${path}`;
}

// ─── Global event stream (singleton) ─────────────────────────────────

type GlobalEventHandler = (event: GlobalEvent) => void;

const globalEventListeners = new Set<GlobalEventHandler>();
let globalWs: WebSocket | null = null;
let globalWsBackoff = 1000;
let globalWsReconnectTimer: ReturnType<typeof setTimeout> | null = null;
let globalWsRefCount = 0;

function connectGlobalEvents() {
  if (globalWs && globalWs.readyState === WebSocket.OPEN) return;

  const ws = new WebSocket(wsUrlWithAuth("/ws/events"));

  ws.onmessage = (e) => {
    try {
      const evt: GlobalEvent = JSON.parse(e.data);
      for (const handler of globalEventListeners) {
        handler(evt);
      }
    } catch {}
  };

  ws.onopen = () => {
    globalWsBackoff = 1000;
  };

  ws.onclose = () => {
    if (globalWsRefCount <= 0) return;
    const delay = globalWsBackoff;
    globalWsBackoff = Math.min(globalWsBackoff * 2, 30000);
    globalWsReconnectTimer = setTimeout(connectGlobalEvents, delay);
  };

  globalWs = ws;
}

function subscribeGlobalEvents(handler: GlobalEventHandler) {
  globalEventListeners.add(handler);
  globalWsRefCount++;
  if (!globalWs || globalWs.readyState !== WebSocket.OPEN) {
    connectGlobalEvents();
  }
  return () => {
    globalEventListeners.delete(handler);
    globalWsRefCount--;
    if (globalWsRefCount <= 0) {
      globalWsRefCount = 0;
      if (globalWsReconnectTimer) {
        clearTimeout(globalWsReconnectTimer);
        globalWsReconnectTimer = null;
      }
      globalWs?.close();
      globalWs = null;
    }
  };
}

/**
 * Subscribe to the global event stream `/ws/events`.
 * Singleton connection shared across all hook consumers.
 * Replaces polling with event-driven refresh.
 */
export function useGlobalEvents(handler: GlobalEventHandler) {
  const handlerRef = useRef(handler);
  handlerRef.current = handler;

  useEffect(() => {
    const stableHandler: GlobalEventHandler = (e) => handlerRef.current(e);
    const unsub = subscribeGlobalEvents(stableHandler);
    return unsub;
  }, []);
}

// ─── Sessions ────────────────────────────────────────────────────────

export function useSessions() {
  const [sessions, setSessions] = useState<Session[]>([]);
  const [loading, setLoading] = useState(true);

  const fetchSessions = useCallback(async () => {
    try {
      const res = await authFetch(`${API_BASE}/api/sessions`);
      if (res.ok) {
        const data = await res.json();
        setSessions(data || []);
      }
    } catch {
      // Server not available
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    fetchSessions();
  }, [fetchSessions]);

  useGlobalEvents((evt) => {
    if (evt.type.startsWith("session_") || evt.type.startsWith("session.")) {
      fetchSessions();
    }
  });

  const createSession = useCallback(
    async (name: string, agentType: "claude" | "codex", workspace: string) => {
      const res = await authFetch(`${API_BASE}/api/sessions`, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name, agent_type: agentType, workspace }),
      });
      if (res.ok) {
        const sess = await res.json();
        await fetchSessions();
        return sess as Session;
      }
      throw new Error("Failed to create session");
    },
    [fetchSessions]
  );

  const pauseSession = useCallback(async (id: string) => {
    await authFetch(`${API_BASE}/api/sessions/${id}/pause`, { method: "POST" });
    await fetchSessions();
  }, [fetchSessions]);

  const resumeSession = useCallback(async (id: string) => {
    await authFetch(`${API_BASE}/api/sessions/${id}/resume`, { method: "POST" });
    await fetchSessions();
  }, [fetchSessions]);

  const stopSession = useCallback(async (id: string) => {
    await authFetch(`${API_BASE}/api/sessions/${id}`, { method: "DELETE" });
    await fetchSessions();
  }, [fetchSessions]);

  return {
    sessions,
    loading,
    createSession,
    pauseSession,
    resumeSession,
    stopSession,
    refresh: fetchSessions,
  };
}

// ─── Session Detail ──────────────────────────────────────────────────

export function useSessionDetail(id: string | null) {
  const [session, setSession] = useState<Session | null>(null);
  const [loading, setLoading] = useState(true);
  const [consoleEvents, setConsoleEvents] = useState<ConsoleEvent[]>([]);

  const fetchSession = useCallback(async () => {
    if (!id) { setSession(null); setLoading(false); return; }
    try {
      const res = await authFetch(`${API_BASE}/api/sessions/${id}`);
      if (res.ok) {
        setSession(await res.json());
      }
    } catch {} finally {
      setLoading(false);
    }
  }, [id]);

  // Durable console stream: replay persisted events, then stream realtime updates.
  useEffect(() => {
    if (!id) { setConsoleEvents([]); return; }

    let mounted = true;
    let ws: WebSocket | null = null;
    let backoff = 1000;
    let reconnectTimer: ReturnType<typeof setTimeout> | null = null;
    let lastSeq = 0;

    async function loadInitial() {
      try {
        const res = await authFetch(`${API_BASE}/api/sessions/${id}/console-events?limit=500`);
        if (!res.ok || !mounted) return;
        const data = await res.json();
        const items = (data.events || []) as ConsoleEvent[];
        setConsoleEvents(items);
        lastSeq = items.reduce((max, evt) => Math.max(max, evt.seq || 0), 0);
      } catch {}
    }

    function connect() {
      ws = new WebSocket(wsUrlWithAuth(`/ws/session-console/${id}?after_seq=${lastSeq}`));
      ws.onmessage = (e) => {
        if (!mounted) return;
        try {
          const evt = JSON.parse(e.data) as ConsoleEvent;
          lastSeq = Math.max(lastSeq, evt.seq || 0);
          setConsoleEvents((prev) => {
            if (prev.some((item) => item.id === evt.id || item.seq === evt.seq)) return prev;
            return [...prev.slice(-499), evt];
          });
        } catch {}
      };
      ws.onopen = () => { backoff = 1000; };
      ws.onclose = () => {
        if (!mounted) return;
        const delay = backoff;
        backoff = Math.min(backoff * 2, 30000);
        reconnectTimer = setTimeout(connect, delay);
      };
    }

    loadInitial().finally(() => {
      if (mounted) connect();
    });

    return () => {
      mounted = false;
      if (reconnectTimer) clearTimeout(reconnectTimer);
      ws?.close();
    };
  }, [id]);

  useEffect(() => {
    fetchSession();
  }, [fetchSession]);

  useGlobalEvents((evt) => {
    if ((evt.type.startsWith("session_") || evt.type.startsWith("session.")) && evt.session_id === id) {
      fetchSession();
    }
  });

  const sendInput = useCallback(async (input: string, attachments?: AttachmentInput[]) => {
    if (!id) return;
    await authFetch(`${API_BASE}/api/sessions/${id}/input`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ input, attachments }),
    });
  }, [id]);

  const setMode = useCallback(async (mode: string) => {
    if (!id) return;
    await authFetch(`${API_BASE}/api/sessions/${id}/mode`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ mode }),
    });
    await fetchSession();
  }, [id, fetchSession]);

  const review = useCallback(async (agentType?: "claude" | "codex") => {
    if (!id) return;
    await authFetch(`${API_BASE}/api/sessions/${id}/review`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(agentType ? { agent_type: agentType } : {}),
    });
  }, [id]);

  return { session, loading, consoleEvents, sendInput, setMode, review, refresh: fetchSession };
}

// ─── Approvals ───────────────────────────────────────────────────────

export function useApprovals() {
  const [approvals, setApprovals] = useState<ApprovalRequest[]>([]);

  const fetchApprovals = useCallback(async () => {
    try {
      const res = await authFetch(`${API_BASE}/api/approvals`);
      if (res.ok) {
        const data = await res.json();
        setApprovals(data || []);
      }
    } catch {}
  }, []);

  useEffect(() => {
    fetchApprovals();
  }, [fetchApprovals]);

  useGlobalEvents((evt) => {
    if (evt.type.startsWith("approval_")) {
      fetchApprovals();
    }
  });

  const approve = useCallback(async (id: string) => {
    await authFetch(`${API_BASE}/api/approvals/${id}/approve`, { method: "POST" });
    await fetchApprovals();
  }, [fetchApprovals]);

  const reject = useCallback(async (id: string) => {
    await authFetch(`${API_BASE}/api/approvals/${id}/reject`, { method: "POST" });
    await fetchApprovals();
  }, [fetchApprovals]);

  return { approvals, approve, reject, refresh: fetchApprovals };
}

// ─── Claude Settings ────────────────────────────────────────────────

export function useClaudeSettings() {
  const [settings, setSettings] = useState<ClaudeSettings | null>(null);
  const [loading, setLoading] = useState(true);

  const fetchSettings = useCallback(async () => {
    try {
      const res = await authFetch(`${API_BASE}/api/settings/claude`);
      if (res.ok) {
        setSettings(await res.json());
      }
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    fetchSettings();
  }, [fetchSettings]);

  const saveSettings = useCallback(async (input: {
    base_url: string;
    auth_token?: string;
    update_auth_token: boolean;
    disable_nonessential_traffic: boolean;
    dangerously_skip_permissions: boolean;
  }) => {
    const res = await authFetch(`${API_BASE}/api/settings/claude`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(input),
    });
    if (!res.ok) {
      throw new Error(await res.text() || "Failed to save Claude settings");
    }
    const next = await res.json();
    setSettings(next);
    return next as ClaudeSettings;
  }, []);

  return { settings, loading, saveSettings, refresh: fetchSettings };
}

export function useSessionApprovals(sessionId: string | null) {
  const { approvals, approve, reject, refresh } = useApprovals();
  const filtered = sessionId
    ? approvals.filter((a) => a.session_id === sessionId)
    : approvals;
  return { approvals: filtered, approve, reject, refresh };
}

// ─── CRUD helper ─────────────────────────────────────────────────────

function useCrudList<T>(path: string) {
  const [items, setItems] = useState<T[]>([]);
  const [loading, setLoading] = useState(true);

  const fetchItems = useCallback(async () => {
    try {
      const res = await authFetch(`${API_BASE}${path}`);
      if (res.ok) {
        const data = await res.json();
        setItems(data || []);
      }
    } finally {
      setLoading(false);
    }
  }, [path]);

  useEffect(() => {
    fetchItems();
  }, [fetchItems]);

  return { items, loading, refresh: fetchItems, setItems };
}

// ─── Projects ────────────────────────────────────────────────────────

export function useProjects() {
  const { items, loading, refresh } = useCrudList<Project>("/api/projects");

  const createProject = useCallback(async (payload: Pick<Project, "name" | "description">) => {
    const res = await authFetch(`${API_BASE}/api/projects`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    });
    if (!res.ok) throw new Error("Failed to create project");
    const item = await res.json();
    await refresh();
    return item as Project;
  }, [refresh]);

  const deleteProject = useCallback(async (id: string) => {
    await authFetch(`${API_BASE}/api/projects/${id}`, { method: "DELETE" });
    await refresh();
  }, [refresh]);

  return { projects: items, loading, refresh, createProject, deleteProject };
}

// ─── Workspaces ──────────────────────────────────────────────────────

export function useWorkspaces(projectId?: string | null) {
  const path = projectId ? `/api/workspaces?project_id=${encodeURIComponent(projectId)}` : "/api/workspaces";
  const { items, loading, refresh } = useCrudList<Workspace>(path);

  const createWorkspace = useCallback(async (payload: Pick<Workspace, "project_id" | "name" | "path" | "description">) => {
    const res = await authFetch(`${API_BASE}/api/workspaces`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    });
    if (!res.ok) throw new Error("Failed to create workspace");
    const item = await res.json();
    await refresh();
    return item as Workspace;
  }, [refresh]);

  const deleteWorkspace = useCallback(async (id: string) => {
    await authFetch(`${API_BASE}/api/workspaces/${id}`, { method: "DELETE" });
    await refresh();
  }, [refresh]);

  return { workspaces: items, loading, refresh, createWorkspace, deleteWorkspace };
}

// ─── Skills ──────────────────────────────────────────────────────────

export function useSkills() {
  const { items, loading, refresh } = useCrudList<Skill>("/api/skills");

  const createSkill = useCallback(async (payload: Pick<Skill, "name" | "type" | "description" | "content">) => {
    const res = await authFetch(`${API_BASE}/api/skills`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    });
    if (!res.ok) throw new Error("Failed to create skill");
    const item = await res.json();
    await refresh();
    return item as Skill;
  }, [refresh]);

  const deleteSkill = useCallback(async (id: string) => {
    await authFetch(`${API_BASE}/api/skills/${id}`, { method: "DELETE" });
    await refresh();
  }, [refresh]);

  return { skills: items, loading, refresh, createSkill, deleteSkill };
}

// ─── Tasks ───────────────────────────────────────────────────────────

export function useTasks(projectId?: string | null) {
  const path = projectId ? `/api/tasks?project_id=${encodeURIComponent(projectId)}` : "/api/tasks";
  const { items, loading, refresh } = useCrudList<Task>(path);

  const createTask = useCallback(async (payload: Partial<Task>) => {
    const res = await authFetch(`${API_BASE}/api/tasks`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    });
    if (!res.ok) throw new Error("Failed to create task");
    const item = await res.json();
    await refresh();
    return item as Task;
  }, [refresh]);

  const retryTask = useCallback(async (id: string) => {
    await authFetch(`${API_BASE}/api/tasks/${id}/retry`, { method: "POST" });
    await refresh();
  }, [refresh]);

  const cancelTask = useCallback(async (id: string) => {
    await authFetch(`${API_BASE}/api/tasks/${id}/cancel`, { method: "POST" });
    await refresh();
  }, [refresh]);

  const deleteTask = useCallback(async (id: string) => {
    await authFetch(`${API_BASE}/api/tasks/${id}`, { method: "DELETE" });
    await refresh();
  }, [refresh]);

  return { tasks: items, loading, refresh, createTask, retryTask, cancelTask, deleteTask };
}

// ─── Runtime Nodes ───────────────────────────────────────────────────

export function useRuntimeNodes() {
  const { items, loading, refresh } = useCrudList<RuntimeNode>("/api/runtime-nodes");

  const createRuntimeNode = useCallback(async (payload: Partial<RuntimeNode>) => {
    const res = await authFetch(`${API_BASE}/api/runtime-nodes`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    });
    if (!res.ok) throw new Error("Failed to create runtime node");
    const item = await res.json();
    await refresh();
    return item as RuntimeNode;
  }, [refresh]);

  const deleteRuntimeNode = useCallback(async (id: string) => {
    await authFetch(`${API_BASE}/api/runtime-nodes/${id}`, { method: "DELETE" });
    await refresh();
  }, [refresh]);

  return { runtimeNodes: items, loading, refresh, createRuntimeNode, deleteRuntimeNode };
}

// ─── Schedules ───────────────────────────────────────────────────────

export function useSchedules() {
  const { items, loading, refresh } = useCrudList<Schedule>("/api/schedules");

  const createSchedule = useCallback(async (payload: Partial<Schedule>) => {
    const res = await authFetch(`${API_BASE}/api/schedules`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    });
    if (!res.ok) throw new Error("Failed to create schedule");
    const item = await res.json();
    await refresh();
    return item as Schedule;
  }, [refresh]);

  const deleteSchedule = useCallback(async (id: string) => {
    await authFetch(`${API_BASE}/api/schedules/${id}`, { method: "DELETE" });
    await refresh();
  }, [refresh]);

  return { schedules: items, loading, refresh, createSchedule, deleteSchedule };
}

// ─── Audit Log ───────────────────────────────────────────────────────

export function useAuditLog(filters?: { session_id?: string; action?: string; limit?: number }) {
  const params = new URLSearchParams();
  if (filters?.session_id) params.set("session_id", filters.session_id);
  if (filters?.action) params.set("action", filters.action);
  if (filters?.limit) params.set("limit", String(filters.limit));
  const qs = params.toString();
  const path = `/api/audit${qs ? `?${qs}` : ""}`;
  const { items, loading, refresh } = useCrudList<AuditEntry>(path);
  return { entries: items, loading, refresh };
}
