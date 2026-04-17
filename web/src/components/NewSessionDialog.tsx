"use client";

import { useState } from "react";

interface NewSessionDialogProps {
  open: boolean;
  onClose: () => void;
  onCreate: (name: string, agentType: "claude" | "codex", workspace: string) => void;
}

export default function NewSessionDialog({
  open,
  onClose,
  onCreate,
}: NewSessionDialogProps) {
  const [name, setName] = useState("");
  const [agentType, setAgentType] = useState<"claude" | "codex">("claude");
  const [workspace, setWorkspace] = useState("");

  if (!open) return null;

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!name.trim()) return;
    onCreate(name.trim(), agentType, workspace.trim() || `~/projects/${name.trim()}`);
    setName("");
    setWorkspace("");
    setAgentType("claude");
    onClose();
  };

  return (
    <div className="fixed inset-0 bg-black/60 flex items-center justify-center z-50">
      <div className="bg-zinc-900 border border-zinc-700 rounded-xl w-[420px] shadow-2xl">
        <div className="p-5 border-b border-zinc-800">
          <h2 className="text-base font-semibold">New Session</h2>
        </div>

        <form onSubmit={handleSubmit} className="p-5 space-y-4">
          <div>
            <label className="block text-xs text-zinc-400 mb-1.5">
              Session Name
            </label>
            <input
              type="text"
              value={name}
              onChange={(e) => setName(e.target.value)}
              placeholder="my-project"
              className="w-full bg-zinc-800 border border-zinc-700 rounded-lg px-3 py-2 text-sm focus:outline-none focus:ring-1 focus:ring-blue-500 placeholder:text-zinc-600"
              autoFocus
            />
          </div>

          <div>
            <label className="block text-xs text-zinc-400 mb-1.5">
              Coding Engine
            </label>
            <div className="flex gap-2">
              <button
                type="button"
                onClick={() => setAgentType("claude")}
                className={`flex-1 py-2 rounded-lg text-sm font-medium border transition-colors ${
                  agentType === "claude"
                    ? "bg-blue-600/20 border-blue-500 text-blue-400"
                    : "bg-zinc-800 border-zinc-700 text-zinc-400 hover:border-zinc-600"
                }`}
              >
                Claude Code
              </button>
              <button
                type="button"
                onClick={() => setAgentType("codex")}
                className={`flex-1 py-2 rounded-lg text-sm font-medium border transition-colors ${
                  agentType === "codex"
                    ? "bg-green-600/20 border-green-500 text-green-400"
                    : "bg-zinc-800 border-zinc-700 text-zinc-400 hover:border-zinc-600"
                }`}
              >
                Codex
              </button>
            </div>
          </div>

          <div>
            <label className="block text-xs text-zinc-400 mb-1.5">
              Working Directory
            </label>
            <input
              type="text"
              value={workspace}
              onChange={(e) => setWorkspace(e.target.value)}
              placeholder="~/projects/my-project"
              className="w-full bg-zinc-800 border border-zinc-700 rounded-lg px-3 py-2 text-sm focus:outline-none focus:ring-1 focus:ring-blue-500 placeholder:text-zinc-600"
            />
          </div>

          <div className="flex gap-2 pt-2">
            <button
              type="button"
              onClick={onClose}
              className="flex-1 py-2 rounded-lg text-sm text-zinc-400 border border-zinc-700 hover:bg-zinc-800 transition-colors"
            >
              Cancel
            </button>
            <button
              type="submit"
              disabled={!name.trim()}
              className="flex-1 py-2 rounded-lg text-sm font-medium bg-blue-600 text-white hover:bg-blue-500 disabled:opacity-40 disabled:cursor-not-allowed transition-colors"
            >
              Create
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
