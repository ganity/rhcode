"use client";

import { useState, useEffect, useRef } from "react";
import dynamic from "next/dynamic";
import {
  useSessions,
  useApprovals,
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
          <TerminalPanel sessionId={activeSessionId} wsRef={wsRef} />
          <ApprovalPanel
            approvals={approvals}
            onApprove={approve}
            onReject={reject}
          />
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
