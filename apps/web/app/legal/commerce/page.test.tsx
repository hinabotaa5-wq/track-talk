/** @vitest-environment jsdom */
import { readFileSync } from "node:fs";
import path from "node:path";
import { renderToStaticMarkup } from "react-dom/server";
import { expect, it, vi } from "vitest";
import type { ReactNode } from "react";
import { showsBackButton } from "@/components/bottom-nav";
import { coachingEnabled } from "@/lib/features";
import { operatorName } from "@/lib/operator";
import CommercePage from "./page";
vi.mock("next/link", () => ({ default: ({ href, children, className }: { href: string; children: ReactNode; className?: string }) => <a href={href} className={className}>{children}</a> }));

it("コーチングのフラグが閉じていても氏名を表示し、所在地・電話番号は請求時に開示する", () => {
  expect(coachingEnabled).toBe(false);
  const html = renderToStaticMarkup(<CommercePage />);
  expect(html).toContain("特定商取引法に基づく表記");
  const page = document.createElement("template");
  page.innerHTML = html;
  const rows = new Map(Array.from(page.content.querySelectorAll("dt"), (term) => [term.textContent, term.nextElementSibling]));
  expect(rows.get("販売事業者")?.innerHTML).toBe(`TrackTalk運営者（個人）<p>${operatorName}</p>`);
  expect(rows.get("運営統括責任者")?.innerHTML).toBe(`<p>${operatorName}</p>`);
  expect(html).not.toContain("氏名は請求があれば遅滞なく開示します。");
  expect(rows.get("所在地")?.innerHTML).toBe("<p>請求があれば遅滞なく開示します。</p>");
  expect(rows.get("電話番号")?.innerHTML).toBe("<p>請求があれば遅滞なく開示します。</p>");
  expect(rows.get("開示の請求")?.lastElementChild?.textContent).toBe("所在地・電話番号を開示します。");
  expect(html).not.toContain("氏名・所在地・電話番号を開示します。");
  expect(html).toContain("mailto:tracktalk.office@gmail.com");
  expect(showsBackButton("/legal/commerce")).toBe(true);
});

it("公開文面に開発中の注記や販売を終えた追加相談を表示しない", () => {
  const html = renderToStaticMarkup(<CommercePage />);
  expect(html).not.toMatch(/たたき台|下書き|未確定|要確認|TODO|確定していません|確定後|追加相談/);
  // T3：価格はコーチごとに異なり、表示場所を示す。固定額・一律の断言は載せない（#1058）。
  expect(html).toContain("<p>スタンダードの価格（1回・税込）はコーチごとに異なります。各コーチのページと申込画面に表示します。</p>");
  expect(html).not.toContain("スタンダード 1回 1,000円");
  expect(html).not.toContain("どのコーチを選んでも同じ");
  // チケットは販売終了（本体 #1031）。価格は載せず、発行済みのチケットが有効期限まで使えることを書く。
  expect(html).not.toContain("スタンダードのチケット 6枚 5,000円（税込）");
  expect(html).toContain("スタンダードのチケットは販売を終了しました。発行済みのチケットは、購入時（特典チケットは付与時）の条件のとおり、有効期限まで利用できます。販売の終了前に購入したチケット（6枚）の有効期限は決済完了の日時から6か月");
  expect(html).toContain("紹介特典の¥1,000クーポンを使う場合は、選んだコーチのスタンダード1回の価格（表示価格）から1,000円を割り引いた額をお支払いいただきます。");
  expect(html).toContain("クーポンは3,000円以上の申込みで使えます。分割前に付与された¥2,000クーポンは、発行時の条件のまま有効期限まで使えます。クーポンを使って申し込んだ分は、紹介の人数には数えません。");
  expect(html).not.toContain("（1回 500円（税込））");
  // 追加質問は販売終了（本体 #984）。販売終了前に購入した分の価格・支払時期・提供時期・返金だけを残す。
  expect(html).toContain("スタンダードの追加質問は販売を終了しました。");
  expect(html).not.toContain("スタンダードの追加質問 1回 500円（税込）");
  expect(html).not.toContain("1回まで購入でき");
  expect(html).toContain("販売の終了前に購入したスタンダードの追加質問は、申込みの時に1回分の代金を決済済みです。");
  expect(html).toContain("受諾は支払いから24時間以内、回答は受諾から12時間以内です。");
  expect(html).toContain("コーチの辞退・未回答の期限切れの場合は全額返金し");
  // 支払方法の欄は今使える方法だけ（PayPay は載せず、対応予定の案内も入れない）。
  expect(html).toContain("<p>クレジットカード（Apple Pay・Google Pay を含む）。1回ごとのお支払いです。</p>");
  expect(html).not.toContain("、PayPay。");
  expect(html).not.toContain("対応予定");
  // 支払時期・キャンセル・返金の欄にも PayPay の条件文を残さない（支払方法がカードのみのため）。
  expect(html).not.toContain("PayPay");
  expect(html).not.toContain("購入の時に6枚分の代金をまとめて決済します。");
  expect(html).toContain("販売の終了前に購入したスタンダードのチケットは、購入の時に代金を決済済みです。");
  expect(html).toContain("コーチが対応を始める前は依頼画面からキャンセルできます。");
  expect(html).toContain("スタンダードの契約は申込み時に成立し");
  expect(html).toContain("コーチの対応中一覧に表示された時刻から48時間以内");
  // チケットの条件（先払い・6枚一括・有効期限・原則払戻し不可と例外・本人限定。本体 #569）。
  expect(html).toContain("有効期限は決済完了の日時から6か月");
  expect(html).toContain("購入者の都合による払戻しを原則として行いません");
  expect(html).toContain("運営者がスタンダードの提供を終了したとき");
  expect(html).toContain("購入した本人だけが使え、譲渡はできません");
  // 例外4項目の箇条書きと払戻額の計算（購入金額 ÷ 6 × 未使用枚数、四捨五入。本体 #572）。
  expect(html).toContain("（1）運営者がスタンダードの提供を終了したとき");
  expect(html).toContain("（2）法令に基づき契約の取消し・解除ができるとき");
  expect(html).toContain("（3）運営者またはコーチの責めに帰すべき事由によってスタンダードを受けられなかったとき");
  expect(html).toContain("（4）運営者またはコーチの都合により有効期限内にスタンダードを受けられなかったチケットは、失効後であっても");
  // 計算式は（1）の提供終了にだけかかり、（3）（4）の運営・コーチ都合は1,000円（利用規約第6条第5項。本体 #715）。
  expect(html).toContain("終了の時点で未使用のチケット（有効期限にかかわらず）について、購入金額を6で割った額に未使用の枚数を掛けた額（1円未満の端数は四捨五入します）を払い戻します");
  // T4：チケット払戻しの1,000円は不変（言い方だけ「チケット1枚分の額」に。#1058）。
  expect(html).toContain("チケット1枚分の額（1,000円）に相当する額を返金します");
  expect(html).not.toContain("スタンダードの1回分の価格（1,000円）");
  expect(html).toContain("購入金額を6で割って計算するのは（1）の場合だけで、（3）と（4）の返金はこの計算によらず、受けられなかったスタンダード1回（チケット1枚）につき1,000円です");
  expect(html).toContain("返金は購入時の支払方法への返金を原則としますが、返金の合計額が購入時の決済額を超えるときは、その決済で返金できる額までを購入時の支払方法で返金し、超える分は運営者が別途指定する方法（銀行振込など）で支払います（お問い合わせで案内します）。");
  expect(html).not.toContain("払戻しの額は購入金額を6で割った額");
  // 「チケットを戻す」は依頼終了時の1枚返還の場面に限り、購入チケットの払戻し額とは混ぜない。
  expect(html).not.toContain("チケットを戻すか");
  expect(html).toContain("申し込んだ依頼が終了したときに確保した1枚を戻す扱いは、この欄の上の段落のとおりで、ここでいう払戻しとは別のものです");
  expect(html).not.toContain("切り捨てます");
  expect(html).not.toContain("一切");
  expect(html).not.toContain("いかなる理由があっても");
  expect(html).not.toContain("添削・追加相談が返却された時に確定");
  // 内容確認のための差し戻しの例外（再提出から24時間・再提出がないときの終了と返金）。
  expect(html).toContain("再提出から48時間後が新しい返却期限です");
  expect(html).toContain("差し戻しの間は代金の確保の取消しや返金はしません");
  expect(html).toContain("差し戻しから24時間以内（夜間も含めて数えます）に再提出がなかった場合、申込みは終了し");
  expect(html).toContain("着手後は利用者都合でキャンセルできません");
  expect(html).toContain("コーチは理由を示して期限内に依頼を返却できます");
  expect(html).toContain("クレジットカードは代金の確保を取り消し、チケットは確保した1枚を、クーポンは使ったクーポンを戻します");
  // 本体 #1453 T10：クーポンは ¥2,000・申込金額 ¥3,000 以上だけ。旧額面・旧条件を残さない。
  expect(html).toContain("クーポンは3,000円以上の申込みで使えます。");
  expect(html).not.toContain("¥500クーポン");
  expect(html).not.toContain("500円以上の申込みで使えます");
  expect(html).toContain("チケットの有効期限を過ぎてから依頼が終了したときは、戻るチケットは失効します");
  expect(html).toContain("有効期限内にスタンダードを受けられなかった場合の失効後の返金は、利用規約第6条第5項（4）のとおりです");
});

it("海外コーチ プレミアム（パイロット）の分を表示する（#539、#1007、#1119）", () => {
  const html = renderToStaticMarkup(<CommercePage />);
  expect(html).toContain("運営者が販売する「海外コーチ プレミアム（パイロット）」についての表記です。");
  // 海外プレミアムの提供内容は #1119（運営者決定 2026-11-28）の合計最大6本・テーマ別グループ・グループごとの回答＋全体のまとめ。
  // 価格は #1119 の「不変（1件 20,000円）」を 2026-12-03 の運営者決定（パイロットも申請制）で置き換え、コーチごとに異なる表記にした（本体 #1148）。
  expect(html).toContain("海外コーチ プレミアム（パイロット）の価格（1件・税込）はコーチごとに異なります。お申込みの前に、担当コーチの価格を運営者が案内します。動画をテーマごとにグループに分けて、合計最大6本までまとめて送り、コーチがグループごとの回答と全体のまとめを回答します。");
  expect(html).not.toContain("動画最大10本");
  expect(html).not.toContain("総括1回");
  for (const old of ["60,000円", "月20本", "1ヶ月コーチング", "22,000円", "その1ヶ月分の料金の返金はなく", "案内した開始日から1ヶ月間"]) expect(html).not.toContain(old);
  expect(html).toContain("海外コーチ プレミアム（パイロット）もインターネットの通信料は利用者の負担です。");
  expect(html).toContain("海外コーチ プレミアム（パイロット）はクレジットカード（決済リンク経由。1回ごとのお支払いです）。");
  expect(html).toContain("海外コーチ プレミアム（パイロット）はお申込み（決済リンクでのお支払い）の時に決済が完了します。");
  // 提供時期・返金は #1007 から引き継ぎ、提供内容だけを #1119 の6本・グループ制に更新。
  expect(html).toContain("海外コーチ プレミアム（パイロット）は、お支払いの確認後、運営者があなたの動画（合計最大6本・テーマごとのグループ分けのまま）と相談内容を担当コーチへ送り、グループごとの回答と全体のまとめを提供します。回答までの期間はお申込みの前に案内します。");
  expect(html).toContain("海外コーチ プレミアム（パイロット）は、回答が提供される前であれば、お問い合わせから取り消すことができ、その場合は全額を返金します。コーチ側の事情で回答が提供できなかった場合も、全額を返金します。回答が提供された後は、利用者の都合による返金はできません。");
  // 海外は運営者が販売者・契約当事者で、利用規約第8条（国内コーチの継続プラン）の当事者・返金の定めは適用しない（#718）。
  expect(html).toContain("日本国外に住むコーチ（海外コーチ）が指導し、運営者が販売者・契約の当事者になります");
  expect(html).toContain("利用規約第8条（継続プランの契約と代金の受け取り）の契約の当事者・返金・途中で終える場合の定めは適用せず");
  expect(html).toContain("日本国内に住むコーチが出す継続プラン（1ヶ月の継続サポート）はコーチが販売者になる");
});

it("海外コーチ スタンダード（パイロット）の分を表示する（追加質問・チケット・PayPay は載せない）", () => {
  const html = renderToStaticMarkup(<CommercePage />);
  expect(html).toContain("運営者が販売する「海外コーチ スタンダード（パイロット）」についての表記です。");
  expect(html).not.toContain("単発動画添削（パイロット）");
  expect(html).toContain("利用規約第6条冒頭の定めにより、海外コーチによる単発の価格その他の条件は、このページと購入時の個別の案内で示します。有料の追加質問は付きません。お申込みは決済リンク経由で受け付け、チケットは使えません。");
  expect(html).toContain("海外コーチ スタンダード（パイロット）の価格（1回・税込）はコーチごとに異なります。お申込みの前に、担当コーチの価格を運営者が案内します。動画1本への回答1回分です。");
  expect(html).not.toContain("海外コーチ スタンダード（パイロット）は 1回 2,000円");
  expect(html).toContain("海外コーチ スタンダード（パイロット）もインターネットの通信料は利用者の負担です。");
  expect(html).toContain("海外コーチ スタンダード（パイロット）はクレジットカード（決済リンク経由。1回ごとのお支払いです）。");
  expect(html).toContain("海外コーチ スタンダード（パイロット）はお申込み（決済リンクでのお支払い）の時に決済が完了します。");
  expect(html).toContain("コーチの対応中一覧に表示されてから48時間以内に回答を返却します");
  expect(html).toContain("海外コーチ スタンダード（パイロット）は、回答が提供される前であれば、お問い合わせから取り消すことができ、その場合は全額を返金します。コーチ側の事情で回答が提供できなかった場合も、全額を返金します。回答が提供された後は、利用者の都合による返金はできません。");
  // スタンダード（単発）分の段落は、各 Row で海外プレミアム分の段落の直後に置く。
  expect(html.indexOf("海外コーチ スタンダード（パイロット）の価格（1回・税込）はコーチごとに異なります")).toBeGreaterThan(html.indexOf("海外コーチ プレミアム（パイロット）の価格（1件・税込）はコーチごとに異なります"));
  expect(html.indexOf("海外コーチ プレミアム（パイロット）の価格（1件・税込）はコーチごとに異なります")).toBeGreaterThan(-1);
  expect(html.indexOf("運営者が販売する「海外コーチ スタンダード（パイロット）」")).toBeGreaterThan(html.indexOf("運営者が販売する「海外コーチ プレミアム（パイロット）」"));
  const single = html.slice(html.indexOf("運営者が販売する「海外コーチ スタンダード（パイロット）」"));
  expect(single).not.toContain("PayPay");
});

it("海外コーチ プレミアム（パイロット）の冒頭段落に開始済みの注記を表示する", () => {
  const page = document.createElement("template");
  page.innerHTML = renderToStaticMarkup(<CommercePage />);
  const premium = Array.from(page.content.querySelectorAll("p")).find((paragraph) =>
    paragraph.textContent?.startsWith("運営者が販売する「海外コーチ プレミアム（パイロット）」についての表記です。"),
  );
  // 開始の記述は残し、受付停止がありうる旨の注記を続ける（本体 #1489、M-095）。
  expect(premium?.textContent).toMatch(/このパイロットは、始めています。なお、コーチによっては、受付を停止している場合があります。$/);
});

it("本体 #1489（M-095）：海外コーチ スタンダード（パイロット）の冒頭段落も、開始の記述に受付停止の注記を続ける", () => {
  const page = document.createElement("template");
  page.innerHTML = renderToStaticMarkup(<CommercePage />);
  const standard = Array.from(page.content.querySelectorAll("p")).find((paragraph) =>
    paragraph.textContent?.startsWith("運営者が販売する「海外コーチ スタンダード（パイロット）」についての表記です。"),
  );
  expect(standard?.textContent).toMatch(/このパイロットは、始めています。なお、コーチによっては、受付を停止している場合があります。$/);
});

it("販売価格の行に海外パイロット2種の為替見直しの注記を独立した段落で表示する", () => {
  const page = document.createElement("template");
  page.innerHTML = renderToStaticMarkup(<CommercePage />);
  const price = Array.from(page.content.querySelectorAll("dt")).find((term) =>
    term.textContent === "販売価格",
  );
  const paragraphs = Array.from(price?.parentElement?.querySelectorAll("dd > p") ?? []);
  expect(paragraphs.map((paragraph) => paragraph.textContent)).toContain(
    "海外コーチ プレミアム（パイロット）と海外コーチ スタンダード（パイロット）の価格は、為替相場の変動により、見直すことがあります。",
  );
});

// 本体 #1148：海外パイロットも申請制（運営者決定 2026-12-03）。固定額の表記が残っていない。
it("海外パイロットの固定額（1件 20,000円・1回 10,000円）が残っていない（#1148）", () => {
  const html = renderToStaticMarkup(<CommercePage />);
  expect(html).not.toContain("1件 20,000円");
  expect(html).not.toContain("1回 10,000円");
});

// 別言語の API 定数とのずれを検出する。スタンダードはコーチごとの価格なので固定額を載せず（本体 #1058）、
// クーポンの額面だけ API と突き合わせる。チケットは販売終了のため価格を載せない（本体 #1031）。
it("クーポンの額面を API に一致させ、スタンダードの固定額は載せない", () => {
  const api = path.resolve(process.cwd(), "../api");
  const review = readFileSync(path.join(api, "internal/httpx/review_payment.go"), "utf8");
  const coupon = readFileSync(path.join(api, "internal/httpx/coaching_coupon.go"), "utf8");
  const html = renderToStaticMarkup(<CommercePage />);
  const price = review.match(/const reviewPriceYen int32 = (\d+)/);
  expect(price).not.toBeNull();
  expect(html).not.toContain(`スタンダード 1回 ${Number(price![1]).toLocaleString("ja-JP")}円`);
  const amount = coupon.match(/const referralCouponYen int32 = (\d+)/);
  expect(amount).not.toBeNull();
  expect(html).toContain(`価格（表示価格）から${Number(amount![1]).toLocaleString("ja-JP")}円を割り引いた額をお支払いいただきます。`);
  expect(html).not.toContain(`（1回 ${(Number(price![1]) - Number(amount![1])).toLocaleString("ja-JP")}円（税込））`);
  expect(html).not.toMatch(/チケット\s*6枚\s*[\d,]+円/);
});

// 本体 #1091：添削項目・見本動画（#1086）に合わせ、役務の内容を表記する。価格まわりは変えない。
it("T2・T5: 役務の内容は表示項目で申込み時の表示が適用され、見本動画は参考表示。価格まわりの行は従来どおり", () => {
  const html = renderToStaticMarkup(<CommercePage />);
  expect(html).toContain(">役務の内容</dt>");
  expect(html).toContain("<p>スタンダードの回答の内容は、各コーチのページと申込画面に表示する項目（全コーチに共通の項目と、そのコーチが追加した項目）です。申込みの時に表示されていた項目が、その申込みに適用されます。申込みの後に項目が変わっても、申込み済みの依頼の回答の内容は変わりません。</p>");
  expect(html).toContain("<p>コーチのページの見本動画は、参考のための表示で、役務の内容には含まれません。</p>");
  // 項目名の一覧を静的に並べない。
  expect(html).not.toContain("おすすめのドリル");
  // 価格まわり（変更禁止）。
  expect(html).toContain("<p>スタンダードの価格（1回・税込）はコーチごとに異なります。各コーチのページと申込画面に表示します。</p>");
  expect(html).toContain("チケット1枚分の額（1,000円）");
  expect(html).toContain("購入時の価格（1回 500円（税込）、都度払いのみ）");
  expect(html).toContain("<p>海外コーチ プレミアム（パイロット）の価格（1件・税込）はコーチごとに異なります。お申込みの前に、担当コーチの価格を運営者が案内します。動画をテーマごとにグループに分けて、合計最大6本までまとめて送り、コーチがグループごとの回答と全体のまとめを回答します。</p>");
  expect(html).toContain("<p>海外コーチ スタンダード（パイロット）の価格（1回・税込）はコーチごとに異なります。お申込みの前に、担当コーチの価格を運営者が案内します。動画1本への回答1回分です。</p>");
});

// 本体 #1098：運営者が販売する「プレミアム」（本体 #1053）の表記。商品名は「プレミアム」とし、「国内」の仕切りは出さない（補足 7232491277）。
it("T1: プレミアムの対象説明があり、海外コーチ プレミアム（パイロット）と区別できる", () => {
  const html = renderToStaticMarkup(<CommercePage />);
  expect(html).toContain("運営者が販売する「プレミアム」についての表記です。海外コーチを対象とするパイロット運用の商品は、別途「海外コーチ プレミアム（パイロット）」に記載します。");
  expect(html).not.toContain("国内プレミアム");
  // スタンダードの説明の後、海外コーチ プレミアム（パイロット）の説明の前に並べる。
  const premium = html.indexOf("運営者が販売する「プレミアム」");
  expect(premium).toBeGreaterThan(html.indexOf("運営者が販売する「スタンダード"));
  expect(premium).toBeLessThan(html.indexOf("運営者が販売する「海外コーチ プレミアム（パイロット）」"));
});

it("T2: プレミアムの価格はコーチごとに異なり、表示場所を示す。固定額は載せない", () => {
  const html = renderToStaticMarkup(<CommercePage />);
  const p = "<p>プレミアムの価格（1回・税込）はコーチごとに異なります。各コーチのページと申込画面に表示します。</p>";
  expect(html).toContain(p);
  expect(p).not.toMatch(/[\d,]+円/);
  expect(html).not.toMatch(/<p>プレミアム[^<]*\d[\d,]*円/);
});

it("T3: プレミアムの役務の内容・提供時期は再設計後の仕様（グループ・合計最大6本・まとめ・48時間以内）", () => {
  const html = renderToStaticMarkup(<CommercePage />);
  const content = "<p>プレミアムでは、動画をテーマごとにグループに分けて、合計最大6本までまとめて送れます。グループごとに、何を意識して取り組んでいるか・何が目的か・何を見てほしいかを書けます。コーチは、グループごとの回答と、全体の「まとめ」を返却します。</p>";
  expect(html).toContain(content);
  for (const word of ["合計最大6本", "グループ", "まとめ"]) expect(content).toContain(word);
  const timing = "<p>プレミアムの契約は申込み時に成立し、受付中のコーチが担当します。決済を確認した依頼がコーチの対応中一覧に表示された時刻から48時間以内に、グループごとの回答とまとめを返却します。夜間も含めて数えます。補足のため再提出した場合は、再提出から48時間後が新しい返却期限です。</p>";
  expect(html).toContain(timing);
  expect(timing).toContain("48時間以内");
  // 旧仕様（固定5枠・最大10本）はプレミアムの段落に書かない。
  expect(html).not.toMatch(/<p>プレミアム[^<]*(10本|5枠)/);
});

// 支払・返金はプレミアム申込の実装（premium.go の createPremiumReviewRequest → スタンダードと同じ checkout（card・capture manual）、
// submitPremiumReviewResponse → captureReturnedReview、キャンセル・期限切れ・返却・差し戻しは plan を問わない共通の処理）のとおり。
it("T4: プレミアムの支払方法・支払時期・キャンセル・返金はスタンダードのカード払いと同じ扱いで書く", () => {
  const html = renderToStaticMarkup(<CommercePage />);
  expect(html).toContain("<p>プレミアムもインターネットの通信料は利用者の負担です。</p>");
  expect(html).toContain("<p>プレミアムもクレジットカード（Apple Pay・Google Pay を含む）。1回ごとのお支払いです。チケットは使えません。</p>");
  expect(html).toContain("<p>プレミアムのクレジットカード払いは、申込みの時に代金を確保し、回答（グループごとの回答とまとめ）が返却された時に確定します。</p>");
  expect(html).toContain("<p>プレミアムのキャンセル・返金は、スタンダードのクレジットカード払いと同じ扱いです。コーチが対応を始める前は依頼画面からキャンセルできます。着手後は利用者都合でキャンセルできません。期限までに回答が返らなかった場合、コーチが理由を示して依頼を返却した場合、差し戻しから24時間以内（夜間も含めて数えます）に再提出がなかった場合は、申込みは終了します。これらの場合は代金の確保を取り消し、代金はお支払いいただきません。差し戻しの間は代金の確保の取消しはしません。終了した依頼は別のコーチには回りません。</p>");
  // 各欄で、プレミアムの段落は海外コーチ プレミアム（パイロット）の段落の前に置く。
  for (const [mine, pilot] of [
    ["<p>プレミアムの価格", "<p>海外コーチ プレミアム（パイロット）の価格（1件・税込）"],
    ["<p>プレミアムもクレジットカード", "<p>海外コーチ プレミアム（パイロット）はクレジットカード"],
    ["<p>プレミアムのクレジットカード払い", "<p>海外コーチ プレミアム（パイロット）はお申込み"],
    ["<p>プレミアムのキャンセル", "<p>海外コーチ プレミアム（パイロット）は、回答が提供される前"],
  ]) expect(html.indexOf(mine)).toBeLessThan(html.indexOf(pilot));
});

// 本体 #1181：返却後の無料の確認質問を役務の内容に1文足す。有料の追加質問の販売終了の記載は残す。
it("役務の内容に、返却後に1回無料で質問できることを書く（#1181）", () => {
  const html = renderToStaticMarkup(<CommercePage />);
  expect(html).toContain("スタンダードとプレミアムでは、回答の返却から7日以内に1回だけ、回答について無料で質問（確認質問。自由記述で500字まで）を送れます。コーチが補足を1回返します。確認質問は代金に含まれ、販売を終了した有料の追加質問とは別のものです。");
  expect(html).toContain("スタンダードの追加質問は販売を終了しました。");
});

// 本体 #1321（監査 A-1／E-1）：冒頭の適用範囲の段落に、継続プランを提供していない旨を書く。
it("冒頭の適用範囲の段落に継続プランを提供していない旨がある（#1321）", () => {
  const html = renderToStaticMarkup(<CommercePage />);
  expect(html).toContain("各プランのページにあるコーチの表記を確認してください。継続プランは現在提供していません。");
});

// 本体 #1574 T2：支払方法の欄の最後に、対象・日本発行カードのみの段落を置く。
it("#1574 T2: 支払方法の欄に申込み対象と日本発行カードのみの段落が一字一句そのまま出る", () => {
  const html = renderToStaticMarkup(<CommercePage />);
  const paragraph = "<p>いずれも、新規の申込みは対象地域（日本、または米国向け申込みの受付開始後はWA・CT・NV・AK・COの5州を除く米国45州とワシントンDC。この5州に居住する方の申込みは、現在受け付けていません）に居住する方を対象とします。日本に居住する方のお支払いは日本で発行されたクレジットカードのみです。日本国外で発行されたカードでの申込みは受け付けず、代金の確保を取り消します（決済が確定している場合は全額返金します）。米国に居住する方が使うカードの発行国に制限はありません。</p>";
  expect(html).toContain(paragraph);
  expect(html.split(paragraph).length - 1).toBe(1);
  expect(html.indexOf("海外コーチ スタンダード（パイロット）はクレジットカード（決済リンク経由。")).toBeLessThan(html.indexOf(paragraph));
  expect(html.indexOf(paragraph)).toBeLessThan(html.indexOf("支払時期"));
});
