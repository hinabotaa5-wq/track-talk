/** @vitest-environment jsdom */
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import { PrivacyPolicy } from "@/components/privacy-policy";
import TermsPage from "@/app/terms/page";
import CommercePage from "@/app/legal/commerce/page";
import CoachPrivacyPage from "@/app/legal/coach-privacy/page";
import { GuideView } from "@/app/guide/page-view";
import { GuidelinesView } from "@/app/guidelines/page-view";
import { CoachAboutView } from "@/app/coach/about/page-view";
vi.mock("next/link", () => ({ default: ({ href, children, className }: { href: string; children: ReactNode; className?: string }) => <a href={href} className={className}>{children}</a> }));
vi.mock("next/navigation", () => ({ useRouter: () => ({ push: vi.fn(), replace: vi.fn() }), usePathname: () => "/", useSearchParams: () => new URLSearchParams() }));

// 本体 #719：規約類の小さな表記の不整合（当社・SNS欄・ひとこと・追加相談の旧称）。

function article(html: string, n: number): string {
  const start = html.indexOf(`第${n}条（`);
  const end = html.indexOf(`第${n + 1}条（`);
  expect(start).toBeGreaterThan(-1);
  return html.slice(start, end === -1 ? undefined : end);
}

it("運営者は個人なので、利用規約・特商法・プライバシーポリシーに「当社」を使わない", () => {
  for (const html of [renderToStaticMarkup(<TermsPage />), renderToStaticMarkup(<CommercePage />), renderToStaticMarkup(<PrivacyPolicy />)]) {
    expect(html).not.toContain("当社");
  }
  const terms = article(renderToStaticMarkup(<TermsPage />), 6);
  expect(terms).toContain("運営者またはコーチの責めに帰すべき事由");
  expect(terms).toContain("または運営者の都合により提供が著しく遅れた場合");
});

it("SNS欄は、アカウント名またはURLを1〜3件（各300文字以内）と、規約類で同じ書き方にする", () => {
  const terms = article(renderToStaticMarkup(<TermsPage />), 5);
  expect(terms).toContain("SNSのアカウント名またはSNS・所属チームのホームページのURLが必要です。SNS・ホームページ欄は1件以上、最大3件（各300文字以内）です。");
  expect(terms).not.toContain("URLは1件以上");
  expect(article(renderToStaticMarkup(<PrivacyPolicy />), 2)).toContain("SNSのアカウント名またはSNS・所属チームのホームページのURL（1〜3件、各300文字以内、必須）");
  // 利用ガイドとコーチ機能についてには、自力応募の入力項目を書かない（本体 #1202 でコーチ登録は招待コードだけ。プロフィールは運営が用意する）。
  for (const html of [renderToStaticMarkup(<GuideView />), renderToStaticMarkup(<CoachAboutView />)]) {
    expect(html).not.toContain("SNSのアカウント名またはSNS・所属チームのホームページのURL");
  }
  expect(renderToStaticMarkup(<GuidelinesView />)).toContain("コーチの登録は招待制です。プロフィールは運営が用意します。名前、担当種目、記録、成績や指導経験、顔写真、SNSの内容が事実と違うときは、運営に知らせてください。登録後は、コーチ画面から自分で直すこともできます。");
  expect(renderToStaticMarkup(<CoachPrivacyPage />)).toContain("1 to 3 entries for your social media account names or the URLs of your social media or team website (up to 300 characters each)");
});

it("コーチ紹介に表示する「ひとこと」を、利用規約第5条と英語の Coach Privacy にも載せる", () => {
  expect(article(renderToStaticMarkup(<TermsPage />), 5)).toContain("名前・担当種目・記録・成績や指導経験・顔写真・SNS・ホームページ欄の内容・ひとこと・見本動画（");
  expect(article(renderToStaticMarkup(<PrivacyPolicy />), 6)).toContain("ひとこと");
  expect(renderToStaticMarkup(<CoachPrivacyPage />)).toContain("and your profile comment (the short message to athletes).");
});

it("販売を終了した各種の追加質問・相談を文面で区別する", () => {
  const terms = renderToStaticMarkup(<TermsPage />);
  expect(article(terms, 6)).toContain("販売を終了した旧商品の「追加相談」を、その販売の終了前に購入していた場合は、購入時の条件のとおり扱います（旧商品の「追加相談」は、この項の追加質問とは別の商品です）。");
  const art8 = article(terms, 8);
  expect(art8).toContain("1ヶ月プラン（7の2に定めるもの）以外の継続プランについてコーチが料金を設定した場合の追加相談（以下この条で「継続プランの追加相談」といい、第6条のスタンダードの追加質問とは別のものです。");
  // 1ヶ月プランには追加相談がない（本体 #719 運営者決定 2026-11-15）。
  expect(art8).toContain("1ヶ月プランには追加相談はありません。期間中の動画への返答や相談は、プランの料金に含まれます。");
  expect(art8).not.toContain("継続プランの契約に付随する追加相談");
  expect(art8).toContain("継続プランの追加相談の料金はコーチが決め");
  expect(art8).toContain("継続プランの追加相談も販売を終了しました。");
  const art3 = article(renderToStaticMarkup(<PrivacyPolicy />), 3);
  expect(art3).toContain("スタンダードの追加質問とその旧商品「追加相談」は、継続プランの追加相談とは別です。");
  expect(art3).toContain("追加相談は相談終了（契約に紐づく場合は遅い方）を起算点とします");
  expect(art3).not.toContain("フォーム添削とその追加相談");
});

// 本体 #1007 B6：継続プランは休眠。利用ガイド・ガイドライン・コーチ機能について・利用規約第2条に「継続プランは準備中です」式の提示を出さない。
it("利用ガイド・ガイドライン・コーチ機能について・利用規約第2条に、継続プランを準備中と示す提示文が無い", () => {
  const guide = renderToStaticMarkup(<GuideView />);
  const guidelines = renderToStaticMarkup(<GuidelinesView />);
  const about = renderToStaticMarkup(<CoachAboutView />);
  const terms2 = article(renderToStaticMarkup(<TermsPage />), 2);
  for (const html of [guide, guidelines, about, terms2]) {
    expect(html).not.toMatch(/継続プラン[^。]*準備中/);
    expect(html).not.toContain("1回プラン");
  }
  expect(guide).toContain("スタンダードは開始していて、コーチを選んで申し込めます。プレミアムは、プレミアム価格を設定しているコーチがいる場合に、そのコーチへ申し込めます（合計5本までの動画をテーマ別グループに分けて送り、グループごとの回答と全体のまとめが返ってきます）。チケットの販売は終了しました。");
  expect(guidelines).toContain("スタンダードは開始していて、申込みができます。チケットの販売は終了しました。");
  // 直接取引禁止の範囲は狭めない（「継続プランと同じ内容の指導」は残す）。
  expect(guidelines).toContain("スタンダードや継続プランと同じ内容の指導を、TrackTalkを通さずに直接取引しないでください。");
  expect(about).toContain("コーチの登録は招待制です。運営から招待コードを受け取った方のみ登録できます。");
  expect(terms2).toContain("本サービスでは、スタンダード（フォーム添削や競技に関する悩み）を提供しています。プレミアム（テーマ別に分けた複数の動画への、グループごとの回答と全体のまとめ）は、プレミアム価格を設定しているコーチがいる場合に、そのコーチへ申し込めます。");
});
