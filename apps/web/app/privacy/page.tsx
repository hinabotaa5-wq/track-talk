export const dynamic = "force-dynamic";

import type { Metadata } from "next";
import { PrivacyPolicy } from "@/components/privacy-policy";
import { JapaneseLegalGate } from "@/components/japanese-legal-gate";

export const metadata: Metadata = {
  title: "プライバシーポリシー",
  description: "TrackTalk のプライバシーポリシー",
};

export default function PrivacyPage() {
  return (
    <JapaneseLegalGate>
      <PrivacyPolicy />
    </JapaneseLegalGate>
  );
}
