"use client";

import { useState } from "react";
import { setAuthToken, checkAuth } from "@/hooks/useApi";

interface LoginPageProps {
  onAuth: () => void;
}

export default function LoginPage({ onAuth }: LoginPageProps) {
  const [token, setToken] = useState("");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError("");
    setLoading(true);

    if (!token.trim()) {
      setError("Please enter the auth token");
      setLoading(false);
      return;
    }

    setAuthToken(token.trim());

    const valid = await checkAuth();
    if (valid) {
      onAuth();
    } else {
      clearAuthTokenLocal();
      setError("Invalid token. Please check and try again.");
    }
    setLoading(false);
  };

  return (
    <div className="min-h-screen flex items-center justify-center bg-zinc-950">
      <div className="w-full max-w-sm px-6">
        <div className="text-center mb-8">
          <h1 className="text-2xl font-bold tracking-tight text-zinc-100">
            rhcode
          </h1>
          <p className="text-sm text-zinc-500 mt-2">
            Remote Hosted Coding
          </p>
        </div>

        <form onSubmit={handleSubmit} className="space-y-4">
          <div>
            <label
              htmlFor="token"
              className="block text-sm font-medium text-zinc-400 mb-1.5"
            >
              Auth Token
            </label>
            <input
              id="token"
              type="password"
              value={token}
              onChange={(e) => setToken(e.target.value)}
              placeholder="Enter your auth token"
              autoFocus
              className="w-full rounded-lg border border-zinc-700 bg-zinc-900 px-3 py-2 text-sm text-zinc-100 placeholder-zinc-600 focus:border-blue-500 focus:outline-none focus:ring-1 focus:ring-blue-500"
            />
          </div>

          {error && (
            <p className="text-sm text-red-400">{error}</p>
          )}

          <button
            type="submit"
            disabled={loading}
            className="w-full rounded-lg bg-blue-600 px-4 py-2 text-sm font-medium text-white hover:bg-blue-500 disabled:opacity-50 disabled:cursor-not-allowed transition-colors"
          >
            {loading ? "Connecting..." : "Connect"}
          </button>
        </form>

        <p className="text-xs text-zinc-600 mt-6 text-center">
          Token can also be provided via URL: <code className="text-zinc-500">?token=xxx</code>
        </p>
      </div>
    </div>
  );
}

function clearAuthTokenLocal() {
  if (typeof window !== "undefined") {
    localStorage.removeItem("rhcode_token");
  }
}
