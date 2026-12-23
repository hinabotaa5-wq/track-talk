/** @vitest-environment jsdom */
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import ForCoachesPage, { metadata } from "./page";
vi.mock("next/link", () => ({ default: ({ href, children, className }: { href: string; children: ReactNode; className?: string }) => <a href={href} className={className}>{children}</a> }));

it("海外コーチ向けの英語の紹介ページ：確定原稿の金額・条件を示し、Coach Terms とコーチ向けプライバシー通知へリンクする", () => {
  const html = renderToStaticMarkup(<ForCoachesPage />);
  const text = html.replace(/<[^>]*>/g, "").replace(/&#x27;|&apos;/g, "'");
  expect(html).toContain('lang="en"');
  expect(text).toContain("Coach Japanese sprinters online — video reviews and premium assessments");
  // 価格申請制（#1126 運営者決定 2026-12-01）：料金はコーチが決め、開始前に確定する。固定額（$65／$50、$127／$100）と「starting figures」の但し書きは出さない。
  // 報酬率（#2316 X-02、2026-12-23 運営者決定）：スタンダードは価格の70%、プレミアムは work order の率。
  expect(text).toContain("You set your own price for each review — there is no standard price. Your fee for a single review is 70% of that price. We confirm your price with you before you start.");
  expect(text).toContain("For premium packages too, you set your own price. Your fee for a premium package is the rate stated in the work order for that package, which we confirm with you before you start taking premium packages.");
  for (const old of ["$65", "$127", "$50", "$100", "you receive $", "starting figures"]) expect(text).not.toContain(old);
  // プレミアムは合計5本・動画ごとの記入＋動画ごと回答（#2285）。
  expect(text).toContain("in two formats — a single video review, or a premium assessment covering five videos in total.");
  expect(text).toContain("2. Premium package (the deeper option)");
  expect(text).toContain("The athlete sends up to five videos in total at once, with a note on what they want you to look at for each video (practice videos alone are fine).");
  expect(text).toContain("You watch all of them and write a separate response for each video.");
  expect(text).not.toContain("up to 10");
  // 月額パッケージの旧文言は残さない（C1）。
  for (const old of ["$380", "¥60,000", "$300", "20 videos", "one-month", "monthly packages", "36 hours", "revise it each week", "across a full month"]) expect(text).not.toContain(old);
  expect(text).not.toContain("no set cap");
  expect(text).not.toContain("28 videos");
  // 旧フォローアップ $12 は出さない。
  expect(text).not.toMatch(/\$12/);
  // 海外の単発には有料フォローアップを付けない（#718 運営者決定 2026-11-14）。Coach Terms 第1条・第2条と一致させる。
  expect(text).toContain("A single review has no paid follow-up add-on; an athlete who wants a deeper look across several videos books the premium package.");
  expect(text.indexOf("1. Single video review (the entry point)")).toBeLessThan(text.indexOf("2. Premium package (the deeper option)"));
  expect(text).not.toContain("is available as an add-on");
  expect(text).toContain("no later than the earlier of the 15th of the month following completion and 30 days after you submit your response");
  expect(text).not.toContain("month-end close");
  expect(text).not.toContain("around the 7th");
  // 固定の2料金は価格申請制にないので「Both fees are set in US dollars」の文は出さない（#1126 補足 7307663585）。
  expect(text).not.toContain("Both fees are set in US dollars");
  expect(text).not.toContain("The package fee is set in yen");
  expect(text).toContain("There is no minimum payout and no carry-over — everything you earn is paid by its deadline, and we cover the Wise transfer fees.");
  // 現行前提（本体 #1840）: 成人中心・開業済み・直接連絡は TrackTalk 外では不可（確認質問は依頼フロー内）。
  expect(text).toContain("adult sprinters and serious amateurs");
  expect(text).toContain("TrackTalk is live and taking paid requests.");
  expect(text).toContain("Athletes never contact you outside TrackTalk");
  for (const old of ["high school", "Paid pilot", "paid pilot", "full service opens", "never contact you directly", "up to 6 videos"]) expect(text).not.toContain(old);
  expect(text).not.toContain("not started");
  expect(text).not.toMatch(/November|December/i);
  expect(html).toContain('href="/legal/coach-terms"');
  expect(html).toContain('href="/legal/coach-privacy"');
  expect(html).toContain('href="mailto:tracktalk.office@gmail.com"');
  expect(text).toContain("— TrackTalk (operated by Hinata, Japan)");
  // 英語固定のページ（日本語の文は出さない）。
  expect(text).not.toMatch(/[ぁ-んァ-ン一-龯]/);
  expect(metadata.robots).toEqual({ index: false });
});
