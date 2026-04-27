"use client";

import { useState } from "react";
import type { ConsoleEvent } from "@/hooks/useApi";

type Segment =
  | { kind: "text"; content: string }
  | { kind: "code"; content: string; lang: string };

function sourceLabel(source: string) {
  switch (source) {
    case "im": return "IM";
    case "web": return "WEB";
    case "runtime": return "RUN";
    case "system": return "SYS";
    default: return source || "UNK";
  }
}

function eventTitle(evt: ConsoleEvent) {
  switch (evt.type) {
    case "user.input": return "User Input";
    case "assistant.text": return "Assistant";
    case "assistant.thinking": return "Thinking";
    case "tool.use": return `Tool Use${evt.tool_name ? ` · ${evt.tool_name}` : ""}`;
    case "tool.result": return `Tool Result${evt.tool_name ? ` · ${evt.tool_name}` : ""}`;
    case "session.control": return "Control";
    case "session.done": return "Done";
    case "session.error": return "Error";
    default: return evt.type;
  }
}

function eventTone(evt: ConsoleEvent) {
  if (evt.type === "session.error") return "border-red-500/25 bg-red-500/[0.06] text-red-100";
  if (evt.type === "session.control" || evt.type === "session.done") return "border-zinc-700/70 bg-zinc-900/60 text-zinc-100";
  if (evt.type.startsWith("tool.")) return "border-cyan-400/20 bg-cyan-400/[0.04] text-cyan-50";
  if (evt.type === "user.input") return "border-amber-300/20 bg-amber-300/[0.05] text-amber-50";
  if (evt.type.startsWith("assistant.")) return "border-emerald-300/20 bg-emerald-300/[0.04] text-emerald-50";
  return "border-zinc-700/70 bg-zinc-900/60 text-zinc-100";
}

function formatTime(ts: number) {
  if (!ts) return "";
  return new Date(ts * 1000).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

function parseSegments(text: string): Segment[] {
  const segments: Segment[] = [];
  const re = /```([^\n`]*)\n([\s\S]*?)```/g;
  let last = 0;
  let match: RegExpExecArray | null;
  while ((match = re.exec(text)) !== null) {
    if (match.index > last) {
      segments.push({ kind: "text", content: text.slice(last, match.index) });
    }
    segments.push({ kind: "code", lang: match[1].trim(), content: match[2].replace(/\n$/, "") });
    last = re.lastIndex;
  }
  if (last < text.length) {
    segments.push({ kind: "text", content: text.slice(last) });
  }
  return segments.length ? segments : [{ kind: "text", content: text }];
}

function lineCount(text: string) {
  if (!text) return 0;
  return text.split("\n").length;
}

function shouldCollapseText(text: string, defaultCollapsed: boolean) {
  return defaultCollapsed || text.length > 2200 || lineCount(text) > 40;
}

function CopyButton({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <button
      type="button"
      onClick={() => {
        navigator.clipboard.writeText(text);
        setCopied(true);
        setTimeout(() => setCopied(false), 1200);
      }}
      className="rounded-md border border-white/10 bg-black/30 px-2 py-1 font-mono text-[10px] uppercase tracking-[0.16em] text-zinc-400 hover:text-zinc-100"
    >
      {copied ? "copied" : "copy"}
    </button>
  );
}

function CollapsibleText({
  text,
  defaultCollapsed = false,
  previewLines = 8,
}: {
  text: string;
  defaultCollapsed?: boolean;
  previewLines?: number;
}) {
  const collapsible = shouldCollapseText(text, defaultCollapsed);
  const [expanded, setExpanded] = useState(!collapsible);
  const lines = text.split("\n");
  const preview = lines.slice(0, previewLines).join("\n");

  if (!collapsible) {
    return <pre className="whitespace-pre-wrap break-words font-mono text-[13px] leading-6 text-zinc-100">{text}</pre>;
  }

  return (
    <div>
      {!expanded && (
        <pre className="max-h-48 overflow-hidden whitespace-pre-wrap break-words font-mono text-[13px] leading-6 text-zinc-300">
          {preview}
          {lines.length > previewLines ? "\n..." : ""}
        </pre>
      )}
      {expanded && (
        <pre className="max-h-[34rem] overflow-auto whitespace-pre-wrap break-words rounded-xl border border-zinc-800 bg-black/30 p-3 font-mono text-[13px] leading-6 text-zinc-100">
          {text}
        </pre>
      )}
      <div className="mt-2 flex items-center gap-2">
        <button
          type="button"
          onClick={() => setExpanded((v) => !v)}
          className="rounded-md border border-white/10 bg-black/30 px-2 py-1 font-mono text-[10px] uppercase tracking-[0.16em] text-zinc-400 hover:text-zinc-100"
        >
          {expanded ? "collapse" : `expand · ${lines.length} lines`}
        </button>
        <CopyButton text={text} />
      </div>
    </div>
  );
}

function CodeBlock({ code, lang }: { code: string; lang: string }) {
  const lines = lineCount(code);
  const defaultCollapsed = lines > 24 || code.length > 1800;
  const [expanded, setExpanded] = useState(!defaultCollapsed);
  const preview = code.split("\n").slice(0, 10).join("\n");

  return (
    <div className="my-3 overflow-hidden rounded-xl border border-zinc-800 bg-[#05070d]">
      <div className="flex items-center justify-between border-b border-zinc-800 bg-zinc-950 px-3 py-2">
        <div className="font-mono text-[10px] uppercase tracking-[0.2em] text-zinc-500">
          code{lang ? ` · ${lang}` : ""} · {lines} lines
        </div>
        <div className="flex gap-2">
          <button
            type="button"
            onClick={() => setExpanded((v) => !v)}
            className="rounded-md border border-white/10 px-2 py-1 font-mono text-[10px] uppercase tracking-[0.16em] text-zinc-400 hover:text-zinc-100"
          >
            {expanded ? "collapse" : "expand"}
          </button>
          <CopyButton text={code} />
        </div>
      </div>
      <pre className={`overflow-auto p-3 font-mono text-[12px] leading-5 text-zinc-200 ${expanded ? "max-h-[34rem]" : "max-h-56"}`}>
        {expanded ? code : `${preview}${lines > 10 ? "\n..." : ""}`}
      </pre>
    </div>
  );
}

function TextWithCode({ text, defaultCollapsed = false }: { text: string; defaultCollapsed?: boolean }) {
  const segments = parseSegments(text);
  return (
    <div>
      {segments.map((segment, index) => {
        if (segment.kind === "code") {
          return <CodeBlock key={index} code={segment.content} lang={segment.lang} />;
        }
        if (!segment.content.trim()) return null;
        return <CollapsibleText key={index} text={segment.content.trim()} defaultCollapsed={defaultCollapsed} />;
      })}
    </div>
  );
}

function EventBody({ evt }: { evt: ConsoleEvent }) {
  const text = evt.text || "";
  if (!text) {
    return <div className="font-mono text-[12px] text-zinc-500">(no text)</div>;
  }
  if (evt.type === "tool.result") {
    return <TextWithCode text={text} defaultCollapsed />;
  }
  if (evt.type === "assistant.thinking") {
    return <TextWithCode text={text} defaultCollapsed />;
  }
  if (evt.type === "session.control" || evt.type === "session.done") {
    return <div className="font-mono text-[12px] text-zinc-300">{text}</div>;
  }
  if (evt.type === "session.error") {
    return <TextWithCode text={text} />;
  }
  return <TextWithCode text={text} />;
}

function MetadataBlock({ evt }: { evt: ConsoleEvent }) {
  const metadata = evt.metadata;
  if (!metadata || Object.keys(metadata).length === 0) return null;
  const interesting: Record<string, unknown> = {};
  for (const key of ["backend", "agent_session_id", "resume_attempted", "runtime_restarted", "permission_id", "context_usage"]) {
    if (key in metadata) {
      interesting[key] = metadata[key];
    }
  }
  if (Object.keys(interesting).length === 0) return null;
  return (
    <pre className="mt-3 overflow-auto rounded-xl border border-white/8 bg-black/25 p-3 font-mono text-[11px] leading-5 text-zinc-400">
      {JSON.stringify(interesting, null, 2)}
    </pre>
  );
}

export default function ConsolePanel({ events }: { events: ConsoleEvent[] }) {
  if (events.length === 0) {
    return (
      <div className="flex min-h-[360px] flex-1 items-center justify-center rounded-3xl border border-dashed border-zinc-800 bg-zinc-950/40 p-8 text-center">
        <div>
          <div className="font-mono text-xs uppercase tracking-[0.35em] text-zinc-600">Session Console</div>
          <p className="mt-3 text-sm text-zinc-400">暂无会话事件。IM 和 Web 输入、Agent 输出都会显示在这里。</p>
        </div>
      </div>
    );
  }

  return (
    <div className="space-y-3">
      {events.map((evt) => (
        <div key={evt.id || `${evt.session_id}-${evt.seq}`} className={`rounded-2xl border p-4 ${eventTone(evt)}`}>
          <div className="mb-2 flex flex-wrap items-center justify-between gap-3">
            <div className="flex min-w-0 items-center gap-2">
              <span className="rounded-full border border-white/10 bg-black/30 px-2 py-0.5 font-mono text-[10px] tracking-[0.18em] text-zinc-400">
                {sourceLabel(evt.source)}
              </span>
              <span className="truncate text-xs font-semibold uppercase tracking-[0.16em] text-zinc-300">
                {eventTitle(evt)}
              </span>
            </div>
            <span className="font-mono text-[10px] text-zinc-600">#{evt.seq} {formatTime(evt.created_at)}</span>
          </div>
          <EventBody evt={evt} />
          <MetadataBlock evt={evt} />
        </div>
      ))}
    </div>
  );
}
