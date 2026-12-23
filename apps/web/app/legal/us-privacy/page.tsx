import type { Metadata } from "next";
import { UsLegalPage } from "@/components/us-legal-page";
import { usLegalVersions, usPrivacySections } from "@/lib/us-legal";

export const metadata: Metadata = {
  title: "Privacy Policy (United States)",
  description: "How TrackTalk handles personal information of US residents.",
};

export default function UsPrivacyPage() {
  return (
    <UsLegalPage
      title="Privacy Policy (United States)"
      version={usLegalVersions.privacy}
      updated="December 24, 2026"
      intro="This policy applies to customers who declare residence in the United States. Sales to residents of Washington, Connecticut, Nevada, Alaska and Colorado are currently suspended. The Consumer Health Data Privacy Policy for Washington and Nevada residents is a separate document, linked separately below; it is kept available for disclosure under applicable law while sales to residents of these states are suspended."
      sections={usPrivacySections}
    />
  );
}
