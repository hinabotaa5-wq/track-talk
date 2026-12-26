import { metadata } from "./coaching/page";

// Keep the feed closed while / redirects to /coaching (#1008).
export { default } from "./coaching/page";
export const dynamic = "force-dynamic";

export async function generateMetadata({ searchParams }: { searchParams: Promise<{ q?: string }> }) {
  return (await searchParams).q?.trim() ? { ...metadata, robots: { index: false, follow: true } } : metadata;
}
