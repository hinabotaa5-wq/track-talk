import Link from "next/link";
import type { LegalSection } from "@/lib/us-legal";

// Shared renderer for the US English legal documents (US-05 #1699).
export function UsLegalPage({
  title,
  version,
  intro,
  updated,
  sections,
}: {
  title: string;
  version: string;
  intro: string;
  updated?: string;
  sections: LegalSection[];
}) {
  return (
    <div lang="en" className="mx-auto max-w-2xl space-y-6">
      <div className="space-y-2">
        <h1 className="text-2xl font-bold">{title}</h1>
        <p className="text-sm leading-7 text-slate-300">{intro}</p>
        <p className="text-xs text-slate-300">Version: {version}</p>
        {updated ? <p className="text-xs text-slate-300">Last updated: {updated}</p> : null}
      </div>
      {sections.map((section) => (
        <section key={section.title} className="space-y-2">
          <h2 className="text-base font-semibold">{section.title}</h2>
          <div className="space-y-2 text-sm leading-7 text-slate-300">
            {section.body.map((paragraph) => (
              <p key={paragraph.slice(0, 40)}>{paragraph}</p>
            ))}
          </div>
        </section>
      ))}
      <nav className="space-y-1 text-sm">
        <p>
          <Link href="/legal/us-terms" className="text-blue-300 underline">
            Terms of Service (United States)
          </Link>
        </p>
        <p>
          <Link href="/legal/us-privacy" className="text-blue-300 underline">
            Privacy Policy (United States)
          </Link>
        </p>
        <p>
          <Link
            href="/legal/consumer-health-data-privacy"
            className="text-blue-300 underline"
          >
            Consumer Health Data Privacy Policy (Washington and Nevada)
          </Link>
        </p>
        <p>
          <Link href="/legal/coach-addendum" className="text-blue-300 underline">
            Coach Contract Addendum (United States orders)
          </Link>
        </p>
        <p>
          <Link href="/legal/coach-terms" className="text-blue-300 underline">
            Terms of Engagement for Overseas Coaches
          </Link>
        </p>
      </nav>
    </div>
  );
}
