import { redirect } from "next/navigation";
import { injuryEnabled } from "@/lib/features";

export default function InjuryLayout({ children }: { children: React.ReactNode }) {
  if (!injuryEnabled) redirect("/coaching");
  return children;
}
