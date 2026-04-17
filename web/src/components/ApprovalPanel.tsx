"use client";

import { ApprovalRequest } from "@/hooks/useApi";

interface ApprovalPanelProps {
  approvals: ApprovalRequest[];
  onApprove: (id: string) => void;
  onReject: (id: string) => void;
}

const severityColors: Record<string, string> = {
  low: "text-green-400 bg-green-400/10",
  medium: "text-yellow-400 bg-yellow-400/10",
  high: "text-red-400 bg-red-400/10",
};

export default function ApprovalPanel({
  approvals,
  onApprove,
  onReject,
}: ApprovalPanelProps) {
  const pendingApprovals = approvals.filter((a) => a.status === "pending");

  return (
    <aside className="w-72 border-l border-zinc-800 bg-zinc-900 flex flex-col">
      <div className="p-4 border-b border-zinc-800 flex items-center gap-2">
        <h2 className="text-sm font-semibold text-zinc-400">Approvals</h2>
        {pendingApprovals.length > 0 && (
          <span className="text-[10px] font-medium bg-orange-500/20 text-orange-400 px-1.5 py-0.5 rounded-full">
            {pendingApprovals.length}
          </span>
        )}
      </div>

      <div className="flex-1 overflow-y-auto p-3 space-y-3">
        {pendingApprovals.length === 0 ? (
          <p className="text-xs text-zinc-600 text-center py-8">
            No pending approvals
          </p>
        ) : (
          pendingApprovals.map((appr) => (
            <div
              key={appr.id}
              className="bg-zinc-800/50 rounded-lg p-3 border border-zinc-700/50"
            >
              <div className="flex items-center gap-2 mb-2">
                <span
                  className={`text-[10px] font-medium px-1.5 py-0.5 rounded ${severityColors[appr.severity]}`}
                >
                  {appr.severity.toUpperCase()}
                </span>
                <span className="text-[10px] text-zinc-500">
                  {appr.agent_type}
                </span>
              </div>

              <div className="mb-1.5">
                <span className="text-xs font-medium text-zinc-300">
                  {appr.tool}
                </span>
              </div>

              <p className="text-xs text-zinc-400 mb-3 leading-relaxed">
                {appr.description}
              </p>

              <div className="flex gap-2">
                <button
                  onClick={() => onApprove(appr.id)}
                  className="flex-1 text-xs font-medium py-1.5 rounded bg-green-600/20 text-green-400 hover:bg-green-600/30 transition-colors"
                >
                  Approve
                </button>
                <button
                  onClick={() => onReject(appr.id)}
                  className="flex-1 text-xs font-medium py-1.5 rounded bg-red-600/20 text-red-400 hover:bg-red-600/30 transition-colors"
                >
                  Reject
                </button>
              </div>
            </div>
          ))
        )}
      </div>
    </aside>
  );
}
