import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { documentConsentVersions } from "@/lib/document-consent";
import { PrivacyPolicy } from "./privacy-policy";

it("コーチページで共用する見本と注文の保持・削除条件を開示する", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(html).toContain("やりとりの終了から30日間保管し、その後削除します");
  expect(html).toContain("注文から外した後も掲載用ファイルを保管し、発行済みURLで再生できる場合があります");
  expect(html).toContain("コーチがその動画の削除を求めた場合は、掲載を止めてファイルを削除します");
  expect(html).toContain("掲載をやめて他に使われていないファイルは削除します");
  expect(html).toContain("コーチが退会した後に回答に使われている動画は、その注文の期限（既存の期限が定められている注文はその期限）に従います");
  // 「7日での削除」という旧形の表現を残さず、30日の保管と整合させる。
  expect(html).not.toContain("7日での削除");
  expect(html).not.toContain("7日で削除しません");
  expect(html).toContain("の対象ではありません。コーチのページに掲載している間");
  expect(html).toContain("やりとりの終了から30日（既存の期限が定められている注文はその期限）の期限では削除しません");
  // 紹介に使う情報と退会時に削除するものにも見本動画を含める。
  expect(html).toContain("ひとこと、見本動画（コーチ本人が掲載のためにアップロードし、コーチの申請と運営者の承認を経たもの）を表示します。");
  expect(html).toContain("コーチの登録内容と顔写真、コーチのページの見本動画（回答に付けた見本動画として使われているものを除きます）、");
});

it("最終更新日と同意版が保持の改定日にそろっている", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(documentConsentVersions.privacy).toBe("privacy-2026-12-15b");
  expect(html).toContain("最終更新日: 2026年12月15日");
  expect(html).not.toContain("2026年12月7日");
});
