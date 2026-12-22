/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, expect, it, vi } from "vitest";
import { LocaleProvider } from "@/components/locale-provider";
import { loadEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { CoachingFaq, coachingFaqItems, coachingFaqItemsEn } from "./coaching-faq";

vi.mock("next/navigation", () => ({ usePathname: () => "/coaching" }));
afterEach(() => { setActiveLocale("ja"); vi.restoreAllMocks(); });

const approvedFaq = [
  [
    "TrackTalkはどんなサービスですか？",
    "陸上競技のフォーム診断です。動画を送ると、コーチが良い点・直す点・おすすめのドリルを返します。"
  ],
  [
    "どうやって申し込みますか？",
    "受付中のコーチを選び、動画と質問を送るだけです。回答は48時間以内。受付停止中のコーチには申し込めません。"
  ],
  [
    "料金はいくらですか？",
    "料金はコーチごとに異なります。各コーチのページに表示された料金をご確認ください。"
  ],
  [
    "クーポンは使えますか？",
    "友達が初回購入で紹介コードを使うと友達は20%OFF、紹介した方には友達1人ごとに20%OFFクーポン1枚を付与します（最低利用額・割引上限なし、期限は有効化から6か月、1回の申込みに1枚、紹介コード割引とクーポンは併用不可）。発行済みの25%OFFクーポン・固定額クーポンは発行時の条件で使えます。"
  ],
  [
    "どこから申し込めますか？",
    "日本、または米国45州とワシントンDC（WA・CT・NV・AK・COを除く）に居住する方が申し込めます。日本に居住する方のお支払いは日本で発行されたクレジットカードのみです。米国に居住する方が使うカードの発行国に制限はありません。"
  ],
  [
    "回答はいつ返ってきますか？",
    "スタンダードは動画1本。良い点・直す点・ドリル・明日からやることを48時間以内に返します。起算は、決済を確認した依頼がコーチの対応中一覧に表示された時刻。再提出した場合は再提出から48時間です。"
  ],
  [
    "プレミアムとは何ですか？",
    "プレミアム価格を設定したコーチのみ利用できます。動画は合計5本までテーマ別に送り、グループごとの回答と全体のまとめが48時間以内に返ります。設定コーチがいない間は申し込めません。"
  ],
  [
    "未成年でも申し込めますか？",
    "アカウント登録は、日本に住む方は13歳以上、米国に住む方は18歳以上（州により19歳・21歳）です。日本に住む未成年者は、日本国内に住むコーチには保護者の許可を得て申し込めます。日本国外に住むコーチへの申込みは、18歳以上であることが確認できる方のみで、保護者の許可があっても未成年者は申し込めません。13歳未満の方は登録・申込みできません。"
  ],
  [
    "医療関係の診断はできますか？",
    "いいえ。フォームと技術の診断で、医療上の診断ではありません。ケガ・痛み・病気の相談は受け付けていません。"
  ]
];

it("確定した9組のFAQと見出しがサーバー描画される（#1710 T4）", () => {
  setActiveLocale("ja");
  expect(coachingFaqItems.map(({ question, answer }) => [question, answer])).toEqual(approvedFaq);
  const container = document.createElement("div");
  container.innerHTML = renderToStaticMarkup(<CoachingFaq />);
  expect(container.querySelector("h2")?.textContent).toBe("よくある質問");
  expect([...container.querySelectorAll("h3")].map((node) => node.textContent)).toEqual(approvedFaq.map(([question]) => question));
  expect([...container.querySelectorAll("p")].map((node) => node.textContent)).toEqual(approvedFaq.map(([, answer]) => answer));
  // 質問だけを出し、説明は折り畳む（運営者指示 2026-12-13）。初期状態では全て閉じている。
  const details = [...container.querySelectorAll("details")];
  expect(details).toHaveLength(approvedFaq.length);
  expect(details.every((node) => !node.open)).toBe(true);
  expect(details.map((node) => node.querySelector("summary h3")?.textContent)).toEqual(approvedFaq.map(([question]) => question));
  expect(container.querySelector("button, h1")).toBeNull();
});

it("サーバーで作ったFAQの文言もブラウザ言語で英訳され、日本語が残らない（#1710 T4）", async () => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.spyOn(navigator, "language", "get").mockReturnValue("en-US");
  vi.spyOn(navigator, "languages", "get").mockReturnValue(["en-US"]);
  setActiveLocale("ja");
  // Server Component はクライアントで再実行されない。その出力を Provider に渡す。
  const serverTree = CoachingFaq();
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  try {
    await act(async () => { await loadEnglish(); root.render(<LocaleProvider>{serverTree}</LocaleProvider>); });
    expect(container.querySelector("h2")?.textContent).toBe("Frequently asked questions");
    expect([...container.querySelectorAll("h3")].map((node) => node.textContent)).toEqual(approvedFaq.map(([question]) => en[question]));
    expect([...container.querySelectorAll("p")].map((node) => node.textContent)).toEqual(approvedFaq.map(([, answer]) => en[answer]));
    expect(container.textContent).not.toMatch(/[ぁ-んァ-ヶ一-龠]/);
  } finally {
    await act(async () => root.unmount());
    container.remove();
  }
});

it("JSON-LD の英語 FAQ は画面の英訳辞書と一致する（英語化残件）", () => {
  expect(coachingFaqItemsEn.map(({ question, answer }) => [question, answer])).toEqual(
    approvedFaq.map(([question, answer]) => [en[question], en[answer]]),
  );
});

// 本番点検 12/22：未ログインの特集ページでも、申込みの前に規約類へ行けるようにする。
it("よくある質問の下に利用規約・プライバシーポリシー・特商法のリンクを置く", () => {
  const html = renderToStaticMarkup(<CoachingFaq />);
  expect(html).toContain('href="/terms"');
  expect(html).toContain('href="/privacy"');
  expect(html).toContain('href="/legal/commerce"');
});
