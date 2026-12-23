import type { Metadata } from "next";
import { UsLegalPage } from "@/components/us-legal-page";
import { consumerHealthDataSections, usLegalVersions } from "@/lib/us-legal";

export const metadata: Metadata = {
  title: "Consumer Health Data Privacy Policy",
  description:
    "TrackTalk consumer health data policy for Washington and Nevada residents.",
};

export default function ConsumerHealthDataPrivacyPage() {
  return (
    <UsLegalPage
      title="Consumer Health Data Privacy Policy (Washington and Nevada)"
      version={usLegalVersions.consumerHealthData}
      updated="December 23, 2026"
      intro="This is a separate policy for Washington and Nevada residents, provided under its own link apart from the Privacy Policy."
      sections={consumerHealthDataSections}
    />
  );
}
