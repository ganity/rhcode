"use client";

import Link from "next/link";
import { useApprovals, ApprovalRequest } from "@/hooks/useApi";

const severityConfig: Record<string, { color: string; bg: string; border: string; label: string }> = {
  low: { color: "text-green-400", bg: "bg-green-400/10", border: "border-green-400/20", label: "低" },
  medium: { color: "text-yellow-400", bg: "bg-yellow-400/10", border: "border-yellow-400/20", label: "中" },
  high: { color: "text-red-400", bg: "bg-red-400/10", border: "border-red-400/20", label: "高" },
};

const statusConfig: Record<string, { color: string; label: string }> = {
  pending: { color: "text-orange-400", label: "待审批" },
  approved: { color: "text-green-400", label: "已批准" },
  rejected: { color: "text-red-400", label: "已拒绝" },
  expired: { color: "text-zinc-500", label: "已过期" },
};

function ApprovalCard({
  approval,
  onApprove,
  onReject,
}: {
  approval: ApprovalRequest;
  onApprove: (id: string) => void;
  onReject: (id: string) => void;
}) {
  const sev = severityConfig[approval.severity] || severityConfig.low;
  const stat = statusConfig[approval.status] || { color: "text-zinc-400", label: approval.status };
  const isPending = approval.status === "pending";

  return (
    <div className={`rounded-lg border bg-zinc-900 dark:bg-zinc-900 light:bg-white ${
      isPending ? "border-orange-500/30 dark:border-orange-500/30 light:border-orange-400/30" : "border-zinc-800 dark:border-zinc-800 light:border-zinc-200"
    }`}>
      <div className="p-4">
        <div className="flex items-center gap-2 mb-2">
          <span className={`text-[10px] font-medium px-1.5 py-0.5 rounded border ${sev.bg} ${sev.color} ${sev.border}`}>
            {sev.label}
          </span>
          <span className={`text-[10px] font-medium ${stat.color}`}>
            {stat.label}
          </span>
          <span className="text-[10px] text-zinc-600 uppercase">{approval.agent_type}</span>
          <div className="flex-1" />
          <Link
            href={`/sessions/${approval.session_id}`}
            className="text-[10px] text-blue-400 hover:underline"
          >
            查看会话
          </Link>
        </div>

        <div className="text-sm font-medium font-mono text-zinc-300 dark:text-zinc-300 light:text-zinc-700 mb-1.5">
          {approval.tool}
        </div>

        <p className="text-xs text-zinc-400 dark:text-zinc-400 light:text-zinc-500 leading-relaxed mb-3">
          {approval.description}
        </p>

        <div className="flex items-center justify-between">
          <span className="text-[10px] text-zinc-600">
            {new Date(approval.created_at * 1000).toLocaleString("zh-CN", { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" })}
          </span>
          {isPending && (
            <div className="flex gap-2">
              <button
                onClick={() => onApprove(approval.id)}
                className="px-3 py-1 rounded text-xs font-medium bg-green-600/20 text-green-400 hover:bg-green-600/30 transition-colors"
              >
                批准
              </button>
              <button
                onClick={() => onReject(approval.id)}
                className="px-3 py-1 rounded text-xs font-medium bg-red-600/20 text-red-400 hover:bg-red-600/30 transition-colors"
              >
                拒绝
              </button>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}

export default function ApprovalsPage() {
  const { approvals, approve, reject } = useApprovals();

  const pending = approvals.filter((a) => a.status === "pending");
  const resolved = approvals.filter((a) => a.status !== "pending");

  return (
    <div className="flex-1 overflow-auto p-6">
      <div className="max-w-3xl mx-auto">
        <div className="flex items-center justify-between mb-6">
          <div>
            <h1 className="text-lg font-bold dark:text-zinc-100 light:text-zinc-900">审批</h1>
            <p className="text-xs text-zinc-500 mt-1">
              {pending.length > 0 ? `${pending.length} 个待审批` : "无待审批项"}
            </p>
          </div>
          {pending.length > 0 && (
            <div className="flex gap-2">
              <button
                onClick={() => Promise.all(pending.map((a) => approve(a.id)))}
                className="px-3 py-1.5 rounded text-xs font-medium bg-green-600/20 text-green-400 hover:bg-green-600/30 transition-colors"
              >
                全部批准
              </button>
              <button
                onClick={() => Promise.all(pending.map((a) => reject(a.id)))}
                className="px-3 py-1.5 rounded text-xs font-medium bg-red-600/20 text-red-400 hover:bg-red-600/30 transition-colors"
              >
                全部拒绝
              </button>
            </div>
          )}
        </div>

        {/* Pending */}
        {pending.length > 0 && (
          <section className="mb-8">
            <h2 className="text-xs font-semibold uppercase tracking-wider text-orange-400 mb-3">待审批</h2>
            <div className="space-y-2">
              {pending.map((a) => (
                <ApprovalCard key={a.id} approval={a} onApprove={approve} onReject={reject} />
              ))}
            </div>
          </section>
        )}

        {/* History */}
        {resolved.length > 0 && (
          <section>
            <h2 className="text-xs font-semibold uppercase tracking-wider text-zinc-500 mb-3">已处理</h2>
            <div className="space-y-2">
              {resolved.map((a) => (
                <ApprovalCard key={a.id} approval={a} onApprove={approve} onReject={reject} />
              ))}
            </div>
          </section>
        )}

        {approvals.length === 0 && (
          <div className="flex flex-col items-center justify-center py-20 text-zinc-500">
            <div className="text-3xl mb-3 opacity-30">⚡</div>
            <p className="text-sm">暂无审批记录</p>
          </div>
        )}
      </div>
    </div>
  );
}
