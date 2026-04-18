import { Suspense } from "react";
import LoginContent from "./LoginContent";

export default function LoginPage() {
  return (
    <Suspense fallback={<div className="w-full max-w-sm px-6 text-center text-zinc-500 text-sm">Loading...</div>}>
      <LoginContent />
    </Suspense>
  );
}
