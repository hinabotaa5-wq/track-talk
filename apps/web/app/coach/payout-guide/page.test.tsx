/** @vitest-environment jsdom */
import type { ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it, vi } from "vitest";
import CoachPayoutGuidePage from "./page";

vi.mock("next/link", () => ({ default: ({ href, children, className }: { href: string; children: ReactNode; className?: string }) => <a href={href} className={className}>{children}</a> }));

it("そのまま入力できる形で業種・URL・商品説明を載せる", () => {
  const html = renderToStaticMarkup(<CoachPayoutGuidePage />);
  expect(html).toContain("コピーして使ってください");
  expect(html).not.toContain("考えずに");
  expect(html).toContain("個人事業主");
  expect(html).toContain("教育 ＞ その他の教育サービス");
  expect(html).toContain("https://track-talk.netlify.app");
  expect(html).toContain("陸上競技のフォーム添削や競技に関する悩みを相談できるサービスです。");
  expect(html).not.toContain("相談できるスタンダードです");
  expect(html.split("陸上競技のフォーム添削や競技に関する悩みを相談できるサービスです。")).toHaveLength(3);
});

it("完了確認と真っ白時の対処・単体URLでの案内を含む", () => {
  const html = renderToStaticMarkup(<CoachPayoutGuidePage />);
  expect(html).toContain("登録済み");
  expect(html).toContain("戻った後に画面が真っ白になったら");
  expect(html).toContain("コーチ画面が真っ白");
  expect(html).toContain("少し待ってください");
  expect(html).toContain("再読み込みしても「未登録」");
  expect(html).not.toContain("フィードや大会の画面が真っ白");
  expect(html).not.toContain("アプリを完全に閉じて");
  expect(html).not.toContain("開き直しても「未登録」");
  expect(html).toContain('href="/coach"');
  expect(html).toContain('href="/contact"');
  expect(html).not.toMatch(/TODO|要確認|未確定/);
});
