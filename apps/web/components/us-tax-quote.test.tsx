/** @vitest-environment jsdom */
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { UsTaxQuoteForm } from "./us-tax-quote";
import { setActiveLocale } from "@/lib/i18n";

it("請求先住所（氏名・番地・市区町村・州・ZIP）の入力欄を出す", () => {
  setActiveLocale("ja");
  const html = renderToStaticMarkup(
    <UsTaxQuoteForm
      token="token"
      plan="standard"
      coachID="coach-1"
      useCoupon={false}
      initialState="CA"
      onQuoteChange={() => {}}
    />,
  );
  expect(html).toContain('data-testid="us-tax-quote-form"');
  for (const name of ["billing_name", "billing_line1", "billing_city", "billing_state", "billing_zip"]) {
    expect(html).toContain(`name="${name}"`);
  }
  // 50州＋DC が選べる（販売停止州も選択肢には出し、サーバ判定で購入不可を表示する）。
  for (const code of ["CA", "KY", "SD", "WA", "WV", "CT", "PA", "AK", "CO", "DC"]) {
    expect(html).toContain(`value="${code}"`);
  }
  expect(html).toContain("税額は請求先住所の州で決まります");
});
