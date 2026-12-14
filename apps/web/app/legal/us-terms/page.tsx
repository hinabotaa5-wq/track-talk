import type { Metadata } from "next";
import { UsLegalPage } from "@/components/us-legal-page";
import { usLegalVersions, usTermsSections } from "@/lib/us-legal";

export const metadata: Metadata = {
  title: "Terms of Service (United States)",
  description: "TrackTalk terms for customers residing in the United States.",
};

export default function UsTermsPage() {
  return (
    <UsLegalPage
      title="Terms of Service (United States)"
      version={usLegalVersions.terms}
      intro="These terms apply to customers who declare residence in the United States. Purchases are currently not accepted from residents of Washington, Connecticut, Nevada, Alaska and Colorado. Please read them together with the Privacy Policy (United States) and, for Washington and Nevada residents, the Consumer Health Data Privacy Policy linked separately below."
      sections={usTermsSections}
    />
  );
}
