import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { PrivacyPolicy } from "./privacy-policy";

it("プライバシーポリシー：契約終了後も対象の文章は履歴で閲覧・ダウンロードでき、動画保持・文章保全・開示手続を表示する", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(html).not.toContain("90日間は");
  expect(html).toContain("契約終了後も選手・コーチが対象の文章とメニューを履歴で閲覧し、ダウンロードできます");
  expect(html).toContain("双方の再同意が揃わない場合は、購入時の条件に従い、再同意期限の経過後に契約・相談の終了から1年を過ぎた分を削除します");
  expect(html).toContain("既存の継続プランは契約終了、追加相談は相談終了（契約に紐づく場合は遅い方）を起算点とします");
  expect(html).toContain("移行時点ですでに終了から30日を過ぎた契約や相談の閲覧は再開しません");
  expect(html).toContain("やりとりは回答の返却で終了します");
  expect(html).toContain("閲覧の停止と削除をせずに保管します");
  expect(html).toContain("第11条の「お問い合わせ」で受け付けます");
});

