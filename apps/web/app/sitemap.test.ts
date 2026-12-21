import { afterEach, beforeEach, expect, it, vi } from "vitest";

const apiFetch = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api", () => ({ apiFetch }));

beforeEach(() => {
  vi.resetModules();
  vi.stubEnv("NEXT_PUBLIC_SITE_URL", "https://track-talk.netlify.app");
  vi.stubEnv("NEXT_PUBLIC_INJURY_ENABLED", "0");
  vi.stubEnv("NEXT_PUBLIC_COMMUNITY_ENABLED", "0");
  apiFetch.mockReset();
});
afterEach(() => vi.unstubAllEnvs());

it("API が落ちても静的ページ（特商法・coaching 含む）に見直し日を返す（#1710 T9）", async () => {
  apiFetch.mockRejectedValue(new Error("offline"));
  const { default: sitemap, revalidate } = await import("./sitemap");
  const entries = await sitemap();
  expect(revalidate).toBe(3600);
  expect(entries.length).toBeGreaterThan(6);
  for (const path of ["", "/en", "/en/coaching", "/coaching", "/legal/commerce", "/terms", "/privacy", "/guidelines", "/legal/us-terms", "/legal/us-privacy", "/legal/consumer-health-data-privacy", "/legal/coach-addendum"]) {
    expect(entries).toContainEqual({ url: `https://track-talk.netlify.app${path}`, lastModified: "2026-12-17" });
  }
  expect(entries.every((entry) => entry.lastModified === "2026-12-17")).toBe(true);
  // コミュニティ閉鎖中は投稿の一覧を読みに行かない（本体 #2207）。
  expect(apiFetch).not.toHaveBeenCalled();
});

it("コミュニティ開放中に API が落ちても静的ページを返す（#1710 T9）", async () => {
  vi.stubEnv("NEXT_PUBLIC_COMMUNITY_ENABLED", "1");
  apiFetch.mockRejectedValue(new Error("offline"));
  const { default: sitemap } = await import("./sitemap");
  const entries = await sitemap();
  expect(entries).toContainEqual({ url: "https://track-talk.netlify.app/coaching", lastModified: "2026-12-17" });
  expect(apiFetch).toHaveBeenCalledTimes(4);
});

it("コミュニティ閉鎖中は投稿を載せない（本体 #2207）", async () => {
  apiFetch.mockResolvedValue({ posts: [{ id: "old-post", kind: "video", updated_at: "2026-11-10T00:00:00Z" }] });
  const { default: sitemap } = await import("./sitemap");
  const entries = await sitemap();
  expect(entries.some((entry) => entry.url.includes("/posts/"))).toBe(false);
  expect(apiFetch).not.toHaveBeenCalled();
});

it("コミュニティ開放中は投稿の updated_at を維持し、ケガ投稿は載せない（#1710 T9）", async () => {
  vi.stubEnv("NEXT_PUBLIC_COMMUNITY_ENABLED", "1");
  const updatedAt = "2026-12-10T12:34:56Z";
  apiFetch.mockImplementation(async (path: string) => ({
    posts: path.includes("page=1&") ? [
      { id: "public-post", kind: "practice", updated_at: updatedAt },
      { id: "injury-post", kind: "injury", updated_at: updatedAt },
    ] : [],
  }));
  const { default: sitemap } = await import("./sitemap");
  const entries = await sitemap();
  expect(entries.filter((entry) => entry.url.includes("/posts/"))).toEqual([
    { url: "https://track-talk.netlify.app/posts/public-post", lastModified: updatedAt },
  ]);
  for (const entry of entries.filter((entry) => !entry.url.includes("/posts/"))) {
    expect(entry.lastModified).toBe("2026-12-17");
  }
});

it("コミュニティ閉鎖中は都道府県ページを載せず、開放中は載せる（#1962）", async () => {
  apiFetch.mockRejectedValue(new Error("offline"));
  const { default: sitemap } = await import("./sitemap");
  const closed = await sitemap();
  expect(closed.some((entry) => entry.url.includes("/prefectures/"))).toBe(false);

  vi.resetModules();
  vi.stubEnv("NEXT_PUBLIC_COMMUNITY_ENABLED", "1");
  const { default: openSitemap } = await import("./sitemap");
  const open = await openSitemap();
  expect(open.some((entry) => entry.url.includes("/prefectures/"))).toBe(true);
});
