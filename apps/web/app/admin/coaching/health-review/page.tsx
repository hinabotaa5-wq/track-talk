"use client";

import { useAuth } from "@/components/auth-provider";
import { CoachingGate } from "@/components/coaching-gate";
import { HealthReviewAdmin } from "@/components/health-review";

function HealthReviewPage() {
  const { token } = useAuth();
  if (!token) return null;
  return (
    <div className="mx-auto max-w-3xl p-4">
      <HealthReviewAdmin token={token} />
    </div>
  );
}

export default function Page() {
  return (
    <CoachingGate>
      <HealthReviewPage />
    </CoachingGate>
  );
}
