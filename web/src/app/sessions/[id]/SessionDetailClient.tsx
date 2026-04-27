"use client";

import { useEffect, useRef, useState } from "react";
import {
  AttachmentInput,
  useSessionApprovals,
  useSessionDetail,
} from "@/hooks/useApi";
import ConsolePanel from "@/components/ConsolePanel";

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
  const approval = approvals[0];
  const severityColor =
    approval.severity === "high"
      ? "text-red-400 bg-red-400/10 border-red-400/20"
      : approval.severity === "medium"
        ? "text-yellow-400 bg-yellow-400/10 border-yellow-400/20"
        : "text-green-400 bg-green-400/10 border-green-400/20";

  return (
    <div className="border-b border-orange-500/20 bg-orange-500/[0.06] px-4 py-3 md:px-5">
      <div className="flex items-center gap-3">
        <div className="min-w-0 flex-1">
          <div className="mb-1 flex items-center gap-2">
            <span className="font-mono text-[11px] uppercase tracking-[0.2em] text-orange-300">
              Approval
            </span>
            <span className={`rounded-full border px-2 py-0.5 text-[10px] ${severityColor}`}>
              {approval.severity}
            </span>
            <span className="font-mono text-[11px] text-zinc-400">{approval.tool}</span>
            {approvals.length > 1 && (
              <span className="font-mono text-[11px] text-zinc-500">+{approvals.length - 1}</span>
            )}
          </div>
          <p className="truncate text-xs text-zinc-400">{approval.description}</p>
        </div>
        <div className="flex shrink-0 gap-2">
          <button
            onClick={() => onApprove(approval.id)}
            className="rounded-full border border-green-400/20 bg-green-500/10 px-3 py-1.5 font-mono text-[11px] uppercase tracking-[0.18em] text-green-300 transition-colors hover:bg-green-500/15"
          >
            Allow
          </button>
          <button
            onClick={() => onReject(approval.id)}
            className="rounded-full border border-red-400/20 bg-red-500/10 px-3 py-1.5 font-mono text-[11px] uppercase tracking-[0.18em] text-red-300 transition-colors hover:bg-red-500/15"
          >
            Deny
          </button>
        </div>
      </div>
    </div>
  );
}

export default function SessionDetailClient() {
  const id =
    typeof window !== "undefined"
      ? window.location.pathname.split("/").filter(Boolean).pop() || ""
      : "";
  const { session, loading, consoleEvents, sendInput, setMode } = useSessionDetail(id);
  const { approvals, approve, reject } = useSessionApprovals(id);
  const [input, setInput] = useState("");
  const [attachments, setAttachments] = useState<AttachmentInput[]>([]);
  const chatEndRef = useRef<HTMLDivElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    chatEndRef.current?.scrollIntoView({ behavior: "smooth" });
  }, [consoleEvents.length]);

  const pendingApprovals = approvals.filter((approval) => approval.status === "pending");
  const cfg = session ? statusConfig[session.status] || { dot: "bg-zinc-500", label: session.status } : null;
  const toolEvents = consoleEvents.filter((evt) => evt.type === "tool.use" || evt.type === "tool.result").length;
  const assistantEvents = consoleEvents.filter((evt) => evt.type === "assistant.text").length;
  const runtime = session?.runtime;
  const runtimeBackend = typeof runtime?.backend === "string" ? runtime.backend : "";
  const runtimeThreadId =
    typeof runtime?.agent_session_id === "string" && runtime.agent_session_id
      ? runtime.agent_session_id
      : session?.agent_session_id || "";
  const contextUsage = runtime?.context_usage && typeof runtime.context_usage === "object"
      ? runtime.context_usage
      : null;
  const rateLimits =
    runtime?.rate_limits && typeof runtime.rate_limits === "object"
      ? runtime.rate_limits
      : null;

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
    const next: AttachmentInput[] = await Promise.all(
      files.map(async (file) => {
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
      }),
    );
    setAttachments(next);
  };

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === "Enter" && !e.shiftKey) {
      e.preventDefault();
      handleSendInput();
    }
  };

  if (loading) {
    return <div className="flex flex-1 items-center justify-center text-sm text-zinc-500">加载中...</div>;
  }

  if (!session) {
    return (
      <div className="flex flex-1 flex-col items-center justify-center text-zinc-500">
        <p className="mb-3 text-sm">会话不存在或已删除</p>
        <button
          onClick={() => {
            window.location.href = "/sessions";
          }}
          className="text-xs text-blue-400 hover:underline"
        >
          返回会话列表
        </button>
      </div>
    );
  }

  const sessionWithApprovalMode = session as (typeof session & { approval_mode?: string }) | null;
  const modeValue =
    typeof sessionWithApprovalMode?.approval_mode === "string"
      ? sessionWithApprovalMode.approval_mode || "moderate"
      : "moderate";

  return (
    <div className="relative flex flex-1 flex-col overflow-hidden bg-[radial-gradient(circle_at_top,rgba(56,189,248,0.12),transparent_28%),linear-gradient(180deg,#050816_0%,#090b12_45%,#05070d_100%)]">
      <div
        className="pointer-events-none absolute inset-0 opacity-[0.08]"
        style={{
          backgroundImage:
            "linear-gradient(rgba(255,255,255,0.08) 1px, transparent 1px), linear-gradient(90deg, rgba(255,255,255,0.08) 1px, transparent 1px)",
          backgroundSize: "28px 28px",
        }}
      />
      <div className="relative flex min-h-0 flex-1 flex-col px-3 pb-3 pt-3 md:px-5">
        <div className="mb-3 flex min-h-0 flex-1 flex-col rounded-[26px] border border-white/10 bg-black/30 shadow-[0_25px_90px_rgba(0,0,0,0.45)] backdrop-blur-xl">
          <div className="flex flex-wrap items-center gap-3 border-b border-white/8 px-4 py-3 md:px-5">
            <button
              onClick={() => {
                window.location.href = "/sessions";
              }}
              className="rounded-full border border-zinc-800 bg-zinc-950/80 px-3 py-1 font-mono text-[11px] uppercase tracking-[0.22em] text-zinc-400 transition-colors hover:border-zinc-700 hover:text-zinc-200"
            >
              Back
            </button>
            <div className="min-w-0 flex-1">
              <div className="truncate font-mono text-[15px] font-semibold tracking-[0.08em] text-zinc-100">
                {session.name}
              </div>
              <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-zinc-500">
                {cfg && (
                  <span className="inline-flex items-center gap-1.5 font-mono uppercase tracking-[0.2em]">
                    <span className={`h-1.5 w-1.5 rounded-full ${cfg.dot}`} />
                    {cfg.label}
                  </span>
                )}
                <span className="font-mono uppercase tracking-[0.2em] text-zinc-400/90">{session.agent_type}</span>
                <span className="max-w-[28rem] truncate font-mono text-zinc-500">{session.workspace}</span>
              </div>
            </div>
            <div className="flex w-full flex-wrap items-center gap-2 sm:w-auto">
              <div className="rounded-full border border-emerald-400/12 bg-emerald-400/[0.05] px-3 py-1 font-mono text-[11px] uppercase tracking-[0.2em] text-emerald-200/80">
                output {assistantEvents}
              </div>
              <div className="rounded-full border border-sky-400/12 bg-sky-400/[0.05] px-3 py-1 font-mono text-[11px] uppercase tracking-[0.2em] text-sky-200/80">
                tools {toolEvents}
              </div>
              {runtimeBackend && (
                <div className="rounded-full border border-fuchsia-400/12 bg-fuchsia-400/[0.05] px-3 py-1 font-mono text-[11px] uppercase tracking-[0.2em] text-fuchsia-200/80">
                  backend {runtimeBackend}
                </div>
              )}
              <select
                className="rounded-full border border-zinc-800 bg-zinc-950/80 px-3 py-1 font-mono text-[11px] uppercase tracking-[0.16em] text-zinc-300 outline-none transition-colors hover:border-zinc-700"
                value={modeValue}
                onChange={(e) => setMode(e.target.value)}
              >
                <option value="strict">{modeLabels.strict}</option>
                <option value="moderate">{modeLabels.moderate}</option>
                <option value="permissive">{modeLabels.permissive}</option>
              </select>
            </div>
          </div>

          <ApprovalBanner approvals={pendingApprovals} onApprove={approve} onReject={reject} />

          <div className="flex min-h-0 flex-1 overflow-hidden max-md:flex-col">
            <div className="flex min-h-0 flex-1 flex-col">
              <div className="border-b border-white/8 px-4 py-2 md:px-5">
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <div className="font-mono text-[11px] uppercase tracking-[0.24em] text-zinc-500">
                    Persistent Session Console
                  </div>
                  <div className="font-mono text-[11px] text-zinc-600">events {consoleEvents.length}</div>
                </div>
                {(runtimeThreadId || contextUsage || rateLimits) && (
                  <div className="mt-2 grid gap-2 font-mono text-[11px] text-zinc-500 md:grid-cols-2">
                    {runtimeThreadId && (
                      <div className="truncate rounded-xl border border-white/8 bg-black/20 px-3 py-2">
                        thread: <span className="text-zinc-300">{runtimeThreadId}</span>
                      </div>
                    )}
                    {contextUsage && (
                      <div className="truncate rounded-xl border border-white/8 bg-black/20 px-3 py-2">
                        context: <span className="text-zinc-300">{JSON.stringify(contextUsage)}</span>
                      </div>
                    )}
                    {rateLimits && (
                      <div className="truncate rounded-xl border border-white/8 bg-black/20 px-3 py-2">
                        limits: <span className="text-zinc-300">{JSON.stringify(rateLimits)}</span>
                      </div>
                    )}
                  </div>
                )}
              </div>
              <div className="flex-1 overflow-y-auto px-4 py-4 md:px-5">
                <ConsolePanel events={consoleEvents} />
                <div ref={chatEndRef} />
              </div>

              <div className="border-t border-white/8 px-4 py-3 md:px-5">
                <input
                  ref={fileInputRef}
                  type="file"
                  multiple
                  className="hidden"
                  onChange={handleFileChange}
                />
                {attachments.length > 0 && (
                  <div className="mb-3 flex flex-wrap gap-2">
                    {attachments.map((attachment, index) => (
                      <span
                        key={`${attachment.name}-${index}`}
                        className="rounded-full border border-zinc-800 bg-zinc-950/90 px-3 py-1 font-mono text-[11px] text-zinc-400"
                      >
                        {attachment.kind}:{attachment.name}
                      </span>
                    ))}
                  </div>
                )}
                <div className="rounded-[22px] border border-zinc-800 bg-black/40 p-2 shadow-[inset_0_1px_0_rgba(255,255,255,0.03)]">
                  <div className="flex flex-col gap-2 sm:flex-row">
                    <div className="hidden select-none items-start px-3 pt-3 font-mono text-[12px] text-cyan-300/70 md:flex">
                      &gt;
                    </div>
                    <textarea
                      value={input}
                      onChange={(e) => setInput(e.target.value)}
                      onKeyDown={handleKeyDown}
                      placeholder="输入消息... Enter 发送，Shift+Enter 换行"
                      rows={1}
                      className="flex-1 resize-none bg-transparent px-2 py-2.5 font-mono text-[13px] leading-6 text-zinc-100 placeholder:text-zinc-600 focus:outline-none"
                      style={{ minHeight: "46px", maxHeight: "140px" }}
                      onInput={(e) => {
                        const target = e.target as HTMLTextAreaElement;
                        target.style.height = "auto";
                        target.style.height = `${Math.min(target.scrollHeight, 140)}px`;
                      }}
                    />
                    <div className="flex shrink-0 items-center justify-end gap-2">
                      <button
                        onClick={() => fileInputRef.current?.click()}
                        className="rounded-full border border-zinc-800 bg-zinc-950/90 px-3 py-2 font-mono text-[11px] uppercase tracking-[0.16em] text-zinc-400 transition-colors hover:border-zinc-700 hover:text-zinc-200"
                      >
                        file{attachments.length > 0 ? ` ${attachments.length}` : ""}
                      </button>
                      <button
                        onClick={handleSendInput}
                        disabled={(!input.trim() && attachments.length === 0) || session.status === "stopped"}
                        className="rounded-full border border-cyan-400/30 bg-cyan-400/[0.12] px-4 py-2 font-mono text-[11px] uppercase tracking-[0.22em] text-cyan-100 transition-colors hover:bg-cyan-400/[0.18] disabled:cursor-not-allowed disabled:opacity-35"
                      >
                        send
                      </button>
                    </div>
                  </div>
                </div>
              </div>
            </div>

          </div>
        </div>
      </div>
    </div>
  );
}
