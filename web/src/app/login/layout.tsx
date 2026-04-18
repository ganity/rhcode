export default function LoginLayout({ children }: { children: React.ReactNode }) {
  return (
    <div className="min-h-screen flex items-center justify-center bg-zinc-950 dark:bg-zinc-950 light:bg-white">
      {children}
    </div>
  );
}
