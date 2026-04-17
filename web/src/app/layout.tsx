import type { Metadata } from "next";
import "./globals.css";

export const metadata: Metadata = {
  title: "rhcode — Remote Hosted Coding",
  description: "托管式远程编程服务",
};

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="zh-CN">
      <body className="bg-zinc-950 text-zinc-100">{children}</body>
    </html>
  );
}
