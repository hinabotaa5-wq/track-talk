/** @vitest-environment jsdom */
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import { ConsultationTermsNote } from "@/components/coaching-consultations";
import { documentConsentVersions } from "@/lib/document-consent";
import { supportEmail } from "@/lib/operator";
import TermsPage from "./page";
import { en } from "@/lib/i18n-en";
vi.mock("next/link", () => ({ default: ({ href, children, className }: { href: string; children: ReactNode; className?: string }) => <a href={href} className={className}>{children}</a> }));

// 条ごとの本文。見出し「第n条（…）」から次の条の見出しまで。
function article(n: number): string {
  const html = renderToStaticMarkup(<TermsPage />);
  const start = html.indexOf(`第${n}条（`);
  const end = html.indexOf(`第${n + 1}条（`);
  expect(start).toBeGreaterThan(-1);
  return html.slice(start, end === -1 ? undefined : end);
}

// 運営者が自ら提供するフォーム添削などには、代わりに受け取る仕組みの言葉を使わない。
const agencyWords = ["収納代行", "代理受領", "預り金", "預かり金"];

it("フォーム添削は運営者が提供者で、料金・返金の責任と直接取引の禁止を定める（チケット条項は廃止、本体 #1909）", () => {
  const text = article(6);
  for (const word of agencyWords) expect(text).not.toContain(word);
  expect(text).toContain("運営者が利用者に提供するサービス");
  expect(text).toContain("運営者がコーチに委託して行います");
  expect(text).toContain("代金を運営者に支払います");
  expect(text).toContain("料金・キャンセル・返金は運営者が責任を負い");
  expect(text).toContain("本サービスを通さずに直接取引してはいけません");
  // 指名したコーチが辞退・未応答のときは特商法の表記と同じ扱い。
  // PayPay は未提供のため、現在の返金方法として書かない（本体 #714）。PayPay 追加時に戻す。
  expect(text).toContain("これらの理由で終了した依頼は、クレジットカードは代金の確保を取り消し、クーポンを使って申し込んだ場合はクーポンを戻します（第8項(6)）。");
  expect(text).not.toContain("チケット");
  expect(renderToStaticMarkup(<TermsPage />)).not.toContain("PayPay");
  expect(text).toContain("スタンダードの契約は申込み時に成立し");
  expect(text).toContain("担当のコーチは、相談内容が分かりにくい場合に、1つの依頼につき1回だけ質問を付けて差し戻せます。");
  expect(text).toContain("スタンダードと同じ内容の指導を、期間の定めなく、本サービスを通さずに直接取引してはいけません。");
  // 第5項：公開先への案内は可、私的な連絡先の交換は禁止、プレミアムにも同じく当てはまる（本体 #1153）。
  expect(text).toContain("<li>利用者とコーチは、本サービスで知り合った相手との間で、スタンダードと同じ内容の指導を、期間の定めなく、本サービスを通さずに直接取引してはいけません。コーチは、スタンダードのやりとりで、自分のレッスンやコース、公開している SNS・ホームページ（コーチのページに表示しているもの）を案内できます。ただし、個別に連絡を取るための連絡先（LINE の ID、メールアドレス、電話番号など）を教えたり、求めたりしてはいけません。コーチが回答に添える注釈写真（選手の動画のコマに描き込んだ写真）への書き込みも、この項のやりとりに含みます。注釈写真の書き込みは、送信の時の機械での確認と翻訳の対象になりません。この項の定めは、プレミアムのやりとりにも同じように当てはまります。</li>");
  expect(text).not.toContain("SNS・LINEなど本サービス外の連絡手段に誘ったり");
  // 料金はコーチごとに異なる（価格申請制 #1052、文言 #1058）。
  expect(text).toContain("スタンダードの料金は、コーチごとに異なります。各コーチの料金は、コーチが申請し運営者が承認した額で、各コーチのページと申込画面に表示する額（税込）です。");
  expect(text).toContain("申込みの後に料金が変わっても、その申込みの料金は申込みの時の額のままです。");
  // T1：一律価格の断言を残さない。
  expect(text).not.toContain("どのコーチを選んでも同じ");
  expect(text).not.toContain("スタンダードは1回1,000円（税込）");
  expect(text).not.toContain("一律1,000円");
  expect(text).not.toContain("料金1,000円の場合は500円");
  expect(text).toContain("申込時の割引前の料金から20%（1円未満切り捨て）を割り引いた額を支払います。");
  expect(text).not.toContain("6枚を1組として5,000円");
  // 紹介特典は ¥2,000 クーポン（#1453：申込金額 ¥3,000 以上だけ・付与から6か月・本人限定・払戻しなし・1回1枚・運営負担）。
  expect(text).toContain("紹介特典クーポンについて");
  expect(text).toContain("(4) 20%OFFクーポンには最低利用額も割引上限もありません。");
  expect(text).not.toContain("代金から500円を割り引く");
  expect(text).not.toContain("料金から500円を割り引いた額");
  // 本体 #1101 T1：クーポンの対象にプレミアムを加える（実装はプレミアムにも使える）。
  expect(text).toContain("友達1人の購入ごとに代金の20%を割り引くクーポン（以下「クーポン」）1枚を無償で付与します");
  // 本体 #1101 T3：旧定義（スタンダードだけ）の文言を残さない。
  expect(text).not.toContain("スタンダードの代金から500円を割り引く");
  // 本体 #1101 T2：(5) の終了時の扱いはスタンダードとプレミアムの両方が対象。
  expect(text).toContain("(6) クーポンを使って申し込んだスタンダードまたはプレミアムが第3項・第4項の事由（着手前のキャンセルを含みます）で終了した場合は、使用したクーポンを戻します。");
  expect(text).not.toContain("クーポンを使って申し込んだスタンダードが");
  expect(text).toContain("有効期限は有効化した日時から6か月です。");
  expect(text).toContain("1回の申込みに使える割引は1種類までで、紹介コード割引とクーポンは併用できません。");
  expect(text).toContain("クーポン自体について現金への払戻しは行いません");
  expect(text).toContain("クーポンの割引分は運営者が負担します。");
  expect(article(7)).toContain("利用者が紹介特典クーポンを使って申し込んだスタンダードは、割引前の料金をもとに、その70%です。");
  // 絶対表現は使わない（本体 #572 項目9）。
  expect(text).not.toContain("一切");
  expect(text).not.toContain("いかなる理由があっても");
  // 追加質問は販売終了（本体 #984）。販売終了前に購入した分は購入時の条件のとおり。旧・追加相談も購入時の条件を残す。
  expect(text).toContain("スタンダードの追加質問は、販売を終了しました。新たに購入することはできません。");
  expect(text).toContain("販売の終了前に購入した追加質問は、購入時の条件のとおり扱います（返却されたスタンダード1件につき1回、料金は1回500円（税込、都度払いのみ）。");
  expect(text).not.toContain("もう1回だけ改めて購入できます");
  expect(text).toContain("販売を終了した旧商品の「追加相談」を、その販売の終了前に購入していた場合は、購入時の条件のとおり扱います（旧商品の「追加相談」は、この項の追加質問とは別の商品です）");
  expect(text).not.toContain("追加相談の販売は終了しました");
  expect(text).not.toContain("600円");
  expect(text).not.toContain("1,500円");
  // 内容確認のための差し戻し（1回）と、再提出期限・返却期限の数え直し・再提出がないときの終了。
  expect(text).toContain("1つの依頼につき1回だけ質問を付けて差し戻せます");
  expect(text).toContain("差し戻し中は代金の確保の取消し・返金・クーポンの返還は行いません");
  expect(text).toContain("コーチは理由を示して期限内に依頼を返却できます");
  expect(text).toContain("返却期限は再提出から48時間後になります");
  expect(text).toContain("期限までに再提出がない場合、依頼は終了し、第3項と同じ方法で代金の確保の取消し・クーポンの返還を行います");
});

it("コーチ向けの業務委託は、報酬・支払期日・返金時の扱い・秘密保持を定め、代わりに受け取る仕組みの言葉を使わない", () => {
  const text = article(7);
  for (const word of agencyWords) expect(text).not.toContain(word);
  expect(text).toContain("業務委託の報酬");
  // T2：報酬はその依頼の料金（割引前）の70%（チケット報酬700円は本体 #1909 で廃止）。
  expect(text).toContain("報酬の額は、スタンダード1件につき、その依頼の料金（割引前）の70%（税込、1円未満は切り捨てます）です。");
  expect(text).not.toContain("700円");
  expect(text).not.toContain("料金1,000円の70%にあたる700円");
  expect(text).toContain("スタンダードの追加質問への回答の報酬は、1件につき350円（税込、料金500円の70%）です");
  expect(text).not.toContain("1,050円");
  expect(text).not.toContain("420円");
  // 本体 #1501：繰り越しは累積型から「1回まで、翌々月15日に金額にかかわらず支払う」に戻した（第7条第3号・第4号、第8条）。
  expect(text).toContain("報酬の支払期日：毎月末日を締切とし、翌月15日に支払います。ただし、各締切時点の支払額（税込）が金3,000円未満の場合は翌月に1回に限り繰り越し、翌々月15日に金額にかかわらず支払います。なお、コーチとの取引が終了した場合は、金額にかかわらず、終了月の翌月15日に未払額の全額を支払います。Stripeを通じてコーチが登録した銀行口座に支払います。支払いの手数料は運営者が負担します。");
  expect(text).not.toContain("15日ごろ");
  expect(text).toContain("前項の支払額は、送金のたびにかかる費用を抑えるため、次条の継続プラン（現在は提供しておらず、提供終了前に成立した契約に限ります）の支払額と合わせたコーチごとの合計で判定します。3,000円に満たない場合はその月は支払わず、翌月の支払いに繰り越します。繰り越しは1回までで、翌月は3,000円に満たなくても支払います。");
  expect(article(8)).toContain("前の月の末日までに確定したコーチへの支払額の合計（前条の報酬を含みます）が3,000円に満たない場合は、少額の送金のたびにかかる費用と事務の負担を抑えて毎月まとめて支払うため、その月は支払わず、翌月の支払いに繰り越します。繰り越しは1回までで、翌月は3,000円に満たなくても支払います。コーチとの取引が終了した場合は、金額にかかわらず、終了月の翌月15日に未払額の全額を支払います。");
  expect(text).not.toContain("累積した支払額が金3,000円以上となった");
  expect(text).not.toContain("累積した支払額が3,000円以上となった");
  expect(text).not.toContain("累積が3,000円以上となるまで");
  expect(text).not.toContain("翌月以降に繰り越し");
  expect(article(8)).not.toContain("累積した支払額が3,000円以上となった");
  expect(text).toContain("まだ支払っていない報酬の全額を、金額にかかわらず終了月の翌月15日に支払います");
  expect(text).toContain("その後に支払う報酬から差し引きます");
  expect(text).toContain("第三者に開示せず");
});

it("継続プランは、当事者・債権の帰属・代理受領・債務の消滅・二重請求の禁止・支払期日・返金等を定める", () => {
  const text = article(8);
  expect(text).toContain("利用者とプランを出しているコーチとの間で成立");
  expect(text).toContain("代金債権）はコーチに帰属");
  expect(text).toContain("代理受領権）を与えます");
  expect(text).toContain("支払義務は消滅します");
  expect(text).toContain("重ねて請求することはできません");
  expect(text).toContain("手数料25%を差し引いた残り");
  expect(text).toContain("前の月の末日までに確定した分をまとめて、その月の15日");
  expect(text).toContain("費用と事務の負担を抑えて");
  expect(text).toContain("まだ支払っていない額を記録して管理");
  expect(text).toContain("返金とキャンセル");
  expect(text).toContain("支払いの保留");
  expect(text).toContain("コーチをやめる場合の精算");
  // 現行の運用で分けて管理していないので、分別管理は約束しない。
  expect(text).not.toContain("分別");
});

it("継続プランの返金に伴う精算は、支払済みの報酬相当額の返還・次回以降の支払額からの控除と通知・内訳の説明を定める", () => {
  const text = article(9);
  expect(text).toContain("購入者への返金に伴う精算");
  expect(text).toContain("その返金に対応する報酬相当額を返還します");
  // 1ヶ月プラン：終了時に日割りで確定（経過分＝代金−返金額）、月次は仮払い、コーチ都合は返金額の75%を上限に返還（没収ではなく精算）、返金まで留保。
  expect(text).toContain("1ヶ月プランのコーチへの支払額は、契約が終わった時に");
  expect(text).toContain("経過分の代金は、代金から第8条第7の2項(2)の返金額を差し引いた額とし、1円未満は切り捨てます");
  expect(text).toContain("確定前の仮払いとし、第8条第5項の支払日に支払います");
  expect(text).not.toContain("大会までプラン");
  expect(text).toContain("債務不履行に基づく精算として、支払済みの仮払いを返還します");
  expect(text).toContain("（返金額の75%）を上限とし");
  expect(text).toContain("購入者への返金が終わるまで、その契約に係るコーチへの支払いを留めます");
  // 4の2：やむを得ない事情は通常の精算、書面で通知、異議は1回・期限なし、判断が変わっても全額返金は取り消さない。
  expect(text).toContain("4の2.</span> コーチ本人の入院・死亡、災害による業務不能、法令による業務停止など");
  expect(text).toContain("第3項は適用せず、第1項のとおり精算します");
  expect(text).toContain("1回に限り、期限なく異議を申し立てて再審査を求めることができます");
  expect(text).toContain("購入者への全額の返金は取り消さず、コーチには終わった日までの経過日数の日割りで第1項の支払額を支払います");
  expect(text).toContain("次回以降の報酬その他の支払額から控除することができます");
  expect(text).toContain("控除の対象と金額をコーチに通知します");
  expect(text).toContain("運営者に内訳の説明を求めることができます");
  expect(text).toContain("前7項の規定にかかわらず、返金が運営者の責めに帰すべき事由による場合、その事由に対応する部分については、コーチは第2項、第3項及び第6項の返還義務を負わず、第5項の控除の対象にもなりません");
  // 第8条の次に置き、後ろの条は1つずつ繰り下げる。
  expect(renderToStaticMarkup(<TermsPage />)).toContain("第17条（規約の変更・準拠法・連絡）");
});

it("追加質問の購入画面は、1回限りであることと契約の相手を示す", () => {
  const review = renderToStaticMarkup(<ConsultationTermsNote kind="review" />);
  for (const word of agencyWords) expect(review).not.toContain(word);
  expect(review).toContain("回答がないまま終わった場合に限り、もう1回だけ購入できます。提供・お支払いは TrackTalk の運営者です（回答はコーチに委託します）。");
  expect(review).not.toContain("7日以内に1回無料");
  const contract = renderToStaticMarkup(<ConsultationTermsNote kind="contract" />);
  expect(contract).toContain("契約の相手はコーチ");
  expect(contract).toContain("代理受領の権限");
  expect(contract).toContain("新しい質問1件とコーチの回答1件の1回限り");
  // 継続プランの追加相談は変えない。
  expect(contract).toContain("回答への確認は7日以内に1回無料");
  expect(contract).toContain("改めて購入してください");
});

it("未成年者の購入は、全員への購入前チェックと、申立てによる取消し・返金で定め、同意・上限・通知を前提にしない", () => {
  const text = article(4);
  expect(text).toContain("事前に親権者その他の法定代理人の許可を得るものとします");
  expect(text).toContain("「保護者に許可をもらいました」という宣言へのチェックを求めます");
  expect(text).toContain("本人または法定代理人が、許可なく購入した旨を申立てた場合");
  expect(text).toContain("支払った代金の全額を返金します");
  expect(text).toContain("保護者を契約および支払いの当事者として取り扱います");
  for (const word of ["支払い上限", "購入内容を通知", "同意を撤回"]) expect(text).not.toContain(word);
});

it("国内継続プランの販売者案内から第8条の見出しへリンクできる", () => {
  const container = document.createElement("div");
  container.innerHTML = renderToStaticMarkup(<TermsPage />);
  expect(container.querySelectorAll("#article-8")).toHaveLength(1);
  expect(container.querySelector("h2#article-8")?.textContent).toBe("第8条（継続プランの契約と代金の受け取り）");
});

it("第8条：1ヶ月プランの途中終了（7の2）と外部勧誘の禁止（10・11項）を定める", () => {
  const text = article(8);
  expect(text).toContain("返金とキャンセル（1ヶ月プラン以外）：1ヶ月プラン以外の継続プランの返金は");
  expect(text).toContain("7の2.</span> 1ヶ月プランを途中で終える場合");
  expect(text).toContain("提案に示した開始日から1ヶ月（両方の日を含めた30日）とし、終了日は契約に記録された日とします");
  expect(text).toContain("(1) 解約料・違約金・キャンセル手数料はいただきません。利用者は、いつでも途中で終えることができます。");
  expect(text).toContain("契約に記録された開始日から終了日までの日数（両方の日を含めた30日）とし、提案と最終確認の画面に示した日数と同じです");
  expect(text).toContain("終えることが決まった日は、過ぎた日に数えます");
  expect(text).toContain("開始日の前に終える場合は全額を返金し、終了日以降に終える場合は返金はありません");
  expect(text).toContain("動画への返答や通話の回数は、返金の額に関係しません");
  expect(text).toContain("利用者に全額を返金した後は、その返金を取り消しません");
  expect(text).toContain("(4) 目標にしていた大会が中止・延期になった場合も、1ヶ月プランは期間どおり続きます");
  expect(text).toContain("(6) 返金の求めは、お問い合わせで受け付けます。");
  expect(text).not.toContain("大会までプラン");
  expect(text).not.toContain("主催者が正式に発表した日をもって契約を終えます");
  expect(text).toContain("SNS・LINE などの本サービスの外の連絡手段へ誘うこと");
  expect(text).toContain("確認は通報があった場合などに限ります");
  const html = renderToStaticMarkup(<TermsPage />);
  expect(html).toContain('value="10"');
  expect(html).toContain('value="11"');
});

it("スタンダード・プレミアムの保持と既存契約の読み取り期間を開示する", () => {
  const review = article(6);
  expect(review).toContain("スタンダード・プレミアムの動画は、練習の見返し・比較のため、やりとりの終了から30日間保管し、その後削除します");
  expect(review).toContain("保持の延長や動画のダウンロードはできません");
  expect(review).not.toContain("最大180日");
  expect(review).toContain("動画削除後も、回答の文章は選手本人が退会するまで引き続き見られます");
  const plan = article(8);
  expect(plan).toContain("既存の継続プランは契約終了後、選手が30日間、やりとりを閲覧できます");
  expect(plan).toContain("新規メッセージの送信とコーチ・保護者の通常閲覧は契約の終了で止まります");
  expect(plan).toContain("対象の文章とメニューを履歴で閲覧・ダウンロードできます");
  expect(plan).toContain("第3条に従って保全します");
});

it("第6条第8項に紹介特典クーポンの本人利用・付与日起算の期限・払戻し条件を定め、特典チケットの定めは残さない（本体 #1909）", () => {
  const text = article(6);
  expect(text).toContain("紹介割引と紹介特典クーポンについて");
  expect(text).toContain("(2) クーポンは、付与された本人だけが使えます。");
  expect(text).toContain("有効期限は有効化した日時から6か月です。");
  expect(text).toContain("(5) クーポンは無償で付与するものであるため、クーポン自体について現金への払戻しは行いません。");
  expect(text).not.toContain("特典チケット");
});

// #717：支払いに含めた後は本サービス上で返金できないが、法令に基づく返金と運営者の個別の返金は除き、その精算は第9条第6項でつなぐ。
it("1ヶ月プラン以外の継続プランの支払済み後の返金は、例外を明記して第9条第6項の返還につなげる", () => {
  const eight = article(8);
  expect(eight).toContain("コーチへの支払いに含めた後は、本サービス上で返金の手続きはできません。ただし、法令に基づいて返金する場合や、運営者が個別に判断して返金する場合は除きます。この場合のコーチとの精算は、第9条第6項のとおりとします。");
  const nine = article(9);
  expect(nine).toContain("運営者が購入者に返金を行った場合（第8条第7項のただし書きの場合を含みます）において、その返金に係る報酬を運営者がコーチに支払済みのときは");
  // 退会の前に対応を終える必要がある（実装は退会を止める）。
  expect(article(15)).toContain("先に対応を終える必要があります");
});

// #717 残件2：第15条の「未解決の通報」は、自分の指導のやりとりについて受けたものに絞る。列挙の他項目は不変。
it("第15条の退会の前提になる通報は、自分の指導のやりとりについて受けた未解決の通報に限る", () => {
  const text = article(15);
  expect(text).toContain("未解決の通報（あなたの指導のやりとりについて受けたもの）");
  expect(text).not.toContain("未解決の通報、まだ支払っていない");
  // 列挙の他の項目は変えない。
  expect(text).toContain("進行中の契約、返金、");
  expect(text).toContain("まだ支払っていないコーチの報酬などがある場合は、先に対応を終える必要があります");
});

it("第7条・第8条は国内コーチに適用し、海外コーチは Coach Terms・work order と特商法表記に接続する（#718）", () => {
  const seven = article(7);
  expect(seven).toContain("この条は、日本国内に住むコーチ（以下「国内コーチ」）に適用します");
  expect(seven).toContain("Terms of Engagement for Overseas Coaches");
  expect(seven).toContain('href="/legal/coach-terms"');
  expect(seven).toContain("依頼ごとの個別の発注書（work order）によります");
  const eight = article(8);
  expect(eight).toContain("この条の継続プランは、国内コーチが出すものに限ります");
  expect(eight).toContain("運営者が販売者となり利用者との契約の当事者となる別の取引とし、この条の第1項から第9項まで");
  expect(eight).toContain('href="/legal/commerce"');
});

// 本体 #1007 C5-1：第8条第2項の海外商品名は、特商法の表示名「海外コーチ プレミアム（パイロット）」に揃える。
it("第8条のパイロット商品は現在販売していないと書き、旧「海外コーチ 1ヶ月コーチング」を含まない", () => {
  const eight = article(8);
  expect(eight).toContain("海外コーチを対象とするパイロット運用の商品は現在販売していません。");
  expect(eight).not.toContain("海外コーチ 1ヶ月コーチング");
  expect(renderToStaticMarkup(<TermsPage />)).not.toContain("1ヶ月コーチング");
});

// 本体 #1007 B6：第2条は「スタンダードの提供」だけを示し、継続プランを「準備中」と提示しない。
it("第2条は「スタンダードの提供」で、継続プランの準備中の提示が無い", () => {
  const two = article(2);
  expect(two).toContain("第2条（スタンダードとプレミアムの提供）");
  expect(two).toContain("本サービスでは、スタンダード（フォーム添削や競技に関する悩み）を提供しています。プレミアム（複数の動画への、動画ごとの回答）は、プレミアム価格を設定しているコーチがいる場合に、そのコーチへ申し込めます。");
  expect(two).not.toContain("継続プラン");
  expect(two).not.toContain("準備中");
  expect(renderToStaticMarkup(<TermsPage />)).not.toContain("1回プラン");
});

it("第6条の料金と追加質問は国内コーチに適用し、海外単発は個別表示・追加質問なしとする（#764）", () => {
  const six = article(6);
  expect(six).toContain("この条に定めるスタンダードの料金（第2項）および追加質問（第7項）は、日本国内に住むコーチ（国内コーチ）が担当する場合についての定めです。");
  expect(six).toContain("日本国外に住むコーチ（海外コーチ）によるスタンダードの単発の価格その他の条件は、購入画面および個別の表示で示し、有料の追加質問は付きません。変更前にすでに送られた確認質問への補足については、海外コーチが担当するスタンダードにも第4項の経過措置が適用されます。");
  expect(six).toContain("海外コーチによるスタンダードの単発には追加質問は付きません。");
  // 料金はコーチごと（#1058）
  expect(six).toContain("スタンダードの料金は、コーチごとに異なります。");
  expect(six).toContain("スタンダードの追加質問は、販売を終了しました。");
});

it("第11条：感覚メモは本人だけに表示し、ケガは閉鎖中は表示しない（#1563）", () => {
  const text = article(11);
  // （a）ケガの閉鎖を明記する。
  expect(text).toContain("感覚メモと競技会の記録の内容は本人だけに表示します。");
  expect(text).toContain("ケガのグループの投稿は、機能を閉鎖している間は表示しません。");
  // （b）例外文は第11条にもページ全体にも含まれない（継続プランは提供終了し、契約も存在しない）。
  const exception = "ただし、継続プランの契約期間中は、選手が共有をやめていない感覚メモを担当コーチが見ることができます。";
  expect(text).not.toContain(exception);
  expect(renderToStaticMarkup(<TermsPage />)).not.toContain(exception);
  // （c）段落の続き（集計の表示）はそのまま残る。
  expect(text).toContain("自己ベストを更新した人数など、個人がわからない形の集計は、プライバシーポリシーに記載する範囲で表示します。");
});

it("第7条第7項：返金の理由分類制とチャージバック手数料の運営者負担を定める（#1594）", () => {
  const html = renderToStaticMarkup(<TermsPage />);
  const items = [...article(7).matchAll(/<li>(.*?)<\/li>/g)].map((m) => m[1]);
  const item7 = items[6];
  // (1) コーチ起因または未提供は従来どおり不払い・差引き。
  expect(item7).toContain("(1) コーチの責めに帰すべき事由による返金、または回答が提供されていない依頼の返金では、報酬の支払い前に返金が決まった場合、その依頼の報酬は支払いません。");
  expect(item7).toContain("報酬を支払った後に返金した場合は、返金した分に応じた報酬の額を、その後に支払う報酬から差し引きます。その月に差し引ききれない分は、翌月以降の報酬から差し引きます。");
  // (2) それ以外（運営者起因・利用者都合・未成年取消し等）は提供済み分を差し引かない。
  expect(item7).toContain("(2) それ以外の返金（運営者の責めに帰すべき事由による返金、利用者の都合による返金、未成年者の取消しによる返金など）では、既に提供した回答に対応する報酬は、不払いおよび差引きの対象としません。");
  // チャージバックの既存の定めは維持し、手数料の運営者負担を加える。
  expect(item7).toContain("カード会社による代金の引戻し（チャージバック）については、引戻しが確定した場合（異議が認められ、代金が戻らないことが決まった場合）に限り、この項の返金として扱います。");
  expect(item7).toContain("チャージバックに伴う手数料は運営者が負担し、コーチの報酬から差し引くことも、利用者に請求することもありません。");
  expect(item7).toContain("差引きの対象とする場合は、運営者はその判断と理由をコーチに通知し、コーチは異議を申し立てることができます。確定後に代金が戻った場合は、差し引いた報酬を次の支払いで戻します。");
  // 第2項末尾は第7項への参照に改め、旧文言は残らない。
  expect(items[1]).toContain("返金時の報酬の扱いは第7項によります。");
  expect(html).not.toContain("返金した分は報酬に含めません");
  // 第9条第8項は変更しない。
  expect(article(9)).toContain("<li>前7項の規定にかかわらず、返金が運営者の責めに帰すべき事由による場合、その事由に対応する部分については、コーチは第2項、第3項及び第6項の返還義務を負わず、第5項の控除の対象にもなりません。</li>");
});

it("第4条：未成年の当月累計上限と詐術例外を定める（#1594）", () => {
  const html = renderToStaticMarkup(<TermsPage />);
  const four = article(4);
  expect(four).toContain("当月（日本時間の暦月）のカード請求額の累計（スタンダード・プレミアムと追加質問を含み、クーポン適用後の額で数え、返金が確定した分を除きます）が10,000円を超える購入はできません。");
  expect(four).toContain("価格申請制そのものの上限は設けません。");
  expect(html).not.toContain("月累計の上限は設けません");
  expect(four).toContain("成年であると偽るなど詐術を用いて購入した場合は、法令に従い取消しが制限される場合があります。この場合の全額返金は、法令により取消しができる場合に適用します。");
  // 全額返金の約束自体は残る。
  expect(four).toContain("当該購入を取り消し、支払った代金の全額を返金します。");
  // #2122: 海外コーチは18歳以上のみ。保護者許可があっても未成年者は申し込めない。
  expect(four).toContain("日本国外に住むコーチ（海外コーチ）へのスタンダードおよびプレミアムの申込みは、18歳以上であることが確認できる方のみができます。");
  expect(four).toContain("親権者その他の法定代理人の許可があっても、海外コーチへ申し込むことはできません。");
  expect(four).toContain("日本国内に住むコーチ（国内コーチ）への申込みについては、前3項のとおりです。");
  // #2137: 登録年齢は日本13歳以上・米国18歳以上、コーチ登録は国内外18歳以上。
  expect(article(3)).toContain("アカウント登録ができるのは、日本に居住する方は13歳以上、米国に居住する方は18歳以上（アラバマ州・ネブラスカ州は19歳以上、ミシシッピ州は21歳以上）の方です。");
  expect(html).not.toContain("本サービスを利用できるのは13歳以上の方です。");
  expect(article(5)).toContain("コーチの登録は招待制で、国内外とも18歳以上であることが確認できる方のみが登録できます。招待コードの発行時に、運営が渡す相手が18歳以上であることを確認します。");
});

it("最終更新日が同意版の日付に揃っている", () => {
  const html = renderToStaticMarkup(<TermsPage />);
  expect(html).toContain("最終更新日: 2026年12月23日");
  expect(documentConsentVersions.terms).toBe("terms-2026-12-23c");
  expect(html).not.toContain("2026年12月3日");
  expect(html).not.toContain("2026年11月28日");
  expect(documentConsentVersions.guidelines).toBe("guidelines-2026-12-23");
  expect(html).not.toContain("2026年11月26日");
  expect(html).not.toContain("2026年11月23日");
  expect(html).not.toContain("2026年11月17日");
});

// 本体 #1091：添削項目・見本動画（#1086）に合わせた文言。
function articleItems(n: number): string[] {
  return [...article(n).matchAll(/<li>([\s\S]*?)<\/li>/g)].map((m) => m[1]);
}

it("T1: 第6条に、回答の内容は表示項目で、申込み時の表示がその申込みの内容になり、変更は新しい申込みから適用すると定める", () => {
  const a6 = article(6);
  expect(a6).toContain("スタンダードの回答の内容は、各コーチのページと申込画面に表示する項目（全コーチに共通の項目と、そのコーチが追加した項目）です。");
  expect(a6).toContain("申込みの時に表示されていた項目が、その申込みの回答の内容になります。");
  expect(a6).toContain("項目の追加・変更は、コーチの申請と運営者の承認を経て、承認の時点でそのコーチが対応中の依頼がすべて終わった後の新しい申込みから適用します。");
  expect(a6).toContain("申込み済みの依頼の回答の内容は、後から変わりません。");
  // 料金の項（第2項）は価格申請制の現行形のまま。
  expect(a6).toContain("<li>スタンダードの料金は、コーチごとに異なります。各コーチの料金は、コーチが申請し運営者が承認した額で、各コーチのページと申込画面に表示する額（税込）です。");
});

it("T2: 利用規約・特商法で、見本動画は参考表示で申込み（役務）の内容ではない", () => {
  const a6 = article(6);
  expect(a6).toContain("各コーチのページに表示する見本動画は、コーチが申請し運営者が承認したもので、参考のための表示です。見本動画は申込みの内容（代金の対象）ではありません。");
});

it("T3: 第7条に、固定された全項目への回答義務と、追加項目・見本動画の申請制と適用時期を定め、紹介に使うものに見本動画を含める", () => {
  const a7 = article(7);
  expect(a7).toContain("コーチは、担当する依頼について、申込みの時にその依頼に固定された項目（全コーチに共通の項目と、コーチが申請し運営者が承認した追加の項目）のすべてに回答します。");
  expect(a7).toContain("すべての項目に回答していない回答は返却できません。");
  expect(a7).toContain("追加の項目と、コーチのページに表示する見本動画の変更は、コーチ画面からの申請と運営者の承認によって行います。");
  expect(a7).toContain("承認されても、承認の時点で対応中の依頼がすべて終わるまでは切り替わらず、切り替わった後の新しい申込みから適用します。");
  expect(a7).toContain("切り替わる前に申し込まれた依頼の項目を、後から減らすことはできません。");
  expect(article(5)).toContain("顔写真・SNS・ホームページ欄の内容・ひとこと・見本動画（コーチ本人が掲載のためにアップロードし、コーチの申請と運営者の承認を経たものに限ります）を使用します。");
});

it("T4: 回答の見本とコーチのページの見本の保管条件を参照できる", () => {
  const items = articleItems(6).filter((t) => !t.startsWith("(")); // 第8項の中の (1)〜(7) とプレミアムの (1)〜(6) を除く
  expect(items).toHaveLength(10);
  expect(items[5]).toContain("保持の延長や動画のダウンロードはできません");
  expect(items[5]).toContain('<a href="/privacy?document=ja"');
  expect(items[9]).toContain("各コーチのページに表示する見本動画は");
  expect(items[8]).toContain("スタンダードの回答の内容は");
  // チケット条項の削除で繰り上がった項（本体 #1909）。
  expect(items[1]).toContain("スタンダードの料金は、コーチごとに異なります");
  expect(items[2]).toContain("スタンダードの契約は申込み時に成立し");
  expect(items[6]).toContain("スタンダードの追加質問は、販売を終了しました");
  expect(article(6)).not.toContain("コーチの見本動画のファイルは");
});

it("T1（#1113・#2285）: 第6条にプレミアムの定めを置き、定義（運営者提供・動画単位・合計5本）を定める", () => {
  const a6 = article(6);
  expect(a6).toContain("プレミアムについて");
  expect(a6).toContain("(1) プレミアムは、運営者が利用者に提供するサービスです。利用者の契約の相手は運営者で、回答は運営者がコーチに委託して行います。");
  expect(a6).toContain("合計5本までの動画を送り、動画ごとに、その動画について見てほしいことを記入することとします。");
  expect(a6).toContain("コーチは、動画ごとに回答します。");
});

it("T2（#1113）: プレミアムの料金はコーチごとの申請・承認額で、契約は申込み時に成立し48時間以内に返却する", () => {
  const a6 = article(6);
  expect(a6).toContain("(2) プレミアムの料金は、コーチごとに異なります。各コーチの料金は、コーチが申請し運営者が承認した額で、各コーチのページと申込画面に表示する額（税込）です。");
  expect(a6).toContain("申込みの後に料金が変わっても、その申込みの料金は申込みの時の額のままです。");
  expect(a6).toContain("(3) プレミアムの契約は申込み時に成立し、受付中のコーチが担当します。");
  expect(a6).toContain("決済を確認した依頼がコーチの対応中一覧に表示された時刻から48時間以内に、動画ごとの回答を返却します。");
});

it("T3（#1113・#1909）: プレミアムのキャンセル・終了は第3項・第4項の事由と扱いを適用する", () => {
  const a6 = article(6);
  expect(a6).toContain("(4) プレミアムのキャンセルと、申込みが終了したときの扱いは、第3項・第4項の事由と扱いをプレミアムにも適用します。");
  expect(a6).toContain("コーチが対応を始める前は、利用者は依頼画面からキャンセルできます。着手後は、利用者の都合でキャンセルできません。");
  expect(a6).not.toContain("チケット");
  const items = articleItems(6).filter((t) => !t.startsWith("("));
  expect(items).toHaveLength(10);
  expect(items[9]).toContain("各コーチのページに表示する見本動画は");
});

it("T4（#1113）: クーポンはアプリ内プレミアムに使え、パイロット商品は現在販売していない", () => {
  const a6 = article(6);
  expect(a6).toContain("(5) クーポンはプレミアムにも使えます（第8項の定めによります）。");
  expect(a6).toContain("海外コーチを対象とするパイロット運用の商品は現在販売しておらず");
});

it("T5（#1113）: 第7条にプレミアムの報酬（割引前の70%・クーポン時も割引前）を定める", () => {
  const a7 = article(7);
  expect(a7).toContain("承認済みのコーチがスタンダードまたはプレミアムの依頼を受ける場合に適用します。");
  expect(a7).toContain("プレミアム1件につき、その依頼の料金（割引前）の70%（税込、1円未満は切り捨てます）です。");
  expect(a7).toContain("利用者が紹介特典クーポンを使って申し込んだプレミアムも、割引前の料金をもとに、その70%です。");
});

// 本体 #1318（監査 B-4）：第7条の末尾に国内コーチの税務の取扱い（源泉徴収・マイナンバー・確定申告）の項を追加する。#1595 で年間5万円超の旧前提を削除。
it("第7条第12項に国内コーチの税務の取扱いを定め、税率を書かない（#1318）", () => {
  const seven = article(7);
  const items = [...seven.matchAll(/<li>(.*?)<\/li>/g)].map((m) => m[1]);
  // 既存の11項はそのままで、税務は第12項。第13項は医療判断をしない義務（穴調査 11-4、末尾に追加して項番号を動かさない）。
  expect(items).toHaveLength(16);
  expect(items[12]).toContain("医療上の診断・治療・リハビリテーションの指示をしません");
  expect(items[0]).toContain("運営者は、利用者が選んだコーチにスタンダードを委託します。");
  expect(items[10]).toContain("追加の項目と、コーチのページに表示する見本動画の変更は、コーチ画面からの申請と運営者の承認によって行います。");
  const tax = items[11];
  // (a) 源泉徴収をしないこと（運営者が給与等を支払わない個人である間）と、必要になった場合の対応。
  expect(tax).toContain("報酬は、運営者が給与等の支払いをしない個人である間は、所得税の源泉徴収をせずに支払います。");
  expect(tax).toContain("法令により源泉徴収が必要になった場合は、法令に従って報酬から源泉徴収し、その旨をあらかじめコーチに知らせます。");
  // (b) マイナンバーの提供は求めない（#1595。年間5万円超の旧前提は削除）。
  expect(tax).toContain("コーチのマイナンバー（個人番号）の提供は求めません。");
  expect(tax).not.toContain("5万円");
  expect(tax).not.toContain("支払調書");
  // (c) 税務申告はコーチ本人。
  expect(tax).toContain("報酬についての税務申告（確定申告など）は、コーチ本人が行います。");
  // 変わりうる税率は書かない。
  expect(tax).not.toMatch(/10\.21|20\.42|%|％/);
  // 同意版は #1318 では据え置き。その後 #1501 で terms-2026-12-10 に上げた。
  expect(documentConsentVersions.terms).toBe("terms-2026-12-23c");
});

// 本体 #1153：第6条第8項の解禁は添削だけ。継続プランの第8条第10項・第11項（外部誘導の全面禁止と機械での確認）は変えない。
it("第8条第10項・第11項（継続プラン側の外部誘導の禁止）は従来どおり", () => {
  const eight = article(8);
  expect(eight).toContain("(1) 本サービスで知り合った相手との間で、継続プランと同じ内容の指導を、期間の定めなく、本サービスを通さずに直接取引すること。");
  expect(eight).toContain("(2) 無料相談、提案、契約のやりとり欄その他のコーチングのやりとりで、SNS・LINE などの本サービスの外の連絡手段へ誘うこと、または連絡先（SNS のアカウント、LINE の ID、メールアドレス、電話番号など）を教えたり、求めたりすること。");
  expect(eight).toContain("運営者は、前項を守ってもらうため、送信される文章を送信の時に機械で確かめ、連絡先と判断したものは送信できないようにし、誘いに使われやすい表現には注意を表示します。");
  expect(eight).not.toContain("公開している SNS・ホームページ");
});

// 本体 #1181：返却後の無料の確認質問（7日以内・1回・自由記述）を第6条第4項に置き、第7項の有料の追加質問と読み分けられる。
it("第6条に確認質問の新規廃止と経過措置を定め、有料の追加質問とは別のものと分かる（#1883）", () => {
  const six = article(6);
  const items = articleItems(6);
  expect(items[3]).toContain("回答が返却された後は、無料の確認質問は新たに送れません。変更前にすでに送られていた確認質問については、担当のコーチは、確認質問から7日以内に1回だけ補足を返せます。期限までに補足が届かなければ、やりとりは終了します。");
  expect(items[3]).toContain("第7項の追加質問（有料の商品で、販売を終了したもの）とは別のものです。");
  expect(items[6]).toContain("購入した追加質問の回答への確認・補足はありません）。追加質問の文章の保存条件は、");
  // 本体 #1470 F-12：消去の扱いはプライバシーポリシー第3条と同じ（リンク付き）。
  expect(items[6]).toContain('href="/privacy?document=ja"');
  expect(items[6]).toContain("</a>第3条のとおりです。この項の追加質問は、第4項の経過措置の対象となる確認質問とは別のものです。");
  expect(six).not.toContain("。回答への確認・補足はありません");
  expect(six).toContain("(6) 変更前にすでに送られていた確認質問への補足（第4項の経過措置）は、プレミアムにも同じように適用されます。新たな確認質問は送れません。");
  expect(article(7)).toContain("変更前にすでに送られていた確認質問（第6条第4項の経過措置）については、コーチは期限内に補足を1回返します。補足の報酬は、その依頼の報酬に含まれます。");
});

// 本体 #1321（監査 A-1／E-1）：継続プランは提供しておらず、第8条・第9条は終了前に成立した契約だけに適用する注記を付けて残す。
it("第8条・第9条に継続プランの提供終了と経過措置の注記がある（#1321）", () => {
  const eight = article(8);
  const nine = article(9);
  expect(eight).toContain("<p>継続プランは現在提供しておらず、新規の申込みは受け付けていません。継続プランの追加相談も販売を終了しました。この条は、提供終了前に成立した契約と購入済みの追加相談に限り適用します。</p>");
  expect(nine).toContain("<p>継続プランは現在提供しておらず、新規の申込みは受け付けていません。この条は、継続プランの提供を終了する前に成立した契約に伴う精算に限り適用します。</p>");
  // 第9条の注記は項目リストの前に置く。
  expect(nine.indexOf("継続プランは現在提供しておらず")).toBeLessThan(nine.indexOf("<ol"));
});

it("#1438: 第6条冒頭に、海外単発の回答期限も国内と同じで第3項の期限と自動終了を適用することを書き添える", () => {
  const six = article(6);
  // 既存の冒頭文はそのまま残し、その後に独立した一文として続ける。
  expect(six).toContain("変更前にすでに送られた確認質問への補足については、海外コーチが担当するスタンダードにも第4項の経過措置が適用されます。海外コーチによるスタンダードの単発の回答期限も国内コーチと同じで、第3項の期限と自動終了の定めを適用します。</p>");
  expect(six).not.toContain("目安とし、第3項の期限と自動終了の定めは適用しません");
});

it("#1311 B-6: 第6条第2項とプレミアム(2)の末尾に、料金の下限500円を書き添える", () => {
  const items = articleItems(6);
  expect(items[1]).toContain("料金・キャンセル・返金は運営者が責任を負い、運営者が対応します。コーチが設定できる料金の下限は500円です。");
  const six = article(6);
  expect(six).toContain("申込みの後に料金が変わっても、その申込みの料金は申込みの時の額のままです。コーチが設定できる料金の下限は500円です。価格申請の承認・却下の期限と理由の通知は、スタンダードの料金（第2項）と同じとします。</li>"); // 本体 #1650 でプレミアム(2)の末尾に価格申請の定めを追加
  // スタンダードとプレミアムの2か所だけ。
  expect(six.split("コーチが設定できる料金の下限は500円です。").length - 1).toBe(2);
});

// 本体 #1574 T1＋US配線 A03：申込み対象は居住国申告に基づく対象地域とし、
// 日本居住者の日本発行条件と米国居住者の発行国条件を確認する。段落は第2条第1段落の直後。
it("A03: 第2条に対象地域とカード発行国条件の段落が出て、米国向け文書へリンクする", () => {
  const html = renderToStaticMarkup(<TermsPage />);
  const paragraph = "スタンダードとプレミアムの申込みは、居住国を申告し、対象地域（日本、またはWA・CT・NV・AK・COの5州を除く米国45州とワシントンDC。この5州に居住する方の申込みは、現在受け付けていません）に居住する方を対象とします。日本に居住する方のお支払いに使えるのは日本で発行されたクレジットカード（Apple Pay・Google Payで使う場合を含みます）のみで、日本国外で発行されたカードでの申込みは受け付けません。そのカードで申込みがあった場合は、代金の確保を取り消し、決済が確定している場合は全額を返金します。米国に居住する方が使うカードの発行国に制限はありません。対象外の申込みであることが回答の提供前に分かった場合も、申込みを受け付けず、代金の確保を取り消します（決済が確定している場合は全額を返金します）。";
  expect(html).toContain(paragraph);
  expect(html).not.toContain("日本人の方のみ");
  // 本体 #2135：米国ON前の開始前文面を残さない。
  expect(html).not.toContain("受付を開始した場合は");
  expect(html).not.toContain("受付を開始するまでは");
  expect(html.indexOf(paragraph)).toBeLessThan(html.indexOf("今後の紹介ページに書かれた機能は提供予定の説明です。"));
  expect(html).toContain('href="/legal/us-terms"');
  expect(html).toContain('href="/legal/us-privacy"');
  expect(html).toContain('href="/legal/consumer-health-data-privacy"');
  expect(documentConsentVersions.terms).toBe("terms-2026-12-23c");
});

// 本体 #1583：第7条に国内コーチの非専属・辞退自由・受付切替自由を明記する。
it("#1583: 第7条に非専属・辞退自由・受付切替自由の段落が出る", () => {
  const text = article(7);
  expect(text).toContain("コーチは、本サービス以外の指導その他の業務を行うことができます（第6条に定める、本サービスで知り合った相手との直接取引の禁止は除きます）。コーチは個別の依頼を辞退することができ、辞退したことにより不利益な扱いを受けることはありません。受付の開始・停止はコーチが自由に切り替えることができます。");
});

// 本体 #1597 T1・T6：児童安全の開示例外と英訳、版。
it("#1597 T1: 第7条の守秘義務に児童安全の開示例外があり英訳が存在する", () => {
  const text = article(7);
  expect(text).toContain("未成年への虐待・ネグレクト・性的被害の疑いを知った場合に、当局への通報・通告と運営への通知を行うことは、この守秘義務に違反しません。通報・通告は運営の返信を待たずに行ってください（運営への通知は並行して行ってください）。");
  const key = "ただし、未成年への虐待・ネグレクト・性的被害の疑いを知った場合に、当局への通報・通告と運営への通知を行うことは、この守秘義務に違反しません。通報・通告は運営の返信を待たずに行ってください（運営への通知は並行して行ってください）。";
  expect(en[key]).toContain("not a breach of this duty of confidentiality");
  expect(en[key]).toContain("without waiting for the operator");
  expect(documentConsentVersions.terms).toBe("terms-2026-12-23c");
});

// 本体 #1650 T1：停止・取消の事由と通知・弁明手続（第14条）と報酬保留の範囲（第7条6号）。
it("#1650 T1: 第14条に停止事由の列挙と通知・弁明手続が出る", () => {
  const text = article(14);
  expect(text).toContain("コーチの承認の取消しと活動の停止は、次に挙げる事由がある場合に限ります。経歴・実績・資格の偽装、他人の写真やアカウントの無断使用、利用者の動画・個人情報の目的外利用・外部保存・第三者への開示、本サービスで知り合った相手との直接取引の勧誘や私的な連絡先の交換、侮辱・差別・脅迫・嫌がらせ、未成年者の安全に関する規約違反、不正アクセス・システムの妨害、その他重大な規約違反または法令違反です。");
  expect(text).toContain("個別依頼の辞退、受付の停止、価格申請の内容は、承認の取消しや活動の停止の事由になりません。");
  expect(text).toContain("緊急の場合は、事前の通知なくコーチとしての活動を停止できます。その場合も、停止の後速やかに理由を通知し、コーチは通知から14日以内に異議を申し立てることができます。運営者は再審査し、結果を通知します。停止の理由がないと判断した場合は停止を解除します。");
  expect(text).toContain("緊急でない場合は、理由を示して事前に通知し、7日間の弁明期間を置いてから承認の取消しや活動の停止を決めます。弁明期間中は承認の取消しや活動の停止を行いません。");
  expect(article(7)).toContain("報酬の支払いの保留は、停止の理由となった安全の確認等に必要な範囲に限り、保留する場合は理由と支払いの見込みをコーチに通知します。");
});

// 本体 #1650 T2：特集掲載・並び順の基準（第5条末尾）。
it("#1650 T2: 第5条に特集掲載と並び順の基準が出る", () => {
  const text = article(5);
  expect(text).toContain("コーチの公開（特集ページへの掲載を含みます）は、プロフィール（名前・担当種目・記録・成績や指導経験・顔写真・SNS等）が揃い、価格が承認されたコーチについて行います。");
  expect(text).toContain("報酬の受け取り口座の登録は公開の条件ではありません。国内コーチは、受け取り口座の登録が済むまで新規の受付を開始できず、その間は受付停止中として表示します。");
  expect(text).not.toContain("報酬の受け取り口座が登録されたコーチについて行います");
  expect(text).toContain("特集ページの並び順は運営者が指定する順とします。");
  expect(text).not.toContain("初期表示は時間ごとに交代します");
  expect(text).toContain("個別依頼の辞退回数、受付率、返却率は、掲載の有無と並び順の判定に使いません。");
  expect(text).toContain("特集から外す場合は原則として事前に理由を通知します。プロフィールの不備、活動停止、登録終了に伴う場合は事後通知で足ります。");
});

// 本体 #1650 T3：価格申請の7日以内回答・理由付き却下（第6条2項とプレミアム料金の項）。
it("#1650 T3: 第6条に価格申請の期限と却下理由の通知が出る", () => {
  const text = article(6);
  expect(text).toContain("運営者は、コーチの価格申請を受けてから7日以内に承認または却下を決め、却下する場合は理由をコーチに通知します。却下の理由は、料金の下限を満たさない場合、表示内容と整合しない場合、法令・決済事業者の審査に照らして問題がある場合などに限ります。却下されてもコーチは再申請でき、却下自体により不利益な扱いを受けることはありません。");
  expect(text).toContain("価格申請の承認・却下の期限と理由の通知は、スタンダードの料金（第2項）と同じとします。");
});

// 本体 #1810：日本語規約内の折りたたみ部分英訳は置かず、英語表示時の要約と動画保持英訳に寄せる。
it("#1810: 規約に折りたたみ部分英訳を出さない", () => {
  const html = renderToStaticMarkup(<TermsPage />);
  expect(html).not.toContain("English translation of coaching text terms");
});

it("規約変更は通知＋継続利用で同意とみなす（#1864）", () => {
  const text = renderToStaticMarkup(<TermsPage />);
  expect(text).toContain("サービス上のお知らせで通知します");
  expect(text).toContain("利用を継続した場合は、変更後の規約に同意したものとみなします");
  expect(text).not.toContain("改めて同意を求めます");
});

it("回答が医療上の診断・治療・リハビリの指示ではないこと、コーチが医療判断をしないことを明記する（穴調査 11-4）", () => {
  const html = renderToStaticMarkup(<TermsPage />);
  expect(html).toContain("医療上の診断・治療・リハビリテーションの指示ではありません");
  expect(html).toContain("ケガや痛みがあるときは、医療機関に相談してください。");
  expect(html).toContain("コーチは、回答・やりとりの中で、医療上の診断・治療・リハビリテーションの指示をしません。");
});

// 本体 #2103：責任限定（第16条の上限・例外・集計、第6条の助言実施の自己責任、附則の経過措置）。
it("#2103: 第16条に定価基準の賠償上限と例外・集計・弁護士費用・漏洩・返金の定めがある", () => {
  const a16 = article(16);
  expect(a16).toContain("賠償額は、その損害の原因となった申込み1件の定価を上限とします。");
  expect(a16).toContain("クーポン・紹介割引等の割引を適用する前の申込み料金（消費税込みの表示額）");
  expect(a16).toContain("無料・全額割引の申込みの場合でも、上限は割引前の定価とし、実際に支払った額まで下がったり、ゼロになったりはしません。");
  expect(a16).toContain("上限額は、その申込みの定価の通貨建てとし、換算はしません。");
  expect(a16).toContain("同一の申込みに起因する複数の請求は合算してその申込みの定価を上限とし、異なる申込みに起因する請求は申込みごとに上限を適用して、申込みをまたいで合算しません。");
  expect(a16).toContain("継続プラン（現在は提供しておらず、提供終了前に成立した契約に限ります）の場合は課金期間1期分を1単位とし、その期間に発生した事由に起因する請求の上限は、その期間の定価");
  // 特別損害の除外と法令上の権利は弱めず、死亡・身体傷害等は上限・除外の対象外。
  expect(a16).toContain("故意または重大な過失がある場合を除き、逸失利益などの特別な損害は賠償しません。");
  expect(a16).toContain("次の損害・請求には、上記の金額上限も特別な損害の賠償除外も適用しません。(1) 死亡・身体傷害に起因する損害、(2) 運営の故意または重大な過失による損害、(3) 法定損害賠償請求（プライバシー法上の法定損害賠償請求を含みます）、(4) 法令で制限できない責任に基づく請求。");
  expect(a16).toContain("法令で認められる利用者の権利を制限するものではありません。");
  expect(a16).toContain("弁護士費用は原則として上限の内側とします。ただし、死亡・身体傷害に起因する請求、法定損害賠償請求に付随する弁護士費用、および法令で制限できない弁護士費用は上限の対象外とします。");
  expect(a16).toContain("データ漏洩に起因する通常過失の損害賠償請求のうち、法定損害賠償請求でないものは上限の内側とします。ただし、漏洩時の通知・当局への報告・開示や削除の請求への対応など、法令上の対応義務自体は、上限や賠償除外によって制限しません。");
  expect(a16).toContain("本条の上限は損害賠償の上限であり、返金条件に基づく返金義務そのものを減らすものではありません。返金を受けた額と同一の損害について、重ねて損害賠償を受けることはできません。");
  // 全面免責にはしない（海外コーチ規約第12条(a)と矛盾させない）。
  const html = renderToStaticMarkup(<TermsPage />);
  expect(html).not.toContain("一切の責任を負いません");
  expect(html).not.toContain("一切責任を負わない");
  // 第17条の分離可能性は弱めていない。
  expect(article(17)).toContain("一部の条項が無効でも、残りの条項は有効です。");
});

it("#2103: 第6条に助言実施の自己責任（体調と判断・痛み時は中止・未成年は保護者）がある", () => {
  const a6 = article(6);
  expect(a6).toContain("スタンダードおよびプレミアムの回答に含まれる助言を実際に練習に取り入れるかどうかは、利用者自身の体調と判断で決めてください。");
  expect(a6).toContain("痛みや異常があるときは、助言に従って練習を続けず、練習を中止して医療機関に相談してください。");
  expect(a6).toContain("未成年者が利用する場合は、保護者が助言を取り入れるかどうかを判断し、練習を見守ってください。");
});

it("#2103: 附則に効力発生日・経過措置・旧版の責任条項があり、版と最終更新日が揃う", () => {
  const html = renderToStaticMarkup(<TermsPage />);
  expect(html).toContain("最終更新日: 2026年12月23日");
  expect(html).toContain("責任限定に関する改定（第6条・第16条）および海外コーチの年齢条件に関する改定（第4条）の効力発生日: 2027年1月18日（附則）");
  const a18 = article(18);
  expect(a18).toContain("2027年1月18日午前0時（日本時間）に効力を生じます。効力発生日は、最終更新日（2026年12月23日）とは別の日です。");
  expect(a18).toContain("効力発生日前に購入した申込みと進行中の依頼には、購入時の規約版（terms-2026-12-18）を適用し、新定めの上限を遡って適用しません。");
  expect(a18).toContain("金額上限の定めはありませんでした。");
  expect(a18).toContain("効力発生日以後に購入する新規の申込みから新定めを適用します。継続プラン（現在は提供しておらず、提供終了前に成立した契約に限ります）は、効力発生日以後に開始する課金期間から新定めを適用します。");
  expect(a18).toContain("本版への同意が記録されている場合でも、効力発生日前に購入した申込みについては、本附則により購入時版の責任に関する定めを適用します。");
  expect(a18).toContain("第4条第4項の海外コーチの年齢条件に関する定め");
  expect(a18).toContain("未成年者と海外コーチの間の購入は成立していません。そのため、この改定により既存の購入や進行中の依頼が影響を受けることはありません。");
  expect(documentConsentVersions.terms).toBe("terms-2026-12-23c");
  expect(documentConsentVersions.guidelines).toBe("guidelines-2026-12-23");
  expect(documentConsentVersions.privacy).toBe("privacy-2026-12-23");
});

it("第7条末尾に書面交付、相談窓口と申出を理由とする不利益取扱いの禁止を示す", () => {
  const seven = article(7);
  for (const text of [
    "依頼詳細画面の「取引条件」", "電磁的方法", "退会後も", "書面の交付を請求",
    "法令により交付が不要とされる場合を除き、遅滞なく交付",
    'href="/contact#coach"', `href="mailto:${supportEmail}"`, "業務委託に関する相談・申出",
    "直接、外部機関に申し出る", "フリーランス法第6条第3項", "公正取引委員会または中小企業庁長官",
    "取引数量の削減、取引の停止その他の不利益な取扱いをしません",
  ]) expect(seven).toContain(text);
  expect(renderToStaticMarkup(<TermsPage />)).toContain("このページへの掲載日から14日後");
});
