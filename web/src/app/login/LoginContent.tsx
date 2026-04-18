"use client";

import { useState } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import { setAuthToken, checkAuth, clearAuthToken } from "@/hooks/useApi";

export default function LoginContent() {
  const router = useRouter();
  const searchParams = useSearchParams();
  const [token, setToken] = useState("");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);

  const next = searchParams.get("next") || "/sessions";

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!token.trim()) return;
    setLoading(true);
    setError("");
    setAuthToken(token.trim());
    const valid = await checkAuth();
    if (valid) {
      window.location.href = next;
    } else {
      clearAuthToken();
      setError("Token 无效，请检查后重试");
      setLoading(false);
    }
  };

  return (
    <div className="w-full max-w-sm px-6">
      <div className="text-center mb-8">
        <div className="inline-flex items-center justify-center w-12 h-12 rounded-xl bg-blue-600/10 border border-blue-500/20 mb-4">
          <span className="text-xl font-mono text-blue-400">&gt;_</span>
        </div>
        <h1 className="text-xl font-bold tracking-tight text-zinc-100 dark:text-zinc-100 light:text-zinc-900">
          rhcode
        </h1>
        <p className="text-sm text-zinc-500 dark:text-zinc-500 light:text-zinc-400 mt-1">
          托管式远程编程服务
        </p>
      </div>

      <form onSubmit={handleSubmit} className="space-y-4">
        <div>
          <label
            htmlFor="token"
            className="block text-xs font-medium text-zinc-400 dark:text-zinc-400 light:text-zinc-500 mb-1.5"
          >
            Auth Token
          </label>
          <input
            id="token"
            type="password"
            value={token}
            onChange={(e) => { setToken(e.target.value); setError(""); }}
            className="w-full rounded-lg border border-zinc-700 dark:border-zinc-700 light:border-zinc-300 bg-zinc-800 dark:bg-zinc-800 light:bg-white px-3 py-2.5 text-sm text-zinc-100 dark:text-zinc-100 light:text-zinc-900 placeholder-zinc-600 focus:border-blue-500 focus:outline-none focus:ring-1 focus:ring-blue-500 transition-colors"
            placeholder="输入认证 Token"
            autoFocus
          />
        </div>

        {error && (
          <div className="rounded-lg bg-red-500/10 border border-red-500/20 px-3 py-2">
            <p className="text-xs text-red-400">{error}</p>
          </div>
        )}

        <button
          type="submit"
          disabled={loading || !token.trim()}
          className="w-full rounded-lg bg-blue-600 hover:bg-blue-500 disabled:opacity-50 disabled:cursor-not-allowed px-4 py-2.5 text-sm font-medium text-white transition-colors"
        >
          {loading ? "验证中..." : "登录"}
        </button>
      </form>

      <p className="text-[11px] text-zinc-600 dark:text-zinc-600 light:text-zinc-400 mt-6 text-center">
        也可通过 URL 传递 Token: <code className="text-zinc-500 dark:text-zinc-500 light:text-zinc-400">?token=xxx</code>
      </p>
    </div>
  );
}
