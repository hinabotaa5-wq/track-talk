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
      updated="December 23, 2026"
      intro="These terms apply to customers who declare residence in the United States. Purchases are currently not accepted from residents of Washington, Connecticut, Nevada, Alaska and Colorado. Please read them together with the Privacy Policy (United States). The liability-limit revision (section 12, together with the advice provision added to section 2 and the severability clause in section 14) and the age-condition revision for coaches residing outside Japan (section 3) take effect on January 18, 2027 (Japan time); see the transitional provision in section 15. For Washington and Nevada residents, the Consumer Health Data Privacy Policy is linked separately below; sales to residents of these states are currently suspended, and that policy is kept available for disclosure under applicable law."
      sections={usTermsSections}
    />
  );
}
