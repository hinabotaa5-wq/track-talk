"use client";

import { useAuth } from "@/components/auth-provider";
import { AdminOps } from "@/components/admin-ops";
import { CoachingGate } from "@/components/coaching-gate";

function OpsPage() {
  const { token } = useAuth();
  if (!token) return null;
  return (
    <div className="mx-auto max-w-3xl p-4">
      <AdminOps token={token} />
    </div>
  );
}

export default function Page() {
  return (
    <CoachingGate>
      <OpsPage />
    </CoachingGate>
  );
}
