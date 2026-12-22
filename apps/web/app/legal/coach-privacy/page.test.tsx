/** @vitest-environment jsdom */
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import { showsBackButton } from "@/components/bottom-nav";
import { PrivacyPolicy } from "@/components/privacy-policy";
import CoachPrivacyPage from "./page";
vi.mock("next/link", () => ({ default: ({ href, children, className }: { href: string; children: ReactNode; className?: string }) => <a href={href} className={className}>{children}</a> }));

it("海外コーチ向けの英語の通知：Wise と翻訳の委託、学習に使わないことと運営者の改善利用を別の文で書く", () => {
  const html = renderToStaticMarkup(<CoachPrivacyPage />);
  expect(html).toContain('lang="en"');
  expect(html).toContain("Privacy Notice for Overseas Coaches");
  expect(html).toContain("Wise Payments Japan (Japan): sending your fees.");
  expect(html).toContain("OpenAI does not use content sent through its API to train its models unless we opt in, and we have not opted in.");
  expect(html).toContain("up to 30 days to monitor for abuse, and longer where required by law");
  expect(html).not.toContain("seven years");
  expect(html).toContain("may contain health information");
  expect(html).toContain("do not guarantee that health information is fully blocked");
  expect(html).toContain("we never use information about injuries or physical condition");
  expect(html).toContain("do not collect conversations automatically");
  expect(html).toContain('href="/legal/us-privacy"');
  expect(html).toContain("This English notice is the official version for overseas coaches");
  expect(html).not.toMatch(/[ぁ-んァ-ン一-龯]/);
  expect(showsBackButton("/legal/coach-privacy")).toBe(true);
});

it("プライバシーポリシー：翻訳と Wise を委託先に加え、改善利用は個人を特定できない形・要配慮情報なし・手動で、英語の通知へリンクする", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(html).toContain("<li>OpenAI は、API で送られた内容を、運営者が明示的に許可しない限り AI の学習に使いません。運営者は許可していません。応答を OpenAI に保存させない設定で送ります。OpenAI は、不正利用の監視のため、受け取った内容と生成した内容を最長30日間保持することがあり、法令等で必要な場合はそれより長く保持することがあります。</li>");
  expect(html).toContain("個人を特定できない形にして、翻訳の用語集と指示文の改善に使います");
  expect(html).toContain("ケガや体調についての情報は使いません");
  expect(html).toContain("やりとりを自動で集めることはしません");
  expect(html).toContain("Wise Payments Japan（日本）: 海外コーチへの委託費の送金");
  expect(html).toContain("言語の異なるコーチとのやりとりの翻訳（第3条）。OpenAI は、API で送られた内容を");
  expect(html).toContain('href="/legal/coach-privacy"');
});

it("プライバシーポリシー：スタンダードは提供中、継続プランは提供していない、海外コーチとのやりとりは未開始と読め、Stripe に開始前の断りがない", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  // 本体 #1007 C5-2：冒頭の現況文。継続プランは休眠（提供していない）。
  expect(html).toContain("オンラインコーチングのうち、スタンダード（単発）は提供しています。プレミアムは、プレミアム価格を設定しているコーチがいる場合に、そのコーチへ申し込めます。継続プランは提供していません。言語の異なるコーチとのやりとりの翻訳と、海外コーチへの委託費の送金は、始めています。");
  expect(html).not.toContain("継続プランは準備中です");
  expect(html).not.toContain("準備中のオンラインコーチング");
  expect(html).not.toContain("購入は受け付けていません");
  expect(html).toContain("Stripe（米国。米国ほか）: オンラインコーチングの支払いの処理と、コーチへの報酬の送金</li>");
});

it("第3条の送金の一般記述は国内Stripe・海外Wiseに分かれて表示される（#765 / #29）", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(html).toContain("国内コーチには Stripe、海外コーチには Wise（後述の海外コーチの項のとおり）を使います");
  expect(html).not.toContain("コーチへの報酬の送金も Stripe を使います");
});

it("第3条のダウンロードの一般記述に海外コーチの例外が表示される（#765 / #12）", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(html).toContain("契約終了後も選手・コーチが対象の文章とメニューを履歴で閲覧し、ダウンロードできます。");
  expect(html).toContain("ただし、海外コーチについては、海外コーチ利用規約（Terms of Engagement for Overseas Coaches）の定め（アプリの外へのダウンロード・複写・保存の禁止）が優先し、アプリ外へのダウンロードや保存はできません。");
});

it("身元情報の取得・提供記録・非公開・保持期間を日英両方に書く（#1593）", () => {
  const en = renderToStaticMarkup(<CoachPrivacyPage />);
  expect(en).toContain("your legal name and address");
  expect(en).toContain("Article 29");
  expect(en).toContain("not made public");
  expect(en).toContain("post office box alone is not accepted");
  expect(en).toContain("kept for five years");
  expect(en).toContain("deleted three years after that consent");
  const ja = renderToStaticMarkup(<PrivacyPolicy />);
  expect(ja).toContain("コーチの身元情報");
  expect(ja).toContain("提供記録");
  expect(ja).toContain("私書箱単独は受け付けません");
  expect(ja).toContain("提供記録の保存期間が終わるまでは保持する場合があります");
  expect(ja).toContain("提供が行われなかった同意の記録は、同意から3年で削除します");
});
