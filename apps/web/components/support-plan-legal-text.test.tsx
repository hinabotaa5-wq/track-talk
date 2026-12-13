import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { PrivacyPolicy } from "./privacy-policy";
import { SupportPlanCoachTerms } from "./support-plan-coach-terms";

it("プライバシーポリシー：契約終了後も対象の文章は履歴で閲覧・ダウンロードでき、動画保持・文章保全・開示手続を表示する", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(html).not.toContain("90日間は");
  expect(html).toContain("契約終了後も選手・コーチが対象の文章とメニューを履歴で閲覧し、ダウンロードできます");
  expect(html).toContain("双方の再同意が揃わない場合は、購入時の条件に従い、再同意期限の経過後に契約・相談の終了から1年を過ぎた分を削除します");
  expect(html).toContain("既存の継続プランは契約終了、追加相談は相談終了（契約に紐づく場合は遅い方）を起算点とします");
  expect(html).toContain("移行時点ですでに終了から30日を過ぎた契約や相談の閲覧は再開しません");
  expect(html).toContain("確認質問がなければ返却から7日後");
  expect(html).toContain("閲覧の停止と削除をせずに保管します");
  expect(html).toContain("第11条の「お問い合わせ」で受け付けます");
});

it("コーチ向けの報酬と精算を指定の3段落で表示する", () => {
  const html = renderToStaticMarkup(<SupportPlanCoachTerms />);
  expect(html).toContain("1ヶ月プランの報酬と精算");
  expect(html).toContain("<p>報酬は経過分の75%です。月末までの分を翌月15日に仮払いし（3,000円未満は繰越し）、契約終了時に精算します。解約料はありません。</p>");
  expect(html).toContain("<p>コーチの責めに帰すべき事由により契約期間中に継続できなくなった場合は、購入者に過ぎた日数分を含めて全額を返金します。すでに受け取った仮払い報酬は、購入者への返金額の75%に相当する額を上限として、返還を求められる場合があります。コーチの責めに帰すことができない事情による場合は、通常どおり精算します。</p>");
  expect(html).not.toContain("コーチ都合");
  expect(html).toContain("<p>日割りの計算方法、異議申立て、契約ごとの条件などの詳細は、契約成立時の通知と利用規約をご確認ください。</p>");
  expect(html).not.toContain("報酬の確定時期と仮払い");
  expect(html).not.toContain("コーチ都合の精算");
  expect(html).not.toContain("やむを得ない事情と判定の手続");
});
