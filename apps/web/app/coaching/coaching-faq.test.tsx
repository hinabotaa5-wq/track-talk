/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, expect, it, vi } from "vitest";
import { LocaleProvider } from "@/components/locale-provider";
import { loadEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { CoachingFaq, coachingFaqItems } from "./coaching-faq";

vi.mock("next/navigation", () => ({ usePathname: () => "/coaching" }));
afterEach(() => { setActiveLocale("ja"); vi.restoreAllMocks(); });

const approvedFaq = [
  [
    "TrackTalkはどんなサービスですか？",
    "陸上競技のフォーム診断サービスです。走りの動画を送ると、コーチが動画添削でフォームの良い点・直す点・おすすめのドリルを返します。"
  ],
  [
    "どうやって申し込みますか？",
    "受付中のコーチを選び、動画と質問内容を送ってください。決済を確認した依頼がコーチの対応中一覧に表示されると、コーチが見て回答し、48時間以内に返却します。受付を停止しているコーチには申し込めません。"
  ],
  [
    "料金はいくらですか？",
    "料金はコーチごとに異なります。各コーチのページと申込み画面に税込価格を表示します。コーチが設定できる料金の下限は500円です。紹介特典のクーポン（1枚1,000円割引、友達2人の購入で2枚付与）は、申込金額が3,000円以上のときに、1回の申込みに1枚まで使えます。有効期限は付与から6か月です。現在、申込みは日本に居住する方を対象とし、お支払いは日本で発行されたクレジットカードのみです。米国向け申込みの受付開始後は、米国（WA・CT・NV・AK・COの5州を除く45州とワシントンDC）に居住する方も対象とします。この5州に居住する方の申込みは現在受け付けていません。米国に居住する方が使うカードの発行国に制限はありません。"
  ],
  [
    "回答はいつ返ってきますか？",
    "スタンダードは動画1本への回答で、良い点・直す点・おすすめのドリル・コーチなら明日から何をするかを48時間以内に返します。48時間の起算は、決済を確認した依頼がコーチの対応中一覧に表示された時刻からです。再提出した場合は、再提出から48時間後が新しい返却期限です。"
  ],
  [
    "プレミアムとは何ですか？",
    "プレミアム価格を設定しているコーチがいる場合に、そのコーチで利用できます。設定しているコーチがいない間は申し込めません。合計6本までの動画をテーマ別グループに分けて送り、グループごとの回答と全体のまとめが返ってきます。回答は、決済を確認した依頼がコーチの対応中一覧に表示された時刻から48時間以内に返却します。"
  ],
  [
    "医療関係の診断はできますか？",
    "いいえ。フォームと技術に関する診断であり、医療上の診断ではありません。ケガや痛み、病気に関する相談には対応していません。"
  ]
];

it("確定した6組のFAQと見出しがサーバー描画される（#1710 T4）", () => {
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
