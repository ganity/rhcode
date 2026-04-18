import SessionDetailClient from "./SessionDetailClient";

export function generateStaticParams() {
  return [{ id: "_placeholder" }];
}

export default function SessionDetailPage() {
  return <SessionDetailClient />;
}
