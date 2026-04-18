"use client";

import { useEffect, useState } from "react";
import { getAuthToken, checkAuth } from "@/hooks/useApi";

export default function HomePage() {
  const [checking, setChecking] = useState(true);

  useEffect(() => {
    const timer = setTimeout(() => {
      // If auth check takes too long, force redirect to login
      window.location.href = "/login";
    }, 5000);

    (async () => {
      try {
        const token = getAuthToken();
        if (!token) {
          clearTimeout(timer);
          window.location.href = "/login";
          return;
        }
        const valid = await checkAuth();
        clearTimeout(timer);
        if (valid) {
          window.location.href = "/sessions";
        } else {
          window.location.href = "/login";
        }
      } catch {
        clearTimeout(timer);
        window.location.href = "/login";
      } finally {
        setChecking(false);
      }
    })();
  }, []);

  return (
    <div className="flex-1 flex items-center justify-center text-zinc-500 text-sm">
      Connecting...
    </div>
  );
}
