import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { PrivacyPolicy } from "./privacy-policy";

// #717：進行中の契約などがあるあいだは退会できない（利用規約第15条・実装は退会を止める）ので、「提供中に退会すると削除」とは書かない。
it("プライバシーポリシー第10条：対応が終わるまでは退会できず、選手本人の退会で文章とメニューが見られなくなる", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(html).not.toContain("オンラインコーチングの提供中は、あなたの指導の契約とやりとり");
  expect(html).toContain("進行中の指導の契約、未使用・確保中のチケット、返金、まだ支払っていないコーチの報酬など、利用規約第15条に定める対応が終わるまでは、退会の手続きはできません。選手本人が退会すると、指導の文章・メニューは双方の画面で見返せなくなります。スタンダード・プレミアムの回答文も、退会後は見られません。");
});

it("プライバシーポリシー第3条：単発・チケットと追加質問の購入前チェックを同じ扱いで記録する", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(html).toContain("「未成年の方は、購入前に保護者の許可を取ってください。許可がない場合は購入できません。」という注意を通常文として表示し、その上で「保護者に許可をもらいました」という宣言へのチェックを求めます");
  expect(html).toContain("生まれた年（登録時に伺います。以前から利用している方には、次に利用するときに伺います）");
  expect(html).not.toContain("年齢にかかわらず");
  expect(html).not.toContain("スタンダード（単発・チケット）の購入では");
  expect(html).toContain("スタンダードとプレミアムの購入（販売を終了したチケットと追加質問の購入を含みます）では");
});

it("第7条の国外提供への同意案内に、退会手続きを完了できない場合の窓口を示す", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  const start = html.indexOf("第7条（委託と国外での取り扱い）");
  const end = html.indexOf("第8条（第三者への提供）");
  expect(start).toBeGreaterThanOrEqual(0);
  expect(end).toBeGreaterThan(start);
  const article = html.slice(start, end);
  expect(article).toContain("個人情報の提供に同意しない場合");
  expect(article).toContain("第10条に定める事情により退会手続きを完了できないとき");
  expect(article).toContain('href="/contact"');
  expect(article).toContain("マイページ「お問い合わせ」からご連絡ください。運営者が個別に対応します。");
});

it("第10条に取引条件の明示と精算記録を独立した保持対象として記し、保存期限（作成年の翌年3月16日から7年と契約終了から7年の遅い方）を書く", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  const section = html.slice(html.indexOf("保管と退会"), html.indexOf("開示、訂正、削除などの請求"));
  expect(section).toContain("取引条件の明示（継続プランの契約ごとに示した取引条件の記録）と精算記録は、取引に関する記録として退会後も保管し、作成した年の翌年3月16日から数えて7年と、契約が終わった日から数えて7年のうち、遅い方を過ぎたら削除します。");
  expect(html).not.toContain("取引に関する記録として退会後も保管します。");
});

// 本体 #1810：日本語プライバシー内の折りたたみ部分英訳は置かず、英語表示時の要約と動画保持・国外移転開示に寄せる。
it("#1810: プライバシーに折りたたみ部分英訳を出さない", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(html).not.toContain("English translation of text retention");
  expect(html).not.toContain("English translation of account closure and text requests");
});
