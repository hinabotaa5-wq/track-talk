import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import NewReviewRequestLayout from "../coaching/new/layout";
import CoachingPage from "../coaching/page";

// コーチ一覧の公開は、コーチングの開放（NEXT_PUBLIC_COACHING_ENABLED）とは別のフラグで切り替える。
const flags = { coaching: false, list: false };
vi.mock("@/lib/features", async (original) => ({
  ...await original<typeof import("@/lib/features")>(),
  get coachingEnabled() { return flags.coaching; },
  get coachingCoachListEnabled() { return flags.list; },
}));
vi.mock("next/link", () => ({ default: ({ href, children }: { href: string; children: ReactNode }) => <a href={href}>{children}</a> }));
vi.mock("@/components/coach-invite-link", () => ({ CoachInviteLink: () => <a href="/coach">招待コードを入力する</a> }));

beforeEach(() => {
  flags.coaching = false;
  flags.list = false;
});

const page = <p>中身</p>;
const preparing = "ただいま準備中です";
const startNotice = "11/14(土)に開始します！";

afterEach(() => vi.unstubAllEnvs());

// 開始の告知は日付で自動に出さず、環境変数で文言ごと差し替える。既定（未設定）は出さない（本体 #569）。
it("告知の環境変数が空の間は、どの画面にも開始の告知を出さない", async () => {
  vi.stubEnv("NEXT_PUBLIC_VIDEO_REVIEW_NOTICE", "");
  for (const html of [renderToStaticMarkup(await CoachingPage()), renderToStaticMarkup(<NewReviewRequestLayout>{page}</NewReviewRequestLayout>)]) {
    expect(html).not.toContain(startNotice);
    expect(html).not.toContain("開始予定");
  }
});

it("告知の環境変数に文言を入れると、その文言を2画面に出す", async () => {
  vi.stubEnv("NEXT_PUBLIC_VIDEO_REVIEW_NOTICE", startNotice);
  expect(renderToStaticMarkup(await CoachingPage())).toContain(startNotice);
  expect(renderToStaticMarkup(<NewReviewRequestLayout>{page}</NewReviewRequestLayout>)).toContain(startNotice);
});

it("告知を出していても、コーチングが開いていれば申込みはそのまま開く", () => {
  vi.stubEnv("NEXT_PUBLIC_VIDEO_REVIEW_NOTICE", startNotice);
  flags.coaching = true;
  expect(renderToStaticMarkup(<NewReviewRequestLayout>{page}</NewReviewRequestLayout>)).toBe("<p>中身</p>");
});

it.each([false, true])("コーチングを閉じている間は、一覧のフラグ（%s）によらず申込みは準備中（現行どおり）", (list) => {
  flags.list = list;
  const html = renderToStaticMarkup(<NewReviewRequestLayout>{page}</NewReviewRequestLayout>);
  expect(html).toContain(preparing);
  expect(html).not.toContain("中身");
});

it.each([false, true])("コーチングを開けると、一覧のフラグ（%s）によらず申込みを開く", (list) => {
  flags.coaching = true;
  flags.list = list;
  expect(renderToStaticMarkup(<NewReviewRequestLayout>{page}</NewReviewRequestLayout>)).toBe("<p>中身</p>");
});
