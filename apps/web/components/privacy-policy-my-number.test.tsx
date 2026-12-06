import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { PrivacyPolicy } from "./privacy-policy";

it("第14条にマイナンバーの取扱い6項目を表示し、第2条から相互参照する", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  const articleStart = html.indexOf("第14条（マイナンバー（個人番号）の取り扱い）");
  expect(articleStart).toBeGreaterThanOrEqual(0);
  const articleEnd = html.indexOf("</section>", articleStart);
  const article = html.slice(articleStart, articleEnd);

  expect(article.match(/<li>/g)).toHaveLength(6);
  expect(article).toContain("運営者は、法令により支払調書の作成・提出が必要になる場合（コーチ1人への1年間の支払額の合計が5万円を超える場合）に限り、そのコーチにマイナンバー（個人番号）の提供を求めます。求めるときは、その前に、利用目的をそのコーチに知らせます。");
  expect(article).toContain("提供を受けるときは、法令に従って、番号と身元の確認を行います。");
  expect(article).toContain("マイナンバーは、支払調書の作成・提出のためだけに使います。それ以外の目的には使いません。");
  expect(article).toContain("マイナンバーの第三者への提供は、法令に基づいて支払調書を税務署に提出するときだけです。");
  expect(article).toContain("マイナンバーは、支払調書に必要な氏名・住所とともに、ほかの情報とは分けて暗号化して保管します。見ることができるのは運営者だけで、見た日時と目的を記録します。");
  expect(article).toContain("支払調書の作成・提出に必要な期間が終わったマイナンバーは、削除します。");
  expect(html).toContain("コーチのマイナンバー（個人番号）は、第14条に定める場合に限り取得します。");
});
