import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { PrivacyPolicy } from "./privacy-policy";

it("第14条のマイナンバーの取り扱いと第2条からの参照を表示する", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  const start = html.indexOf("第14条（マイナンバー（個人番号）の取り扱い）");
  const end = html.indexOf("</section>", start);
  expect(start).toBeGreaterThanOrEqual(0);
  expect(end).toBeGreaterThan(start);
  const article = html.slice(start, end);

  expect(article).toContain("運営者は、法令により支払調書の作成・提出が必要になる場合（コーチ1人への1年間の支払額の合計が5万円を超える場合）に限り、そのコーチにマイナンバー（個人番号）の提供を求めます。求めるときは、その前に、利用目的をそのコーチに知らせます。");
  expect(article).toContain("マイナンバーの収集、番号と身元の確認、保管と削除は、運営者が選んだ外部の事業者に委託します。コーチには、委託先の仕組みを通じて提供してもらいます。運営者は、委託先の仕組み以外ではマイナンバーを受け取らず、自前のデータベースに保存しません。");
  expect(article).toContain("マイナンバーは、支払調書の作成・提出のためだけに使います。それ以外の目的には使いません。委託先にも、この目的の範囲を超えて使わせません。");
  expect(article).toContain("運営者は、委託先を適切に選び、委託先との契約などで、安全に取り扱うこと、目的の範囲を超えて使わないこと、運営者の許諾なく再委託しないことを求め、委託先の取り扱いの状況を把握して監督します。");
  expect(article).toContain("マイナンバーの第三者への提供は、法令に基づいて支払調書を税務署に提出するときだけです。");
  expect(article).toContain("マイナンバーは、支払調書の作成・提出に必要な期間だけ委託先に保管させ、その期間が終わったときは、委託先に削除させ、削除されたことを確認します。運営者は、委託先を決め、このポリシーに委託先の名前を記載するまで、マイナンバーの提供を求めません。");
  expect((article.match(/<li>/g) ?? [])).toHaveLength(6);
  expect(html).toContain("コーチのマイナンバー（個人番号）は、第14条に定める場合に限り取得します。");
  expect(article).not.toContain("ほかの情報とは分けて暗号化して保管します");
  expect(article).not.toContain("見ることができるのは運営者だけ");
});
