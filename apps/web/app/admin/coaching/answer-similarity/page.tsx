"use client";

import { useAuth } from "@/components/auth-provider";
import { CoachingGate } from "@/components/coaching-gate";
import { AnswerSimilarityList } from "./similarities";

function AnswerSimilarityPage() {
  const { token } = useAuth();
  if (!token) return null;
  return (
    <div className="mx-auto max-w-3xl p-4">
      <AnswerSimilarityList token={token} />
    </div>
  );
}

export default function Page() {
  return (
    <CoachingGate>
      <AnswerSimilarityPage />
    </CoachingGate>
  );
}
