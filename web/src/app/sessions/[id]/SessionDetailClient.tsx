"use client";

import { useEffect, useRef, useState } from "react";
import dynamic from "next/dynamic";
import {
  AttachmentInput,
  useSessionDetail,
  useSessionApprovals,
  StructuredEvent,
} from "@/hooks/useApi";

const TerminalPanel = dynamic(() => import("@/components/TerminalPanel"), {
  ssr: false,
  loading: () => (
    <div className="flex-1 flex items-center justify-center text-zinc-600 text-xs">
      终端加载中...
    </div>
  ),
});

// ─── Chat message types ──────────────────────────────────────────────

interface ChatMessage {
  id: string;
  role: "user" | "assistant" | "tool_call" | "tool_result" | "system";
  content: string;
  toolName?: string;
  toolInput?: string;
  isThinking?: boolean;
  timestamp: number;
}

function eventToMessages(events: StructuredEvent[]): ChatMessage[] {
  const messages: ChatMessage[] = [];
  let assistantBuffer = "";
  let assistantId = "";
  let lastAssistantIdx = -1;

  for (let i = 0; i < events.length; i++) {
    const evt = events[i];
    const type = evt.type || "";
    const data = evt.data as Record<string, unknown> | undefined;
    const content = typeof evt.data === "string"
      ? evt.data
      : data?.content ? String(data.content) : "";

    if (type === "user_input" || type === "input") {
      // Flush any pending assistant text
      if (assistantBuffer && lastAssistantIdx >= 0) {
        messages[lastAssistantIdx].content = assistantBuffer;
        assistantBuffer = "";
      }
      messages.push({
        id: `msg-${i}`,
        role: "user",
        content,
        timestamp: Date.now(),
      });
    } else if (type === "assistant_text" || type === "text") {
      if (!assistantId) assistantId = `asst-${i}`;
      assistantBuffer += content;
      if (lastAssistantIdx < 0) {
        lastAssistantIdx = messages.length;
        messages.push({
          id: assistantId,
          role: "assistant",
          content: assistantBuffer,
          timestamp: Date.now(),
        });
      } else {
        messages[lastAssistantIdx].content = assistantBuffer;
      }
    } else if (type === "thinking" || type === "assistant_thinking") {
      if (assistantBuffer && lastAssistantIdx >= 0) {
        messages[lastAssistantIdx].content = assistantBuffer;
        assistantBuffer = "";
        lastAssistantIdx = -1;
      }
      assistantId = "";
      messages.push({
        id: `think-${i}`,
        role: "assistant",
        content: content || "正在思考...",
        isThinking: true,
        timestamp: Date.now(),
      });
    } else if (type === "tool_call") {
      // Flush assistant buffer
      if (assistantBuffer && lastAssistantIdx >= 0) {
        messages[lastAssistantIdx].content = assistantBuffer;
        assistantBuffer = "";
        lastAssistantIdx = -1;
      }
      assistantId = "";
      const toolName = data?.tool ? String(data.tool) : "unknown";
      const toolInput = data?.input ? String(data.input) : content;
      messages.push({
        id: `tool-${i}`,
        role: "tool_call",
        content: toolInput,
        toolName,
        timestamp: Date.now(),
      });
    } else if (type === "tool_result") {
      const toolName = data?.tool ? String(data.tool) : undefined;
      messages.push({
        id: `result-${i}`,
        role: "tool_result",
        content,
        toolName,
        timestamp: Date.now(),
      });
    } else if (type === "error") {
      if (assistantBuffer && lastAssistantIdx >= 0) {
        messages[lastAssistantIdx].content = assistantBuffer;
        assistantBuffer = "";
        lastAssistantIdx = -1;
      }
      messages.push({
        id: `err-${i}`,
        role: "system",
        content: content || "发生错误",
        timestamp: Date.now(),
      });
    }
  }

  // Final flush
  if (assistantBuffer && lastAssistantIdx >= 0) {
    messages[lastAssistantIdx].content = assistantBuffer;
  }

  return messages;
}

// ─── Chat message components ─────────────────────────────────────────

function UserBubble({ msg }: { msg: ChatMessage }) {
  return (
    <div className="flex justify-end mb-3">
      <div className="max-w-[70%] rounded-2xl rounded-br-md bg-blue-600 px-4 py-2.5 text-sm text-white whitespace-pre-wrap break-words">
        {msg.content}
      </div>
    </div>
  );
}

function AssistantBubble({ msg }: { msg: ChatMessage }) {
  return (
    <div className="flex justify-start mb-3">
      <div className="max-w-[80%]">
        <div className="flex items-center gap-2 mb-1">
          <span className="text-[10px] font-medium text-zinc-500">
            {msg.isThinking ? "思考中..." : msg.content ? "助手" : ""}
          </span>
        </div>
        {msg.isThinking ? (
          <div className="rounded-2xl rounded-bl-md bg-zinc-800 dark:bg-zinc-800 light:bg-zinc-100 px-4 py-2.5 text-sm text-purple-400 italic">
            {msg.content}
          </div>
        ) : msg.content ? (
          <div className="rounded-2xl rounded-bl-md bg-zinc-800 dark:bg-zinc-800 light:bg-zinc-100 px-4 py-2.5 text-sm text-zinc-200 dark:text-zinc-200 light:text-zinc-800 whitespace-pre-wrap break-words">
            {msg.content}
          </div>
        ) : null}
      </div>
    </div>
  );
}

function ToolCallBubble({ msg, expanded, onToggle }: { msg: ChatMessage; expanded: boolean; onToggle: () => void }) {
  return (
    <div className="flex justify-start mb-2">
      <div className="max-w-[80%]">
        <button
          onClick={onToggle}
          className="flex items-center gap-2 rounded-lg bg-blue-500/10 border border-blue-500/20 px-3 py-1.5 text-xs hover:bg-blue-500/15 transition-colors"
        >
          <span className="text-blue-400">▶</span>
          <span className="font-mono text-blue-400">{msg.toolName}</span>
          <span className="text-zinc-500">{expanded ? "▲" : "▼"}</span>
        </button>
        {expanded && msg.content && (
          <pre className="mt-1 rounded-lg bg-zinc-900 dark:bg-zinc-900 light:bg-zinc-50 border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 p-3 text-[11px] text-zinc-300 whitespace-pre-wrap break-all max-h-48 overflow-auto">
            {msg.content.length > 2000 ? msg.content.slice(0, 2000) + "..." : msg.content}
          </pre>
        )}
      </div>
    </div>
  );
}

function ToolResultBubble({ msg, expanded, onToggle }: { msg: ChatMessage; expanded: boolean; onToggle: () => void }) {
  if (!msg.content) return null;
  return (
    <div className="flex justify-start mb-2">
      <div className="max-w-[80%]">
        <button
          onClick={onToggle}
          className="flex items-center gap-2 rounded-lg bg-green-500/10 border border-green-500/20 px-3 py-1.5 text-xs hover:bg-green-500/15 transition-colors"
        >
          <span className="text-green-400">◀</span>
          {msg.toolName && <span className="font-mono text-green-400">{msg.toolName}</span>}
          <span className="text-zinc-500">结果</span>
          <span className="text-zinc-500">{expanded ? "▲" : "▼"}</span>
        </button>
        {expanded && (
          <pre className="mt-1 rounded-lg bg-zinc-900 dark:bg-zinc-900 light:bg-zinc-50 border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 p-3 text-[11px] text-zinc-300 whitespace-pre-wrap break-all max-h-48 overflow-auto">
            {msg.content.length > 2000 ? msg.content.slice(0, 2000) + "..." : msg.content}
          </pre>
        )}
      </div>
    </div>
  );
}

function SystemBubble({ msg }: { msg: ChatMessage }) {
  return (
    <div className="flex justify-center mb-2">
      <div className="rounded-lg bg-red-500/10 border border-red-500/20 px-4 py-1.5 text-xs text-red-400">
        {msg.content}
      </div>
    </div>
  );
}

// ─── Status & mode configs ───────────────────────────────────────────

const statusConfig: Record<string, { dot: string; label: string }> = {
  starting: { dot: "bg-yellow-400", label: "启动中" },
  idle: { dot: "bg-green-400", label: "空闲" },
  working: { dot: "bg-blue-400", label: "工作中" },
  waiting_approval: { dot: "bg-orange-400", label: "等待审批" },
  paused: { dot: "bg-zinc-400", label: "已暂停" },
  stopped: { dot: "bg-zinc-500", label: "已停止" },
  error: { dot: "bg-red-400", label: "错误" },
};

const modeLabels: Record<string, string> = {
  strict: "严格",
  moderate: "适度",
  permissive: "宽松",
};

// ─── Approval Banner ─────────────────────────────────────────────────

function ApprovalBanner({
  approvals,
  onApprove,
  onReject,
}: {
  approvals: { id: string; tool: string; description: string; severity: string }[];
  onApprove: (id: string) => void;
  onReject: (id: string) => void;
}) {
  if (approvals.length === 0) return null;
  const a = approvals[0];
  const severityColor = a.severity === "high"
    ? "text-red-400 bg-red-400/10 border-red-400/20"
    : a.severity === "medium"
    ? "text-yellow-400 bg-yellow-400/10 border-yellow-400/20"
    : "text-green-400 bg-green-400/10 border-green-400/20";

  return (
    <div className="border-b border-orange-500/20 bg-orange-500/5 px-4 py-2.5 shrink-0">
      <div className="flex items-center gap-3">
        <div className="flex-1 min-w-0">
          <div className="flex items-center gap-2 mb-0.5">
            <span className="text-xs font-medium text-orange-400">等待审批</span>
            <span className={`text-[10px] px-1.5 py-0.5 rounded border ${severityColor}`}>{a.severity}</span>
            <span className="text-[10px] font-mono text-zinc-400">{a.tool}</span>
            {approvals.length > 1 && <span className="text-[10px] text-zinc-500">+{approvals.length - 1}</span>}
          </div>
          <p className="text-xs text-zinc-400 truncate">{a.description}</p>
        </div>
        <div className="flex gap-2 shrink-0">
          <button onClick={() => onApprove(a.id)} className="px-3 py-1 rounded text-xs font-medium bg-green-600/20 text-green-400 hover:bg-green-600/30 transition-colors">批准</button>
          <button onClick={() => onReject(a.id)} className="px-3 py-1 rounded text-xs font-medium bg-red-600/20 text-red-400 hover:bg-red-600/30 transition-colors">拒绝</button>
        </div>
      </div>
    </div>
  );
}

// ─── Main component ──────────────────────────────────────────────────

export default function SessionDetailClient() {
  // In static export + Go embed mode, useParams() returns the build-time "_placeholder"
  // instead of the actual ID from the URL. Extract from pathname instead.
  const id = typeof window !== "undefined"
    ? window.location.pathname.split("/").filter(Boolean).pop() || ""
    : "";
  const { session, loading, events, sendInput, setMode } = useSessionDetail(id);
  const { approvals, approve, reject } = useSessionApprovals(id);
  const [input, setInput] = useState("");
  const [attachments, setAttachments] = useState<AttachmentInput[]>([]);
  const [showTerminal, setShowTerminal] = useState(false);
  const [expandedTools, setExpandedTools] = useState<Set<string>>(new Set());
  const chatEndRef = useRef<HTMLDivElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);

  const chatMessages = eventToMessages(events);

  // Auto-scroll chat
  useEffect(() => {
    chatEndRef.current?.scrollIntoView({ behavior: "smooth" });
  }, [chatMessages.length, events.length]);

  const pendingApprovals = approvals.filter((a) => a.status === "pending");
  const cfg = session ? (statusConfig[session.status] || { dot: "bg-zinc-500", label: session.status }) : null;

  const handleSendInput = () => {
    if (!input.trim() && attachments.length === 0) return;
    sendInput(input.trim(), attachments);
    setInput("");
    setAttachments([]);
    if (fileInputRef.current) {
      fileInputRef.current.value = "";
    }
  };

  const handleFileChange = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const files = Array.from(e.target.files || []);
    const next: AttachmentInput[] = await Promise.all(files.map(async (file) => {
      const data = await file.arrayBuffer();
      const bytes = new Uint8Array(data);
      let binary = "";
      for (const b of bytes) binary += String.fromCharCode(b);
      const base64 = btoa(binary);
      const kind = file.type.startsWith("image/") ? "image" : "file";
      return {
        kind,
        name: file.name,
        mime_type: file.type || undefined,
        data: base64,
      };
    }));
    setAttachments(next);
  };

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === "Enter" && !e.shiftKey) {
      e.preventDefault();
      handleSendInput();
    }
  };

  const toggleTool = (id: string) => {
    setExpandedTools((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  if (loading) {
    return <div className="flex-1 flex items-center justify-center text-zinc-500 text-sm">加载中...</div>;
  }

  if (!session) {
    return (
      <div className="flex-1 flex flex-col items-center justify-center text-zinc-500">
        <p className="text-sm mb-3">会话不存在或已删除</p>
        <button onClick={() => { window.location.href = "/sessions"; }} className="text-xs text-blue-400 hover:underline">返回会话列表</button>
      </div>
    );
  }

  return (
    <div className="flex-1 flex flex-col min-h-0 overflow-hidden">
      {/* Header bar */}
      <div className="flex items-center gap-3 px-4 py-2 border-b border-zinc-800 dark:border-zinc-800 light:border-zinc-200 shrink-0">
        <button onClick={() => { window.location.href = "/sessions"; }} className="text-zinc-500 hover:text-zinc-300 text-sm mr-1">←</button>
        <span className="text-sm font-medium dark:text-zinc-100 light:text-zinc-900">{session.name}</span>
        {cfg && (
          <>
            <span className="text-zinc-600">|</span>
            <div className="flex items-center gap-1.5">
              <span className={`w-1.5 h-1.5 rounded-full ${cfg.dot}`} />
              <span className="text-[11px] text-zinc-400">{cfg.label}</span>
            </div>
          </>
        )}
        <span className="text-zinc-600">|</span>
        <span className="text-[11px] text-zinc-500 uppercase">{session.agent_type}</span>
        <span className="text-zinc-600">|</span>
        <span className="text-[11px] text-zinc-500 font-mono truncate max-w-[200px]">{session.workspace}</span>
        <div className="flex-1" />
        <select
          className="text-[11px] bg-zinc-800 dark:bg-zinc-800 light:bg-zinc-100 border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded px-2 py-1 text-zinc-400"
          value="moderate"
          onChange={(e) => setMode(e.target.value)}
        >
          <option value="strict">{modeLabels.strict}</option>
          <option value="moderate">{modeLabels.moderate}</option>
          <option value="permissive">{modeLabels.permissive}</option>
        </select>
        <button
          onClick={() => setShowTerminal(!showTerminal)}
          className={`text-[11px] px-2 py-1 rounded transition-colors ${
            showTerminal
              ? "bg-zinc-700 dark:bg-zinc-700 light:bg-zinc-200 text-zinc-300"
              : "text-zinc-500 hover:text-zinc-300"
          }`}
        >
          终端
        </button>
      </div>

      <ApprovalBanner approvals={pendingApprovals} onApprove={approve} onReject={reject} />

      <div className="flex-1 flex min-h-0 overflow-hidden">
        {/* Chat area */}
        <div className="flex-1 flex flex-col min-h-0">
          <div className="flex-1 overflow-y-auto px-4 py-4">
            {chatMessages.length === 0 ? (
              <div className="flex flex-col items-center justify-center h-full text-zinc-600">
                <div className="text-3xl mb-3 opacity-20">💬</div>
                <p className="text-sm">发送消息开始对话</p>
                <p className="text-xs text-zinc-700 mt-1">在下方输入 prompt 或切换终端查看原始输出</p>
              </div>
            ) : (
              chatMessages.map((msg) => {
                switch (msg.role) {
                  case "user":
                    return <UserBubble key={msg.id} msg={msg} />;
                  case "assistant":
                    return <AssistantBubble key={msg.id} msg={msg} />;
                  case "tool_call":
                    return <ToolCallBubble key={msg.id} msg={msg} expanded={expandedTools.has(msg.id)} onToggle={() => toggleTool(msg.id)} />;
                  case "tool_result":
                    return <ToolResultBubble key={msg.id} msg={msg} expanded={expandedTools.has(msg.id)} onToggle={() => toggleTool(msg.id)} />;
                  case "system":
                    return <SystemBubble key={msg.id} msg={msg} />;
                  default:
                    return null;
                }
              })
            )}
            <div ref={chatEndRef} />
          </div>

          {/* Input bar */}
          <div className="border-t border-zinc-800 dark:border-zinc-800 light:border-zinc-200 px-4 py-3 shrink-0">
            <div className="flex gap-2 max-w-3xl mx-auto">
              <input
                ref={fileInputRef}
                type="file"
                multiple
                className="hidden"
                onChange={handleFileChange}
              />
              <textarea
                value={input}
                onChange={(e) => setInput(e.target.value)}
                onKeyDown={handleKeyDown}
                placeholder="输入消息... (Enter 发送, Shift+Enter 换行)"
                rows={1}
                className="flex-1 bg-zinc-800 dark:bg-zinc-800 light:bg-zinc-100 border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 rounded-xl px-4 py-2.5 text-sm text-zinc-100 dark:text-zinc-100 light:text-zinc-900 placeholder-zinc-600 focus:outline-none focus:ring-1 focus:ring-blue-500 resize-none"
                style={{ minHeight: "40px", maxHeight: "120px" }}
                onInput={(e) => {
                  const t = e.target as HTMLTextAreaElement;
                  t.style.height = "auto";
                  t.style.height = Math.min(t.scrollHeight, 120) + "px";
                }}
              />
              <button
                onClick={() => fileInputRef.current?.click()}
                className="px-3 py-2.5 rounded-xl bg-zinc-800 dark:bg-zinc-800 light:bg-zinc-100 border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 text-xs text-zinc-300 shrink-0"
              >
                附件{attachments.length > 0 ? `(${attachments.length})` : ""}
              </button>
              <button
                onClick={handleSendInput}
                disabled={(!input.trim() && attachments.length === 0) || session.status === "stopped"}
                className="px-5 py-2.5 rounded-xl bg-blue-600 hover:bg-blue-500 disabled:opacity-40 text-sm font-medium transition-colors shrink-0"
              >
                发送
              </button>
            </div>
          </div>
        </div>

        {/* Terminal panel (toggleable) */}
        {showTerminal && (
          <div className="w-[45%] border-l border-zinc-800 dark:border-zinc-800 light:border-zinc-200 flex flex-col shrink-0">
            <TerminalPanel sessionId={id} />
          </div>
        )}
      </div>
    </div>
  );
}
