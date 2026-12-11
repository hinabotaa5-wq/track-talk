import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { PrivacyPolicy } from "./privacy-policy";

// 本体 #1595：年間5万円超で提供を求める旧前提を削除し、現在取得しない旨に改める。
it("第14条のマイナンバーの取り扱いと第2条からの参照を表示する（#1595）", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  const start = html.indexOf("第14条（マイナンバー（個人番号）の取り扱い）");
  const end = html.indexOf("</section>", start);
  expect(start).toBeGreaterThanOrEqual(0);
  expect(end).toBeGreaterThan(start);
  const article = html.slice(start, end);

  expect(article).toContain("現在、運営者はコーチのマイナンバー（個人番号）を取得しておらず、コーチへの支払額の多少にかかわらず、提供を求めません。");
  expect(article).toContain("将来、運営者の事業形態や法令の変更により、法令上マイナンバーの取得が必要になった場合に限り、その前に利用目的と取得する理由を対象者に知らせ、このポリシーを改定したうえで提供を求めます。改定前に提供を求めることはありません。");
  expect(article).toContain("取得する場合は、マイナンバーの収集、番号と身元の確認、保管と削除を外部の事業者に委託します。対象者には、委託先の仕組みを通じて提供してもらいます。運営者は、委託先の仕組み以外ではマイナンバーを受け取らず、自前のデータベースに保存しません。");
  expect(article).toContain("マイナンバーは、法令で定められた事務のためだけに使います。それ以外の目的には使いません。委託先にも、この目的の範囲を超えて使わせません。");
  expect(article).toContain("運営者は、委託先を選ぶときは適切に選び、委託先との契約などで、安全に取り扱うこと、目的の範囲を超えて使わないこと、運営者の許諾なく再委託しないことを求め、委託先の取り扱いの状況を把握して監督します。");
  expect(article).toContain("マイナンバーの第三者への提供は、法令に基づいて提出するときだけです。");
  expect(article).toContain("マイナンバーは、法令上必要な期間だけ委託先に保管させ、その期間が終わったときは、委託先に削除させ、削除されたことを確認します。運営者は、委託先を決め、このポリシーに委託先の名前を記載するまで、マイナンバーの提供を求めません。");
  expect((article.match(/<li>/g) ?? [])).toHaveLength(7);
  expect(html).toContain("コーチのマイナンバー（個人番号）は、現在取得していません。取得する場合の扱いは第14条に定めます。");
  expect(html).not.toContain("5万円");
  expect(html).not.toContain("支払調書");
  expect(article).not.toContain("ほかの情報とは分けて暗号化して保管します");
  expect(article).not.toContain("見ることができるのは運営者だけ");
});
