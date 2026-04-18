"use client";

import { useState, useEffect, useRef } from "react";
import dynamic from "next/dynamic";
import {
  useSessions,
  useApprovals,
  useSessionStructuredEvents,
  useTerminalWS,
  getAuthToken,
  checkAuth,
  clearAuthToken,
} from "@/hooks/useApi";
import SessionSidebar from "@/components/SessionSidebar";
import ApprovalPanel from "@/components/ApprovalPanel";
import NewSessionDialog from "@/components/NewSessionDialog";
import StatusBar from "@/components/StatusBar";
import LoginPage from "@/components/LoginPage";
import TaskWorkspacePanel from "@/components/TaskWorkspacePanel";

// Dynamic import to avoid SSR issues with xterm.js
const TerminalPanel = dynamic(() => import("@/components/TerminalPanel"), {
  ssr: false,
  loading: () => (
    <div className="flex-1 flex items-center justify-center text-zinc-600">
      Loading terminal...
    </div>
  ),
});

type AuthState = "checking" | "unauthenticated" | "authenticated";

export default function Home() {
  const [authState, setAuthState] = useState<AuthState>("checking");

  useEffect(() => {
    // On first load, check if we already have a valid token
    (async () => {
      const token = getAuthToken();
      if (!token) {
        setAuthState("unauthenticated");
        return;
      }
      const valid = await checkAuth();
      setAuthState(valid ? "authenticated" : "unauthenticated");
    })();
  }, []);

  const handleAuth = () => {
    setAuthState("authenticated");
  };

  const handleLogout = () => {
    clearAuthToken();
    setAuthState("unauthenticated");
  };

  if (authState === "checking") {
    return (
      <div className="min-h-screen flex items-center justify-center bg-zinc-950 text-zinc-500 text-sm">
        Connecting...
      </div>
    );
  }

  if (authState === "unauthenticated") {
    return <LoginPage onAuth={handleAuth} />;
  }

  return <MainApp onLogout={handleLogout} />;
}

function MainApp({ onLogout }: { onLogout: () => void }) {
  const { sessions, createSession, pauseSession, resumeSession, stopSession } =
    useSessions();
  const { approvals, approve, reject } = useApprovals();
  const [activeSessionId, setActiveSessionId] = useState<string | null>(null);
  const [showNewDialog, setShowNewDialog] = useState(false);
  const { wsRef } = useTerminalWS(activeSessionId);
  const structuredEvents = useSessionStructuredEvents(activeSessionId);

  const activeSession = sessions.find((s) => s.id === activeSessionId) || null;

  const handleCreateSession = async (
    name: string,
    agentType: "claude" | "codex",
    workspace: string
  ) => {
    try {
      const sess = await createSession(name, agentType, workspace);
      setActiveSessionId(sess.id);
    } catch (err) {
      console.error("Failed to create session:", err);
    }
  };

  return (
    <main className="flex h-screen overflow-hidden">
      <SessionSidebar
        sessions={sessions}
        activeSessionId={activeSessionId}
        onSelect={setActiveSessionId}
        onNewSession={() => setShowNewDialog(true)}
        onPause={pauseSession}
        onResume={resumeSession}
        onStop={(id) => {
          stopSession(id);
          if (activeSessionId === id) setActiveSessionId(null);
        }}
        onLogout={onLogout}
      />

      <div className="flex-1 flex flex-col min-w-0">
        <StatusBar session={activeSession} />
        <div className="flex-1 flex min-h-0">
          <div className="flex-1 flex flex-col min-w-0">
            <div className="flex-1 min-h-0">
              <TerminalPanel sessionId={activeSessionId} wsRef={wsRef} />
            </div>
            <div className="h-44 border-t border-zinc-800 bg-zinc-950 overflow-y-auto p-3">
              <div className="text-[10px] uppercase tracking-[0.2em] text-zinc-500 mb-2">
                Structured Events
              </div>
              <div className="space-y-2 text-xs">
                {structuredEvents.length === 0 ? (
                  <p className="text-zinc-600">No structured events yet.</p>
                ) : (
                  structuredEvents.slice(-20).map((evt, idx) => (
                    <div key={idx} className="rounded border border-zinc-800 bg-zinc-900 px-2 py-1.5">
                      <div className="text-zinc-400">{evt.type}</div>
                      <pre className="whitespace-pre-wrap break-all text-zinc-300 mt-1">
                        {JSON.stringify(evt, null, 2)}
                      </pre>
                    </div>
                  ))
                )}
              </div>
            </div>
          </div>
          <ApprovalPanel
            approvals={approvals}
            onApprove={approve}
            onReject={reject}
          />
          <TaskWorkspacePanel />
        </div>
      </div>

      <NewSessionDialog
        open={showNewDialog}
        onClose={() => setShowNewDialog(false)}
        onCreate={handleCreateSession}
      />
    </main>
  );
}
