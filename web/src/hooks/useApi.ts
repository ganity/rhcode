import { useState, useEffect, useCallback, useRef } from "react";

export interface Session {
  id: string;
  name: string;
  agent_type: "claude" | "codex";
  workspace: string;
  status: string;
  agent_session_id?: string;
  created_at: number;
  last_active_at: number;
  paused_at?: number | null;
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

const API_BASE = process.env.NEXT_PUBLIC_API_URL || "http://localhost:8080";

// Get auth token from URL query param or localStorage
export function getAuthToken(): string {
  if (typeof window === "undefined") return "";
  // Check URL query param first
  const params = new URLSearchParams(window.location.search);
  const token = params.get("token");
  if (token) {
    localStorage.setItem("rhcode_token", token);
    // Clean URL to avoid leaking token in address bar
    window.history.replaceState({}, "", window.location.pathname);
    return token;
  }
  // Fall back to localStorage
  return localStorage.getItem("rhcode_token") || "";
}

// Save auth token
export function setAuthToken(token: string): void {
  if (typeof window === "undefined") return;
  localStorage.setItem("rhcode_token", token);
}

// Remove auth token (logout)
export function clearAuthToken(): void {
  if (typeof window === "undefined") return;
  localStorage.removeItem("rhcode_token");
}

// Check if the current token is valid by making a lightweight API call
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

// Fetch wrapper with auth token
function authFetch(url: string, init?: RequestInit): Promise<Response> {
  const token = getAuthToken();
  const headers: Record<string, string> = {
    ...(init?.headers as Record<string, string> || {}),
  };
  if (token) {
    headers["Authorization"] = `Bearer ${token}`;
  }
  return fetch(url, { ...init, headers });
}

// Build WebSocket URL with auth token
function wsUrlWithAuth(path: string): string {
  const wsBase = API_BASE.replace(/^http/, "ws");
  const token = getAuthToken();
  const separator = path.includes("?") ? "&" : "?";
  return token
    ? `${wsBase}${path}${separator}token=${encodeURIComponent(token)}`
    : `${wsBase}${path}`;
}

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
    const interval = setInterval(fetchSessions, 5000);
    return () => clearInterval(interval);
  }, [fetchSessions]);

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
  }, []);

  const resumeSession = useCallback(async (id: string) => {
    await authFetch(`${API_BASE}/api/sessions/${id}/resume`, { method: "POST" });
  }, []);

  const stopSession = useCallback(async (id: string) => {
    await authFetch(`${API_BASE}/api/sessions/${id}`, { method: "DELETE" });
  }, []);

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

export function useApprovals() {
  const [approvals, setApprovals] = useState<ApprovalRequest[]>([]);

  const fetchApprovals = useCallback(async () => {
    try {
      const res = await authFetch(`${API_BASE}/api/approvals`);
      if (res.ok) {
        const data = await res.json();
        setApprovals(data || []);
      }
    } catch {
      // Server not available
    }
  }, []);

  useEffect(() => {
    fetchApprovals();
    const interval = setInterval(fetchApprovals, 3000);
    return () => clearInterval(interval);
  }, [fetchApprovals]);

  const approve = useCallback(
    async (id: string) => {
      await authFetch(`${API_BASE}/api/approvals/${id}/approve`, { method: "POST" });
      await fetchApprovals();
    },
    [fetchApprovals]
  );

  const reject = useCallback(
    async (id: string) => {
      await authFetch(`${API_BASE}/api/approvals/${id}/reject`, { method: "POST" });
      await fetchApprovals();
    },
    [fetchApprovals]
  );

  return { approvals, approve, reject, refresh: fetchApprovals };
}

export function useTerminalWS(sessionId: string | null) {
  const wsRef = useRef<WebSocket | null>(null);
  const [connected, setConnected] = useState(false);
  const backoffRef = useRef(1000);
  const reconnectTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  const connect = useCallback(() => {
    if (!sessionId) return;

    // Clear any pending reconnect timer
    if (reconnectTimerRef.current) {
      clearTimeout(reconnectTimerRef.current);
      reconnectTimerRef.current = null;
    }

    const ws = new WebSocket(wsUrlWithAuth(`/ws/session/${sessionId}`));

    ws.onopen = () => {
      setConnected(true);
      backoffRef.current = 1000; // Reset backoff on successful connection
    };

    ws.onclose = () => {
      setConnected(false);
      // Reconnect with exponential backoff (1s → 2s → 4s → ... → 30s max)
      const delay = backoffRef.current;
      backoffRef.current = Math.min(backoffRef.current * 2, 30000);
      reconnectTimerRef.current = setTimeout(() => {
        connect();
      }, delay);
    };

    ws.onerror = () => {
      // onclose will fire after onerror, which handles reconnection
    };

    wsRef.current = ws;
    return ws;
  }, [sessionId]);

  const sendInput = useCallback((data: string) => {
    if (wsRef.current?.readyState === WebSocket.OPEN) {
      wsRef.current.send(JSON.stringify({ type: "input", data }));
    }
  }, []);

  const resize = useCallback((rows: number, cols: number) => {
    if (wsRef.current?.readyState === WebSocket.OPEN) {
      wsRef.current.send(JSON.stringify({ type: "resize", rows, cols }));
    }
  }, []);

  useEffect(() => {
    const ws = connect();
    return () => {
      if (reconnectTimerRef.current) {
        clearTimeout(reconnectTimerRef.current);
      }
      ws?.close();
      wsRef.current = null;
    };
  }, [connect]);

  return { connected, sendInput, resize, wsRef };
}

export function useEventStream() {
  const [events, setEvents] = useState<any[]>([]);
  const wsRef = useRef<WebSocket | null>(null);
  const backoffRef = useRef(1000);
  const reconnectTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    let mounted = true;

    function connect() {
      const ws = new WebSocket(wsUrlWithAuth("/ws/events"));

      ws.onmessage = (e) => {
        try {
          const evt = JSON.parse(e.data);
          setEvents((prev) => [...prev.slice(-99), evt]);
        } catch {}
      };

      ws.onopen = () => {
        backoffRef.current = 1000;
      };

      ws.onclose = () => {
        if (!mounted) return;
        const delay = backoffRef.current;
        backoffRef.current = Math.min(backoffRef.current * 2, 30000);
        reconnectTimerRef.current = setTimeout(connect, delay);
      };

      wsRef.current = ws;
    }

    connect();

    return () => {
      mounted = false;
      if (reconnectTimerRef.current) {
        clearTimeout(reconnectTimerRef.current);
      }
      wsRef.current?.close();
    };
  }, []);

  return events;
}
