/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it } from "vitest";
import type { PremiumVideoGroup, ReviewResponse } from "@/lib/types";
import { ReviewResponseView } from "./review-response";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";

let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); setActiveLocale("ja"); });

const baseResponse = {
  hidden: false,
  good_point: "腕振りが良い",
  fix_points: ["接地を直す"],
  drill: "もも上げ",
  hitokoto: "次は抜き脚だけ意識してみましょう",
  demo_video_url: null,
  created_at: "2026-11-13T13:00:00+09:00",
  clarify_reason: null,
  clarify_body: null,
  clarify_requested_at: null,
  clarification: null,
  clarified_at: null,
  helpful_asked: false,
} as Extract<ReviewResponse, { hidden: false }>;

it("返答にひとことがあればひとこと欄を表示する", async () => {
  await act(async () => root.render(<ReviewResponseView response={baseResponse} />));
  // 本体 #1067: ひとこと（hitokoto）は「コーチなら明日から何をするか」として表示する。
  expect(container.textContent).toContain("コーチなら明日から何をするか");
  expect(container.textContent).not.toContain("一言診断");
  expect(container.textContent).toContain("次は抜き脚だけ意識してみましょう");
});

it("ひとことが無い過去の返答はひとこと欄を出さずに表示する", async () => {
  const past = { ...baseResponse, hitokoto: null } as unknown as ReviewResponse;
  await act(async () => root.render(<ReviewResponseView response={past} />));
  expect(container.textContent).toContain("腕振りが良い");
  expect(container.textContent).not.toContain("コーチなら明日から何をするか");
});

// 本体 #916 B1・B4: 海外コーチの回答3点は、和訳があれば和訳を主に・英語の原文を併記する。訳が無い項目・コーチ本人の画面は原文だけ。
const shownResponse = {
  hidden: false as const, good_point: "Stable first 8 steps", fix_points: ["Take off half a foot earlier", "Lift the trail knee"], drill: "Mini hurdles x3",
  hitokoto: null, demo_video_url: null, created_at: "2026-12-01T00:00:00Z", clarify_reason: null, clarify_requested_at: null, clarification: null, clarified_at: null, helpful_asked: false,
};
it("B1: 選手（ja）には、回答3点が日本語メイン＋英語原文の併記で出て、訳が無い項目は原文だけ", async () => {
  await act(async () => root.render(<ReviewResponseView response={{ ...shownResponse, good_point_ja: "最初の8歩が安定しています", fix_points_ja: ["半足ぶん手前で踏み切りましょう", "抜き脚の膝を上げましょう"], drill_ja: null }} />));
  const originals = [...container.querySelectorAll("p[lang='en']")].map((p) => p.textContent);
  expect(container.textContent).toContain("最初の8歩が安定しています");
  expect(container.textContent).toContain("抜き脚の膝を上げましょう");
  expect(originals).toEqual(["原文: Stable first 8 steps", "原文: Take off half a foot earlier", "原文: Lift the trail knee"]);
  expect(container.textContent).toContain("Mini hurdles x3");
});
it("B4: 訳の項目が null（国内コーチ）やコーチ本人の画面では、全て原文だけ", async () => {
  await act(async () => root.render(<ReviewResponseView response={{ ...shownResponse, good_point_ja: null, fix_points_ja: null, drill_ja: null }} />));
  expect(container.querySelectorAll("p[lang='en']")).toHaveLength(0);
  expect(container.textContent).toContain("Stable first 8 steps");
  await act(async () => root.render(<ReviewResponseView viewer="coach" response={{ ...shownResponse, good_point_ja: "訳", fix_points_ja: ["訳1", "訳2"], drill_ja: "訳3" }} />));
  expect(container.querySelectorAll("p[lang='en']")).toHaveLength(0);
  expect(container.textContent).not.toContain("訳1");
});

// 本体 #1912: 日本コーチの回答は、英語ユーザーには英訳を主に・日本語原文を併記して出す。コーチ本人には英訳を出さない。
it("英語ユーザーには日本コーチの回答が英語メイン＋日本語原文の併記で出る", async () => {
  installEnglish(en);
  setActiveLocale("en");
  const jaResponse = {
    ...shownResponse,
    good_point: "最初の8歩が安定しています", fix_points: ["半足ぶん手前で踏み切りましょう"], drill: "ミニハードル3セット",
    good_point_en: "Your first 8 steps are stable", good_point_en_translation_state: "ready" as const,
    fix_points_en: ["Take off half a foot earlier"], fix_points_en_translation_state: "ready" as const,
    drill_en: null, drill_en_translation_state: "pending" as const,
  };
  await act(async () => root.render(<ReviewResponseView response={jaResponse} />));
  const originals = [...container.querySelectorAll("p[lang='ja']")].map((p) => p.textContent);
  expect(container.textContent).toContain("Your first 8 steps are stable");
  expect(container.textContent).toContain("Take off half a foot earlier");
  expect(originals).toEqual(["Original: 最初の8歩が安定しています", "Original: 半足ぶん手前で踏み切りましょう"]);
  expect(container.textContent).toContain("ミニハードル3セット");
  expect(container.textContent).toContain("Machine-translated. Check the original if anything is unclear.");
  expect(container.textContent).toContain("Translation is being prepared. The text shown is the original.");
  await act(async () => root.render(<ReviewResponseView viewer="coach" response={jaResponse} />));
  expect(container.querySelectorAll("p[lang='ja']")).toHaveLength(0);
  expect(container.textContent).not.toContain("Your first 8 steps are stable");
});

// 本体 #984: 1回プランの回答は、項目ごとの吹き出しではなく1枚の回答ドキュメント（コーチ名・顔写真・回答日＋各項目）で出す。
it.each(["requester", "coach"] as const)("%s には回答を1枚のドキュメントとして、項目の見出し順に出す", async (viewer) => {
  await act(async () => root.render(<ReviewResponseView viewer={viewer} coach={{ name: "テストコーチ", photo_url: "https://example.com/c.jpg" }} response={{ ...baseResponse, fix_points: ["接地を直す", "姿勢を保つ"], demo_video_url: "https://example.com/demo.mp4" }} />));
  const doc = container.querySelector("article")!;
  expect(container.children).toHaveLength(1);
  expect(doc.querySelector("h2")?.textContent).toBe(viewer === "coach" ? "あなたの回答" : "テストコーチコーチの回答");
  expect(doc.querySelector("img") !== null).toBe(viewer === "requester");
  expect([...doc.querySelectorAll("h3")].map((h) => h.textContent)).toEqual(["良い点", "改善点 1", "改善点 2", "おすすめのドリル", "コーチなら明日から何をするか", "見本動画"]);
  expect(doc.className).not.toContain("max-w-[85%]");
  expect(container.querySelectorAll("time")).toHaveLength(1);
  expect(doc.querySelector("time")?.getAttribute("datetime")).toBe(baseResponse.created_at);
  expect(doc.querySelector("time")?.textContent).toContain("11/13");
  const video = container.querySelector("video")!;
  expect(video.controls).toBe(true);
  expect(video.playsInline).toBe(true);
  expect(video.classList).toContain("max-w-[260px]");
  expect(video.classList).toContain("max-h-[300px]");
  expect(video.classList).toContain("mx-auto");
  expect(container.querySelector("button, textarea, input")).toBeNull();
});

it("任意項目なしの返答は3項目だけで、改善点に番号を付けない", async () => {
  await act(async () => root.render(<ReviewResponseView response={{ ...baseResponse, hitokoto: null, demo_video_url: null }} />));
  expect([...container.querySelectorAll("h3")].map((h) => h.textContent)).toEqual(["良い点", "改善点", "おすすめのドリル"]);
  expect(container.querySelector("video")).toBeNull();
  expect(container.querySelector("h2")?.textContent).toBe("コーチの回答");
});

it.each([null, "用語の説明です"])("確認質問・補足はドキュメントの最後の項目に統合して出る（%s）", async (clarification) => {
  await act(async () => root.render(<ReviewResponseView response={{ ...baseResponse, clarify_reason: "term", clarify_body: "用語が分かりません", clarification }} />));
  const last = container.querySelector("article")!.lastElementChild!;
  expect(last.querySelector("h3")?.textContent).toContain("確認質問（");
  expect(last.textContent).toContain("用語が分かりません");
  if (clarification) {
    expect(last.textContent).toContain("補足（「");
    expect(last.textContent).toContain(clarification);
  } else {
    expect(last.textContent).not.toContain("補足（「");
  }
  expect(last.querySelector("time")).toBeNull();
});

it("非表示の返答は案内1枚だけで本文・日時・動画を出さない", async () => {
  await act(async () => root.render(<ReviewResponseView viewer="coach" response={{ ...baseResponse, hidden: true }} />));
  expect(container.textContent).toBe("この返答は運営が非表示にしました。");
  expect(container.children).toHaveLength(1);
  expect(container.querySelector("time, video, h2")).toBeNull();
});

// 本体 #1067 W3: 新しい回答（cue・success_criteria・next_video が null）は、見出しがちょうど4つ（＋見本動画）になる。
it.each(["requester", "coach"] as const)("W3: %s には新しい回答を 良い点→改善点→おすすめのドリル→コーチなら明日から何をするか→見本動画 の順で出す", async (viewer) => {
  const v3 = { ...baseResponse, cue: null, success_criteria: null, next_video: null, demo_video_url: "https://example.com/demo.mp4" };
  await act(async () => root.render(<ReviewResponseView viewer={viewer} response={v3} />));
  const doc = container.querySelector("article")!;
  expect([...doc.querySelectorAll("h3")].map((h) => h.textContent)).toEqual(["良い点", "改善点", "おすすめのドリル", "コーチなら明日から何をするか", "見本動画"]);
  const bodies = [...doc.querySelectorAll("section > p")].map((p) => p.textContent);
  expect(bodies).toEqual(["腕振りが良い", "接地を直す", "もも上げ", "次は抜き脚だけ意識してみましょう"]);
  for (const label of ["キュー", "成功の目安", "次に撮る動画", "一言診断", "ボトルネック"]) {
    expect(doc.textContent).not.toContain(label);
  }
  // 「コーチなら明日から何をするか」は従来の一言診断と同じ色。
  expect(doc.querySelectorAll("h3")[3].className).toContain("text-violet-300");
});

// 本体 #1067 W4: 2026-11-25 の型（本体 #1013）の回答は、キュー・成功の目安・次に撮る動画を従来の見出しのまま決まった位置に出し、何も隠さない。
it.each(["requester", "coach"] as const)("W4: %s には 2026-11-25 の型の回答を全項目そのまま出す", async (viewer) => {
  const v2 = {
    ...baseResponse,
    cue: "地面を真下に押す",
    success_criteria: "接地の瞬間に膝が足首の真上にそろって見える",
    next_video: "真横・5m離れて、1台目から3台目まで",
    demo_video_url: "https://example.com/demo.mp4",
  };
  await act(async () => root.render(<ReviewResponseView viewer={viewer} response={v2} />));
  const doc = container.querySelector("article")!;
  expect([...doc.querySelectorAll("h3")].map((h) => h.textContent)).toEqual(["良い点", "改善点", "キュー", "おすすめのドリル", "成功の目安", "次に撮る動画", "コーチなら明日から何をするか", "見本動画"]);
  const bodies = [...doc.querySelectorAll("section > p")].map((p) => p.textContent);
  expect(bodies).toEqual(["腕振りが良い", "接地を直す", "地面を真下に押す", "もも上げ", "接地の瞬間に膝が足首の真上にそろって見える", "真横・5m離れて、1台目から3台目まで", "次は抜き脚だけ意識してみましょう"]);
});

// 本体 #1067 W5: hitokoto があり cue 等が無い旧型の回答（2026-11-19 頃）も、4見出しの順で出す。キー自体が無い形も同じ。
it("W5: 旧型の回答は 良い点→改善点→おすすめのドリル→コーチなら明日から何をするか の順で出す", async () => {
  const past = { ...baseResponse, cue: null, success_criteria: null, next_video: null };
  await act(async () => root.render(<ReviewResponseView response={past} />));
  expect([...container.querySelectorAll("h3")].map((h) => h.textContent)).toEqual(["良い点", "改善点", "おすすめのドリル", "コーチなら明日から何をするか"]);
  for (const label of ["キュー", "成功の目安", "次に撮る動画"]) {
    expect(container.textContent).not.toContain(label);
  }
  // キー自体が無い（000191 より前の応答の形）ときも同じ。
  await act(async () => root.render(<ReviewResponseView response={baseResponse} />));
  expect([...container.querySelectorAll("h3")].map((h) => h.textContent)).toEqual(["良い点", "改善点", "おすすめのドリル", "コーチなら明日から何をするか"]);
});

// 本体 #1067 W7: 英語表示では4見出しが英訳で出る。
it("W7: 英語表示では見出しが英訳で出る", async () => {
  installEnglish(en);
  setActiveLocale("en");
  await act(async () => root.render(<ReviewResponseView response={{ ...baseResponse, cue: null, success_criteria: null, next_video: null }} />));
  expect([...container.querySelectorAll("h3")].map((h) => h.textContent)).toEqual(["Strong point", "What to improve", "Recommended drill", "What I would do starting tomorrow if I were you"]);
  await act(async () => root.render(<ReviewResponseView response={{ ...baseResponse, fix_points: ["a", "b"] }} />));
  expect([...container.querySelectorAll("h3")].map((h) => h.textContent).slice(1, 3)).toEqual(["What to improve 1", "What to improve 2"]);
});

// 本体 #1067 補足 W8: 回答表示の文字サイズ（節の見出し18px・本文16px・タイトル18px・回答日14px・節の間隔 space-y-5）。
it("W8: 回答表示の文字サイズのクラスが付く", async () => {
  await act(async () => root.render(<ReviewResponseView coach={{ name: "テストコーチ", photo_url: "" }} response={{ ...baseResponse, clarify_reason: "term", clarify_body: "用語が分かりません", clarification: "説明" }} />));
  const doc = container.querySelector("article")!;
  expect(doc.classList).toContain("space-y-5");
  expect(doc.classList).not.toContain("space-y-4");
  const h3s = [...doc.querySelectorAll("h3")];
  expect(h3s.length).toBeGreaterThan(0);
  for (const h of h3s) {
    expect(h.classList).toContain("text-lg");
    expect(h.classList).not.toContain("text-xs");
  }
  const sections = [...doc.querySelectorAll("section")];
  for (const sec of sections) {
    expect(sec.classList).toContain("text-base");
    expect(sec.classList).not.toContain("text-sm");
  }
  const h2 = doc.querySelector("h2")!;
  expect(h2.classList).toContain("text-lg");
  expect(h2.classList).not.toContain("text-base");
  const date = doc.querySelector("time")!.parentElement!;
  expect(date.classList).toContain("text-sm");
  expect(date.classList).not.toContain("text-xs");
  // 補足の見出し h4 は従来どおり小さい。
  expect(doc.querySelector("h4")?.classList).toContain("text-xs");
});

// 本体 #1086 W5・W6：追加項目は固定項目の後にタイトル付きで出し、英語表示でもタイトル・本文とも原文のまま。
it("W5: 追加項目は固定の4項目の後（見本動画の前）にタイトル付きで出る", async () => {
  const withItems = { ...baseResponse, demo_video_url: "https://example.com/demo.mp4", offer_items: [{ title: "スタート局面の詳しい分析", body: "低く出られています" }] };
  await act(async () => root.render(<ReviewResponseView response={withItems} />));
  const headings = [...container.querySelectorAll("h3")].map((h) => h.textContent);
  expect(headings).toEqual(["良い点", "改善点", "おすすめのドリル", "コーチなら明日から何をするか", "スタート局面の詳しい分析", "見本動画"]);
  expect(container.textContent).toContain("低く出られています");
});

it("W6: 英語表示では固定項目が英語、追加項目のタイトルと本文は原文のまま", async () => {
  installEnglish(en);
  setActiveLocale("en");
  const withItems = { ...baseResponse, offer_items: [{ title: "スタート局面の詳しい分析", body: "低く出られています" }] };
  await act(async () => root.render(<ReviewResponseView response={withItems} />));
  const headings = [...container.querySelectorAll("h3")].map((h) => h.textContent);
  expect(headings).toEqual(["Strong point", "What to improve", "Recommended drill", "What I would do starting tomorrow if I were you", "スタート局面の詳しい分析"]);
  expect(container.textContent).toContain("低く出られています");
});

// 本体 #1181 T9：理由の無い新しい確認質問は「確認質問」の見出しで出し、理由付きの過去データは「確認質問（理由）」で出す。補足が届くとその下に出る。
it("T9: 理由なしの新しい質問は「確認質問」、補足が届くと「コーチの補足」の下に出る", async () => {
  const asked = { ...baseResponse, clarify_body: "ドリルの間隔は何mですか", clarify_requested_at: "2026-11-14T10:00:00+09:00" };
  await act(async () => root.render(<ReviewResponseView response={asked} />));
  const headings = [...container.querySelectorAll("h3")].map((h) => h.textContent);
  expect(headings).toContain("確認質問");
  expect(headings.some((h) => h?.startsWith("確認質問（"))).toBe(false);
  expect(container.textContent).toContain("ドリルの間隔は何mですか");
  expect(container.textContent).toContain("コーチの補足を待っています");
  expect(container.textContent).not.toContain("undefined");
  await act(async () => root.render(<ReviewResponseView response={{ ...asked, clarification: "1.5m 間隔です", clarified_at: "2026-11-14T11:00:00+09:00" }} />));
  expect([...container.querySelectorAll("h4")].map((h) => h.textContent)).toEqual(["コーチの補足"]);
  expect(container.textContent).toContain("1.5m 間隔です");
  expect(container.textContent).not.toContain("コーチの補足を待っています");
});

it("T9: 理由付きの過去データは従来どおり「確認質問（理由）」と「補足（「理由」への答え）」で出す", async () => {
  await act(async () => root.render(<ReviewResponseView response={{ ...baseResponse, clarify_reason: "drill", clarify_body: "ドリルの確認", clarify_requested_at: "2026-11-10T10:00:00+09:00", clarification: "抜き脚だけを意識", clarified_at: "2026-11-10T11:00:00+09:00" }} />));
  expect([...container.querySelectorAll("h3")].map((h) => h.textContent)).toContain("確認質問（ドリルのやり方がわからない）");
  expect([...container.querySelectorAll("h4")].map((h) => h.textContent)).toEqual(["補足（「ドリルのやり方がわからない」への答え）"]);
});

it("T9: 補足待ちの表示は選手だけで、コーチ本人の画面には出さない", async () => {
  await act(async () => root.render(<ReviewResponseView viewer="coach" response={{ ...baseResponse, clarify_body: "質問", clarify_requested_at: "2026-11-14T10:00:00+09:00" }} />));
  expect(container.textContent).toContain("質問");
  expect(container.textContent).not.toContain("コーチの補足を待っています");
});

// 本体 #1181 D5：海外コーチのペアでは、質問は英訳（コーチの en 画面）、補足は和訳（選手の ja 画面）を主に、原文を直下に併記する。
it("T9: 補足の和訳は選手（ja）に主で出て英語原文を併記し、コーチ本人の画面は原文だけ", async () => {
  const translated = { ...baseResponse, clarify_body: "間隔は？", clarify_body_en: "What spacing?", clarify_requested_at: "2026-11-14T10:00:00+09:00", clarification: "About 1.5 m", clarification_ja: "約1.5mです", clarified_at: "2026-11-14T11:00:00+09:00" };
  await act(async () => root.render(<ReviewResponseView response={translated} />));
  expect(container.textContent).toContain("約1.5mです");
  expect([...container.querySelectorAll("p[lang='en']")].map((p) => p.textContent)).toEqual(["原文: About 1.5 m"]);
  expect(container.textContent).not.toContain("What spacing?");
  await act(async () => root.render(<ReviewResponseView viewer="coach" response={translated} />));
  expect(container.textContent).not.toContain("約1.5mです");
  expect(container.textContent).toContain("About 1.5 m");
});

// 本体 #1177 T8：見本動画の見どころは、動画の上に出る。無い返答（000207 より前）では文だけ出さない。プレミアムでも同じ節に出る。
it("T8: 見どころがある返答では見本動画の上に文が出て、無い返答では出ない", async () => {
  const withNote = { ...baseResponse, demo_video_url: "https://example.com/demo.mp4", demo_video_note: "接地の瞬間の足の向きを見てください" };
  await act(async () => root.render(<ReviewResponseView response={withNote} />));
  const note = container.querySelector('[data-testid="demo-video-note"]')!;
  expect(note.textContent).toBe("接地の瞬間の足の向きを見てください");
  const section = note.closest("section")!;
  expect(section.querySelector("h3")?.textContent).toBe("見本動画");
  expect(note.compareDocumentPosition(section.querySelector("video")!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  // コーチ本人の画面でも同じ節に出る。
  await act(async () => root.render(<ReviewResponseView viewer="coach" response={withNote} />));
  expect(container.querySelector('[data-testid="demo-video-note"]')?.textContent).toBe("接地の瞬間の足の向きを見てください");

  await act(async () => root.render(<ReviewResponseView response={{ ...baseResponse, demo_video_url: "https://example.com/demo.mp4", demo_video_note: null }} />));
  expect(container.querySelector('[data-testid="demo-video-note"]')).toBeNull();
  expect(container.querySelector("video")).not.toBeNull();
  // 古い API（キー自体が無い）でも壊れない。
  await act(async () => root.render(<ReviewResponseView response={{ ...baseResponse, demo_video_url: "https://example.com/demo.mp4" }} />));
  expect(container.querySelector('[data-testid="demo-video-note"]')).toBeNull();

  const premium = { ...baseResponse, good_point: null, fix_points: null, drill: null, hitokoto: null, summary: "まとめ", sections: [],
    demo_video_url: "https://example.com/demo.mp4", demo_video_note: "腕振りを見てください" } as unknown as ReviewResponse;
  await act(async () => root.render(<ReviewResponseView response={premium} />));
  expect(container.querySelector('[data-testid="demo-video-note"]')?.textContent).toBe("腕振りを見てください");
});

// 本体 #1567: 自動翻訳ラベルは回答ブロックで1回だけ。pending／failed の文言も出す。
it("訳がある回答には自動翻訳ラベルが1回だけ出る", async () => {
  await act(async () => root.render(<ReviewResponseView response={{ ...shownResponse, good_point_ja: "良い点の訳", good_point_ja_translation_state: "ready", fix_points_ja: ["訳1", "訳2"], fix_points_ja_translation_state: "ready", drill_ja: "訳3", drill_ja_translation_state: "ready" }} />));
  const label = "自動翻訳です。気になるときは原文も確認してください。";
  expect(container.textContent?.split(label)).toHaveLength(2);
});
it("pending／failed の項目には準備中・失敗の文言が出て、原文が主表示になる", async () => {
  await act(async () => root.render(<ReviewResponseView response={{ ...shownResponse, good_point_ja: null, good_point_ja_translation_state: "pending", fix_points_ja: null, fix_points_ja_translation_state: "failed", drill_ja: null, drill_ja_translation_state: "not_applicable" }} />));
  expect(container.textContent).toContain("翻訳を準備中です。表示中の文は原文です。");
  expect(container.textContent).toContain("この部分は自動翻訳できませんでした。");
  expect(container.textContent).toContain("Stable first 8 steps");
  expect(container.textContent).not.toContain("自動翻訳です");
});
it("コーチ本人の画面にはラベルも準備中も出ない", async () => {
  await act(async () => root.render(<ReviewResponseView viewer="coach" response={{ ...shownResponse, good_point_ja: "訳", good_point_ja_translation_state: "ready", fix_points_ja: null, fix_points_ja_translation_state: "pending", drill_ja: null, drill_ja_translation_state: "failed" }} />));
  expect(container.textContent).not.toContain("自動翻訳です");
  expect(container.textContent).not.toContain("翻訳を準備中です");
  expect(container.textContent).not.toContain("自動翻訳できませんでした");
});

// 本体 #1882・#1893：プレミアム回答は選手側・コーチ本人の確認とも、グループごとに質問文と動画を回答の直前に付ける。
// 既存6グループ、focus_note が無い旧データ、削除済み動画でも壊れず、まとめは最後に出る。
it("プレミアム回答の各グループに質問文と動画が付き、まとめは最後に出る", async () => {
  const groups: PremiumVideoGroup[] = Array.from({ length: 6 }, (_, i) => ({
    position: i + 1,
    kind: i === 0 ? "race" : "practice",
    title: `テーマ${i + 1}`,
    focus_note: i === 1 ? null : `質問${i + 1}を見てほしい`,
    focus_note_en: i === 0 ? "Please check my first question" : null,
    videos: [{
      position: i + 1,
      video_url: i === 1 ? null : `https://example.com/video-${i + 1}.mp4`,
      thumbnail_url: null,
      subject_description: `${i + 1}本目は3レーン`,
      subject_description_en: i === 0 ? "Lane 3 in the first video" : null,
      race_time: i === 0 ? "11秒02" : null,
      wind_speed: i === 0 ? "+1.2" : null,
    }],
  }));
  const premium = {
    ...baseResponse,
    good_point: null, fix_points: null, drill: null, hitokoto: null,
    summary: "全体のまとめです",
    sections: groups.map((group) => ({
      group_position: group.position,
      title: group.title,
      body: `回答${group.position}です`,
    })),
  } as unknown as ReviewResponse;
  await act(async () => root.render(
    <ReviewResponseView response={premium} premiumGroups={groups} premiumVideosPurgedNote="動画は削除済みです。回答の文章は引き続き見られます。動画は復元できません。" />,
  ));
  for (let i = 1; i <= 6; i++) {
    const section = container.querySelector(`[data-testid="premium-section-${i}"]`)!;
    const context = section.querySelector(`[data-testid="premium-answer-context-${i}"]`)!;
    expect(context).not.toBeNull();
    expect(context.textContent).toContain(`${i}本目は3レーン`);
    expect((section.textContent ?? "").indexOf(`回答${i}です`)).toBeGreaterThan((section.textContent ?? "").indexOf(`${i}本目は3レーン`));
    if (i !== 2) expect(context.textContent).toContain(`質問${i}を見てほしい`);
  }
  expect(container.querySelector('[data-testid="premium-answer-context-1"]')?.textContent).toContain("11秒02");
  expect(container.querySelector('[data-testid="premium-answer-context-2"]')?.textContent).toContain("動画は削除済みです");
  expect(container.querySelectorAll("video")).toHaveLength(5);
  const text = container.textContent ?? "";
  expect(text.indexOf("全体のまとめです")).toBeGreaterThan(text.indexOf("回答6です"));

  // コーチ本人の確認でも同じく付ける（本体 #1893）。表示言語 en では選手文が英訳主・原文併記になる。
  installEnglish(en);
  setActiveLocale("en");
  await act(async () => root.render(
    <ReviewResponseView viewer="coach" response={premium} premiumGroups={groups} premiumVideosPurgedNote="動画は削除済みです。回答の文章は引き続き見られます。動画は復元できません。" />,
  ));
  for (let i = 1; i <= 6; i++) {
    const section = container.querySelector(`[data-testid="premium-section-${i}"]`)!;
    const context = section.querySelector(`[data-testid="premium-answer-context-${i}"]`)!;
    expect(context).not.toBeNull();
    expect((section.textContent ?? "").indexOf(`回答${i}です`)).toBeGreaterThan((section.textContent ?? "").indexOf(`${i}本目は3レーン`));
  }
  const coachContext1 = container.querySelector('[data-testid="premium-answer-context-1"]')!;
  expect(coachContext1.textContent).toContain("Please check my first question");
  expect(coachContext1.textContent).toContain("質問1を見てほしい");
  expect(coachContext1.textContent).toContain("Lane 3 in the first video");
  expect(coachContext1.textContent).toContain("1本目は3レーン");
  expect((coachContext1.textContent ?? "").indexOf("Please check my first question"))
    .toBeLessThan((coachContext1.textContent ?? "").indexOf("質問1を見てほしい"));
  expect(container.querySelector('[data-testid="premium-answer-context-2"]')?.textContent).toContain("動画は削除済みです");
  expect(container.querySelectorAll("video")).toHaveLength(5);
  const coachText = container.textContent ?? "";
  expect(coachText.indexOf("全体のまとめです")).toBeGreaterThan(coachText.indexOf("回答6です"));
});

// 本体 #2052：注釈写真。スタンダードは回答の最後、プレミアムはグループの記入の下に出る。期限切れは壊れた画像を出さない。英語表示にも訳がある。
it("#2052: 注釈写真をスタンダードは回答の最後に出し、期限切れは文で知らせる。英語でも出る", async () => {
  const response = {
    ...baseResponse,
    annotation_photos: [
      { id: "p1", group_position: null, url: "https://res.cloudinary.example/image/authenticated/p1.jpg", expired: false },
      { id: "p2", group_position: null, url: null, expired: true },
    ],
  } as unknown as ReviewResponse;
  await act(async () => root.render(<ReviewResponseView response={response} />));
  const list = container.querySelector('[data-testid="annotation-photos"]')!;
  const images = [...list.querySelectorAll("img")];
  expect(images.map((img) => img.getAttribute("alt"))).toEqual(["コーチの注釈写真1"]);
  expect(images[0].getAttribute("src")).toContain("/image/authenticated/");
  expect(list.textContent).toContain("保存期間が過ぎたため、注釈写真は表示できません");
  installEnglish(en);
  setActiveLocale("en");
  await act(async () => root.render(<ReviewResponseView response={{ ...response }} />));
  const english = container.querySelector('[data-testid="annotation-photos"]')!;
  expect(english.textContent).toContain("Annotated photos");
  expect(english.querySelector("img")?.getAttribute("alt")).toBe("Coach's annotated photo 1");
  expect(english.textContent).toContain("This annotated photo is no longer available because its storage period has ended");
});

it("#2052: プレミアムはグループごとの記入の下に、そのグループの注釈写真だけを出す", async () => {
  const response = {
    ...baseResponse,
    good_point: null, fix_points: [], drill: null, hitokoto: null, summary: "まとめ",
    sections: [
      { group_position: 1, title: "レース", body: "レースの回答" },
      { group_position: 2, title: "スタート", body: "スタートの回答" },
    ],
    annotation_photos: [{ id: "p1", group_position: 2, url: "https://x.example/p1.jpg", expired: false }],
  } as unknown as ReviewResponse;
  await act(async () => root.render(<ReviewResponseView response={response} />));
  expect(container.querySelector('[data-testid="premium-section-1"] [data-testid="annotation-photos"]')).toBeNull();
  expect(container.querySelector('[data-testid="premium-section-2"] [data-testid="annotation-photos"] img')).not.toBeNull();
});
