import { renderToStaticMarkup } from "react-dom/server";
import { expect, it } from "vitest";
import { documentConsentVersions } from "@/lib/document-consent";
import CoachPrivacyPage from "@/app/legal/coach-privacy/page";
import { PrivacyPolicy } from "./privacy-policy";
import { en } from "@/lib/i18n-en";

// 本体 #1489：文書の表示を実態に合わせる。表示だけの是正で、版は上げず、再同意も発生させない（2026-12-10 運営者決定）。
// #1515：継続プランの感覚メモ共有文2か所の削除も同旨（行われていない取り扱いの記述の是正）で、版上げ・再同意なし。

it("T1・T5：プライバシーの表示日は版 privacy-2026-12-08 に合わせ、同意の版はどれも変えない", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(html).toContain("最終更新日: 2026年12月23日");
  expect(documentConsentVersions).toEqual({ terms: "terms-2026-12-23", guidelines: "guidelines-2026-12-16b", privacy: "privacy-2026-12-23" });
});

it("T4（M-095）：プライバシー第3条は、海外コーチとのやりとりの開始の記述を残し、受付停止がありうる旨の注記を続ける（コーチ名は出さない）", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(html).toContain("言語の異なるコーチとのやりとりの翻訳と、海外コーチへの委託費の送金は、始めています。なお、コーチによっては、受付を停止している場合があります。");
  expect(html).not.toContain("Glenn");
  expect(html).not.toContain("Cravon");
});

it("T3（M-074）：コーチ向けプライバシー第6条は、翻訳（OpenAI、第5条と同じ呼び方。2026-12-23 に Anthropic から変更）と Wise 送金を使っている実態に合わせる", () => {
  const html = renderToStaticMarkup(<CoachPrivacyPage />);
  expect(html).not.toContain("not used until the overseas coach program starts");
  expect(html).toContain("The overseas coach program has started. We use OpenAI for translation as described in section 5, and we send your fees by Wise transfer.");
  // 第5条の記述（OpenAI による翻訳）と呼び方をそろえる。
  expect(html).toContain("We use OpenAI (OpenAI API, United States) for translation");
});

it("#1489 の追随：コーチ向けプライバシーの最終更新日は、本文を変えた 2026-12-17 に合わせる（本体 #1954 健康情報・翻訳の開示書き直し）（英語ページの表記のまま）", () => {
  const html = renderToStaticMarkup(<CoachPrivacyPage />);
  expect(html).toContain("Last updated: December 23, 2026");
  expect(html).not.toContain("December 6, 2026");
  expect(documentConsentVersions).toEqual({ terms: "terms-2026-12-23", guidelines: "guidelines-2026-12-16b", privacy: "privacy-2026-12-23" });
});

it("#1515：継続プランの感覚メモ共有文2か所は置かず、前後の文・表示日・同意版は変えない", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  // 第6条の句は無く、前後の文は残る。
  expect(html).not.toContain("ただし、継続プランの契約期間中は、選手が共有をやめていない感覚メモを担当コーチが見ることができます。");
  expect(html).toContain("感覚メモと競技会の記録は本人だけが見られます。");
  expect(html).toContain("種目ごとの自己ベストを更新した人数は、ログインした利用者に表示し、5人に満たない種目は表示しません。");
  // 第8条の末文は無く、直前の文で段落が終わる。
  expect(html).not.toContain("継続プランの契約期間中は、選手が共有している感覚メモ（契約開始の1ヶ月前から契約終了までのもので、選手がチェックを外したものを除きます）を担当コーチに提供します。");
  expect(html).toContain("その6個のメモを第7条の委託先の Anthropic へ送って作ります。");
  // 表示日と同意版は変えない（版上げ・再同意なし）。
  expect(html).toContain("最終更新日: 2026年12月23日");
  expect(documentConsentVersions).toEqual({ terms: "terms-2026-12-23", guidelines: "guidelines-2026-12-16b", privacy: "privacy-2026-12-23" });
});

it("T12（本体 #1577）：プライバシー本文の収集・集計・委託・海外提供の各項目に選手の識別名はなく、版は privacy-2026-12-14c", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(html).toContain("プロフィール: 種目。");
  expect(html).toContain("集計には、アカウントは含めません。");
  expect(html).toContain("過去の公開投稿が表示されている場合は、ログインしていない人や検索エンジンからも見られることがあります。お問い合わせ、通報、メールアドレスは公開しません。");
  expect(html).toContain("メールアドレスなど、あなたを特定する情報は送りません。");
  expect(html).toContain("動画の中でどの選手か、申込みのメッセージ、やりとりの文章などです。");
  expect(documentConsentVersions.privacy).toBe("privacy-2026-12-23");
});

// 本体 #1576 T5：第7条の事業者一覧の後に外部送信の節を置く。既存の条番号・記載は不変。
it("#1576 T5: 外部送信の節に両事業者の正式名称・送信情報・利用目的が出る", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(html).toContain("外部送信について");
  expect(html).toContain("本サービスでは、利用者の端末から次の事業者へ、利用者に関する情報が送信されます。");
  expect(html).toContain("Umami Software, Inc.（米国）：開いたページのアドレス（検索条件等を除きます）、参照元、ブラウザ・OS・端末の種類、画面サイズ、言語、IPアドレス（国・地域・都市の判定に使います）、操作名（初期設定の完了、検索、競技会の記録保存、通知の案内の表示と許可・不許可など）。利用目的は、画面を開いた人数と回数、機能の利用回数の計測です。人数と回数を数えるための匿名の識別子は、送信された情報をもとに事業者側で作られます。なお、コーチング画面では原則として送信しませんが、例外として、コーチングの入口ページ（/coaching）を開いたときだけ、アドレスに含まれる utm_source・utm_medium・utm_campaign の3種だけを残したアドレスを送信します。この場合に送信する項目は、サイトの識別子とホスト名、上記3種だけを残したアドレスに限ります。それ以外の検索条件やフラグメント、参照元、操作名、入力内容は送信しません。");
  expect(html).toContain("PostHog, Inc.（米国）：有効にした場合に、対象の画面の種類、操作名、端末のブラウザに保存する匿名の識別子（端末・セッション等を区別するもの）、送信日時、計測ソフトウェアの種類と版、IPアドレス（接続のために届きますが、地域の判定には使いません）。利用目的は、匿名の識別子による機能の利用、画面の移動と再訪の計測です。");
  // 事業者一覧の後・委託先の制限の前に置き、既存記載と条番号は変えない。
  expect(html.indexOf("Wise Payments Japan（日本）")).toBeLessThan(html.indexOf("外部送信について"));
  expect(html.indexOf("外部送信について")).toBeLessThan(html.indexOf("ホスティング事業者が、接続の維持のために技術上のログを各自の基準で保持することがあります。"));
  expect(html).toContain("Umami（米国。米国）: 画面を開いた人数と回数、機能の利用回数の計測。計測データは米国（オレゴン州）に保存され、6か月間保持されます");
  expect(html).toContain("PostHog（米国。米国）: 有効にした場合の、匿名の識別子による機能の利用、画面の移動と再訪の計測");
  expect(documentConsentVersions.privacy).toBe("privacy-2026-12-23");
  expect(html).toContain("最終更新日: 2026年12月23日");
});

// 本体 #1601 T-D1・T-D2：第7条「外部送信について」に5事業者を追加し、privacy 版は privacy-2026-12-13b。
it("#1601 T-D1: 外部送信の節に YouTube・Instagram・Wikimedia・Have I Been Pwned・Cloudflare Turnstile の正式名称・送信情報・利用目的が出る", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  for (const text of [
    "YouTube（Google LLC、米国）", "動画IDを含む接続先", "再生を押す前から接続します", "利用目的は、動画の表紙・プレーヤーの表示と再生です",
    "Instagram（Meta Platforms, Inc.、米国）", "投稿を特定する接続先", "利用目的は、投稿の表示です",
    "Wikimedia Foundation（Wikimedia Foundation, Inc.、米国）", "画像の接続先", "利用目的は、画像の表示です",
    "Have I Been Pwned（Pwned Passwords）", "SHA-1ハッシュの先頭5文字だけ", "パスワード自体やハッシュ全体は送信されません",
    "Cloudflare Turnstile（Cloudflare, Inc.、米国）", "自動操作の確認のため", "利用目的は、自動操作（ボット）の確認です",
  ]) expect(html).toContain(text);
  expect(documentConsentVersions).toEqual({ terms: "terms-2026-12-23", guidelines: "guidelines-2026-12-16b", privacy: "privacy-2026-12-23" });
  expect(html).toContain("最終更新日: 2026年12月23日");
});

// 本体 #1597 T3・T6：保護事案の記録保持と英訳、版。
it("#1597 T3: 保護事案の記録保持（目的・アクセス限定・目的消滅時の削除）があり英訳が存在する", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(html).toContain("児童安全（未成年への虐待・ネグレクト・性的被害の疑い）に関する通報・通告の記録は、関係機関の対応への協力と、通報・通告を行ったことの証明のために保持します。この記録へのアクセスは運営者に限ります。保持はその目的の範囲で必要な期間とし、目的が消滅したものは削除します。保持の要否は定期的に見直します。");
  const key = "児童安全（未成年への虐待・ネグレクト・性的被害の疑い）に関する通報・通告の記録は、関係機関の対応への協力と、通報・通告を行ったことの証明のために保持します。この記録へのアクセスは運営者に限ります。保持はその目的の範囲で必要な期間とし、目的が消滅したものは削除します。保持の要否は定期的に見直します。";
  expect(en[key]).toContain("Access to these records is limited to the operator");
  expect(documentConsentVersions.privacy).toBe("privacy-2026-12-23");
});

// 本体 #1829：翻訳委託の同意を登録時同意へ移し、第8条の項目列挙を申込画面と一致させる。
it("#1829: 第7条末尾の一覧に翻訳用途（OpenAI。感覚メモのまとめは Anthropic）が入り、第8条の項目列挙に体のコンディションはない", () => {
  const html = renderToStaticMarkup(<PrivacyPolicy />);
  expect(html).toContain("感覚メモのまとめ（Anthropic）、言語の異なるコーチとのやりとりの翻訳（OpenAI）の事業者が米国の会社です");
  expect(html).toContain("渡す項目は、申込みの種類に応じて、動画、種目、相談内容・見てほしい点、PB・目標タイム、風速、意識していること、動画の中でどの選手か、申込みのメッセージ、やりとりの文章などです。");
  expect(html).not.toContain("体のコンディション（ケガ・体調に関する情報を含む場合があります）");
  // 第8条の翻訳の委託先開示（OpenAI 経由）。
  expect(html).toContain("言語の異なるコーチとのやりとりの翻訳のため、文章は第7条の委託先である OpenAI（米国）を経由します。");
  expect(documentConsentVersions.privacy).toBe("privacy-2026-12-23");
});
