import type { Metadata } from "next";
import { UsLegalPage } from "@/components/us-legal-page";
import { coachAddendumSections, usLegalVersions } from "@/lib/us-legal";

export const metadata: Metadata = {
  title: "Coach Contract Addendum (United States orders)",
  description: "Additional coach terms for orders from US customers.",
};

export default function CoachAddendumPage() {
  return (
    <UsLegalPage
      title="Coach Contract Addendum (United States orders)"
      version={usLegalVersions.coachAddendum}
      intro="This addendum supplements the Terms of Engagement for Overseas Coaches for orders from customers residing in the United States."
      sections={coachAddendumSections}
    />
  );
}
