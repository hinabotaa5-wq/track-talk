/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiRequestError } from "@/lib/api";
import type { CoachReviewRequest } from "@/lib/types";
import CoachReviewRequestPage from "./page";

const apiFetch = vi.fn();
vi.mock("next/navigation", () => ({ useParams: () => ({ id: "r1" }), useRouter: () => ({ replace: vi.fn(), push: vi.fn() }) }));
vi.mock("@/lib/api", async (original) => ({ ...(await original<typeof import("@/lib/api")>()), apiFetch: (...args: unknown[]) => apiFetch(...args) }));
vi.mock("@/lib/features", async (original) => ({ ...(await original<typeof import("@/lib/features")>()), coachingMessagingEnabled: true }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => ({ session: { user: { id: "u1" } }, token: "t", loading: false }) }));
vi.mock("@/components/confirm-dialog", () => ({ useConfirm: () => async () => true, reportConfirmOptions: {} }));
const localeState = vi.hoisted(() => ({ value: "ja" as "ja" | "en" }));
vi.mock("@/components/locale-provider", () => ({ useLocale: () => localeState.value }));

const base = {
  id: "r1",
  tier: "coach",
  event: "100m",
  focus: [],
  question: "スタートが遅いです",
  status: "in_review",
  started_at: "2026-11-13T12:01:00+09:00",
  due_at: "2026-11-14T12:00:00+09:00",
  created_at: "2026-11-13T12:00:00+09:00",
  info_request: null,
  withdrawal: null,
  response: null,
} as unknown as CoachReviewRequest;

const responded = {
  ...base,
  response: {
    hidden: false,
    good_point: "腕振りが良い",
    fix_points: ["接地を直す"],
    drill: "もも上げ",
    demo_video_url: null,
    created_at: "2026-11-13T13:00:00+09:00",
    clarify_reason: null,
    clarify_body: null,
    clarify_requested_at: null,
    clarification: null,
    clarified_at: null,
    helpful_asked: false,
  },
} as unknown as CoachReviewRequest;

// 追加質問の欄は返答後に出る。部屋の取得は空の履歴で答える。
const emptyRoom = {
  consultations: [],
  role: "coach",
  funding: "cash",
  price_yen: 500,
  can_purchase: false,
  block_reason: "",
  requires_video: false,
};

let root: Root;
let container: HTMLDivElement;
let scroll: ReturnType<typeof vi.fn>;
let previousScroll: typeof HTMLElement.prototype.scrollIntoView;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
  vi.useFakeTimers();
  apiFetch.mockReset();
  localeState.value = "ja";
  localStorage.clear();
  scroll = vi.fn();
  previousScroll = HTMLElement.prototype.scrollIntoView;
  HTMLElement.prototype.scrollIntoView = scroll as unknown as typeof HTMLElement.prototype.scrollIntoView;
});
afterEach(async () => {
  await act(async () => root.unmount());
  vi.useRealTimers();
  container.remove();
  HTMLElement.prototype.scrollIntoView = previousScroll;
});

async function renderPage() {
  await act(async () => root.render(<CoachReviewRequestPage />));
  await act(async () => {
    await Promise.resolve();
  });
  await act(async () => {
    await Promise.resolve();
  });
}

function submitButton(text: string): HTMLButtonElement {
  const button = [...container.querySelectorAll("button")].find((b) => b.textContent === text);
  if (!button) throw new Error(`button not found: ${text}`);
  return button as HTMLButtonElement;
}

function responseForm(): HTMLFormElement {
  const form = [...container.querySelectorAll("form")].find((f) =>
    [...f.querySelectorAll("button")].some((b) => b.textContent === "返答を送る" || b.textContent === "Send response"),
  );
  if (!form) throw new Error("response form not found");
  return form as HTMLFormElement;
}

async function fillTextarea(textarea: HTMLTextAreaElement, value: string) {
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(textarea, value);
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

// 返答の完了表示は1回目のページ先頭に出て、3秒では消えない。
it("返答を送るとページ先頭に完了表示が出て消えず、返答も残る", async () => {
  apiFetch.mockImplementation(async (path: string, options?: { method?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") return responded;
    return base;
  });
  await renderPage();
  expect(document.querySelector('[role="status"]')).toBeNull();
  await fillStandard("練習しましょう");
  await act(async () => submitButton("返答を送る").click());
  const banner = document.querySelector('[role="status"]')!;
  expect(banner.textContent).toContain("返答を送りました");
  // 中央オーバーレイではなく本文内（ページ先頭）に出る。
  expect(container.contains(banner)).toBe(true);
  expect(banner.parentElement?.parentElement).not.toBe(document.body);
  const sendButton = submitButton("返答を送る");
  expect(sendButton.compareDocumentPosition(banner) & Node.DOCUMENT_POSITION_PRECEDING).toBeTruthy();
  expect(scroll).toHaveBeenCalled();
  // 3秒を過ぎても消えない。
  await act(async () => vi.advanceTimersByTime(6000));
  expect(document.querySelector('[role="status"]')?.textContent).toContain("返答を送りました");
  expect(container.textContent).toContain("腕振りが良い");
});

// 返答の送信に失敗したら、バナーは出さない。
it("返答の送信に失敗したらバナーは出ない", async () => {
  apiFetch.mockImplementation(async (path: string, options?: { method?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") throw new Error("送信に失敗しました");
    return base;
  });
  await renderPage();
  await fillStandard("練習しましょう");
  await act(async () => submitButton("返答を送る").click());
  expect(document.querySelector('[role="status"]')).toBeNull();
  expect(container.textContent).toContain("送信に失敗しました");
  expect(scroll).not.toHaveBeenCalled();
});

it("保存済みの確認質問と補足は表示し、補足の送信フォームは出さない", async () => {
  const historical = {
    ...responded,
    status: "returned",
    response: { ...responded.response, clarify_reason: "term", clarify_body: "用語が分かりません", clarification: "補足です" },
  };
  apiFetch.mockImplementation(async (path: string) => path.includes("/consultations") ? emptyRoom : historical);
  await renderPage();
  expect(container.textContent).toContain("用語が分かりません");
  expect(container.textContent).toContain("補足です");
  expect(container.textContent).not.toContain("補足を送る");
});

// 差し戻しも同じオーバーレイ・消去になり、履歴は残る。
it("差し戻すと中央カードが出て3秒で消え、履歴は残る", async () => {
  const sentBack = {
    ...base,
    status: "needs_info",
    info_request: {
      body: "どこが分からないか具体的に教えてください",
      reason: null,
      requested_at: "2026-11-13T13:00:00+09:00",
      from_status: "in_review",
      resubmit_by: "2026-11-14T13:00:00+09:00",
      original_question: "スタートが遅いです",
      video_replaced: false,
      resubmitted_at: null,
    },
  } as unknown as CoachReviewRequest;
  apiFetch.mockImplementation(async (path: string, options?: { method?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") return sentBack;
    return base;
  });
  await renderPage();
  const textarea = container.querySelector("details textarea")!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(textarea, "どこが分からないか具体的に教えてください");
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await act(async () => submitButton("質問を付けて差し戻す").click());
  expect(document.querySelector('[role="status"]')?.textContent).toContain("差し戻しました");
  expectOverlay();
  expect(scroll).not.toHaveBeenCalled();
  await expectBannerExpires("差し戻し中");
});

// 返答フォームは回答の型（本体 #1067）の4項目＋見本動画で、改善点は1欄だけ。
it("返答フォームの項目名は4つ＋見本動画で改善点は1欄だけ", async () => {
  apiFetch.mockImplementation(async (path: string) => (path.includes("/consultations") ? emptyRoom : base));
  await renderPage();
  const form = responseForm();
  const labels = [...form.querySelectorAll("label > span.font-semibold")].map((s) => s.textContent);
  // 本体 #2052：見本動画の欄は廃止し、注釈写真（任意）の入口に置き換えた。
  expect(labels).toEqual(["良い点", "改善点", "おすすめのドリル", "コーチなら明日から何をするか"]);
  expect(form.querySelector('input[type="file"]')).toBeNull();
  expect(form.querySelector('[data-testid="annotation-photo-picker"]')?.textContent).toContain("注釈写真（任意・2枚まで）");
  const text = container.textContent!;
  for (const stale of ["（1つ）", "（1つ目）", "（2つ目", "なくてもよい"]) {
    expect(text).not.toContain(stale);
  }
  expect(form.querySelectorAll("textarea")).toHaveLength(4);
  // 本体 #2279: id/name が無い入力欄は DevTools Issues に欄ごとに数えられる。
  expect([...form.querySelectorAll("textarea")].map((t) => t.getAttribute("name"))).toEqual(["good_point", "fix_points", "drill", "hitokoto"]);
});

// 送信内容は改善点1つ・コーチなら明日から何をするか（hitokoto）1つで、成功すると完了バナーが出る。
it("返答の送信内容は改善点1つとひとことを含む", async () => {
  let sentBody = "";
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") {
      sentBody = options.body ?? "";
      return responded;
    }
    return base;
  });
  await renderPage();
  const areas = [...responseForm().querySelectorAll("textarea")] as HTMLTextAreaElement[];
  expect(areas).toHaveLength(4);
  await fillTextarea(areas[0], "腕振りが良い");
  await fillTextarea(areas[1], "接地を直す");
  await fillTextarea(areas[2], "もも上げ");
  await fillTextarea(areas[3], "次は抜き脚だけ意識してみましょう");
  await act(async () => submitButton("返答を送る").click());
  const payload = JSON.parse(sentBody);
  expect(payload.good_point).toBe("腕振りが良い");
  expect(payload.fix_points).toEqual(["接地を直す"]);
  expect(payload.drill).toBe("もも上げ");
  expect(payload.hitokoto).toBe("次は抜き脚だけ意識してみましょう");
  expect(document.querySelector('[role="status"]')?.textContent).toContain("返答を送りました");
});

// 本体 #1067 W2: コーチなら明日から何をするか（hitokoto）が空だと送れず、その欄の下に指摘が出る（サーバーが 422 を返した想定）。
it("W2: コーチなら明日から何をするかが空だと送信できず、その欄に指摘が出る", async () => {
  let sentBody = "";
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") {
      const payload = JSON.parse(options.body ?? "{}");
      sentBody = JSON.stringify(payload);
      if (!payload.hitokoto) {
        throw new ApiRequestError(422, {
          error: { code: "validation_error", message: "入力を確認してください", fields: { hitokoto: "コーチなら明日から何をするかを入力してください" } },
        });
      }
      return responded;
    }
    return base;
  });
  await renderPage();
  const areas = [...responseForm().querySelectorAll("textarea")] as HTMLTextAreaElement[];
  await fillTextarea(areas[0], "腕振りが良い");
  await fillTextarea(areas[1], "接地を直す");
  await fillTextarea(areas[2], "もも上げ");
  // コーチなら明日から何をするか（hitokoto）は空のまま送る。
  expect(submitButton("返答を送る").disabled).toBe(true);
  await act(async () => submitButton("返答を送る").form!.requestSubmit());
  expect(JSON.parse(sentBody).hitokoto).toBe("");
  expect(document.querySelector('[role="status"]')).toBeNull();
  // 指摘は「コーチなら明日から何をするか」の欄（同じ label の中）に出る。
  const label = areas[3].closest("label")!;
  expect(label.querySelector("span.font-semibold")?.textContent).toBe("コーチなら明日から何をするか");
  expect(label.textContent).toContain("コーチなら明日から何をするかを入力してください");
});

it("添削をはじめると入力欄を表示する", async () => {
  apiFetch.mockImplementation(async (path: string, options?: { method?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    return options?.method === "POST" ? base : { ...base, started_at: null };
  });
  await renderPage();
  expect(container.textContent).not.toContain("返答を送る");
  await act(async () => submitButton("添削をはじめる").click());
  expect(apiFetch).toHaveBeenCalledWith("/v1/coach/requests/r1/start", { method: "POST", token: "t" });
  expect(container.textContent).toContain("返答を送る");
});

// 本体 #916 B1・B4: コーチ（en）には、選手の相談文が英語メイン＋日本語原文の併記で出る。英訳が無い（国内コーチ）ときは原文だけ。
it("B1: コーチ（en）には相談文が英語メイン＋日本語原文の併記で出る", async () => {
  localeState.value = "en";
  apiFetch.mockResolvedValue({ ...base, question_en: "My start is slow" });
  await renderPage();
  expect(container.textContent).toContain("My start is slow");
  expect(container.querySelector("p[lang='ja']")?.textContent).toBe("原文: スタートが遅いです");
  expect(questionHeadings()).not.toContain("Your question");
  expect(questionHeadings()).not.toContain("相談内容");
});
it("B4: 英訳が null なら、en でも原文だけ", async () => {
  localeState.value = "en";
  apiFetch.mockResolvedValue({ ...base, question_en: null });
  await renderPage();
  expect(container.textContent).toContain("スタートが遅いです");
  expect(container.querySelector("p[lang='ja']")).toBeNull();
});

// 本体 #1068: 「依頼内容」枠の中に「相談内容」の見出しは出さない（本文・作成日時・選手情報は従来どおり）。
function questionHeadings() {
  const section = container.querySelector("section[aria-label='選手の依頼'], section[aria-label=\"Athlete's request\"]")!;
  expect(section).not.toBeNull();
  return [...section.querySelectorAll("h1, h2, h3, h4, h5, h6")].map((h) => h.textContent);
}

it("依頼内容（動画→相談文）は吹き出しにせず上にまとめ、自分の回答は1枚のドキュメントで出し、末尾リンクを出さない（本体 #984）", async () => {
  apiFetch.mockImplementation(async (path: string) => path.includes("/consultations") ? emptyRoom : { ...responded, status: "returned", video_url: "https://example.com/run.mp4", thumbnail_url: "https://example.com/run.jpg" });
  await renderPage();
  const question = [...container.querySelectorAll("p")].find((p) => p.textContent === base.question)!;
  const request = question.closest('section[aria-label="選手の依頼"]')!;
  expect(request).not.toBeNull();
  expect(request.querySelector("time")?.getAttribute("datetime")).toBe(base.created_at);
  expect(questionHeadings()).not.toContain("相談内容");
  expect(container.querySelector(".justify-start, .justify-end")).toBeNull();
  expect(container.querySelector("h1")?.parentElement?.textContent).not.toContain(base.question);
  const video = container.querySelector("video")!;
  expect(video.closest("section")).toBe(request);
  expect(video.controls).toBe(true);
  expect(video.playsInline).toBe(true);
  expect(video.getAttribute("poster")).toBe("https://example.com/run.jpg");
  expect(video.classList).toContain("max-w-[180px]");
  expect(video.classList).toContain("max-h-[220px]");
  expect(video.classList).toContain("mx-auto");
  expect(video.compareDocumentPosition(question) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  const response = [...container.querySelectorAll("h3")].find((h) => h.textContent === "良い点")!.closest("article")!;
  expect(question.compareDocumentPosition(response) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(response.querySelector("h2")?.textContent).toBe("あなたの回答");
  // スタンダード回答にはプレミアムの回答内コンテキストを出さない（本体 #1893）。
  expect(response.querySelector('[data-testid^="premium-answer-context-"]')).toBeNull();
  expect(container.textContent).not.toContain("コーチ画面へ");
  expect(container.querySelector('a[href="/coach"]')).toBeNull();
});

it("返答前は空の返答を出さず、期限とフォームを従来どおり出す", async () => {
  apiFetch.mockResolvedValue(base);
  await renderPage();
  expect(container.querySelectorAll("time")).toHaveLength(1);
  expect(container.querySelector("article")).toBeNull();
  expect(container.textContent).toContain("返却期限");
  expect(responseForm()).toBeTruthy();
  expect(container.textContent).not.toContain("コーチ画面へ");
});

function expectOverlay() {
  // 本体 #2095：上部ではなく画面中央のカードで出す。
  const banner = document.querySelector('[role="status"]')!;
  const overlay = banner.parentElement!;
  expect(overlay.parentElement).toBe(document.body);
  expect(container.contains(banner)).toBe(false);
  for (const name of ["fixed", "inset-0", "z-50", "pointer-events-none", "items-center", "justify-center"]) {
    expect(overlay.classList.contains(name)).toBe(true);
  }
  for (const name of ["max-w-md", "border-emerald-500/60", "bg-emerald-950/90"]) {
    expect(banner.classList.contains(name)).toBe(true);
  }
  expect(banner.querySelector('svg[aria-hidden="true"]')).not.toBeNull();
}

async function expectBannerExpires(remainingText: string) {
  await act(async () => vi.advanceTimersByTime(2999));
  expect(document.querySelector('[role="status"]')).not.toBeNull();
  await act(async () => vi.advanceTimersByTime(1));
  expect(document.querySelector('[role="status"]')).toBeNull();
  expect(container.textContent).toContain(remainingText);
  await renderPage();
  await act(async () => vi.advanceTimersByTime(6000));
  expect(document.querySelector('[role="status"]')).toBeNull();
  expect(container.textContent).toContain(remainingText);
}

it("英語の Response sent もページ先頭に出て消えない", async () => {
  localeState.value = "en";
  apiFetch.mockImplementation(async (path: string, options?: { method?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") return responded;
    return base;
  });
  await renderPage();
  await fillStandard("練習しましょう");
  await act(async () => submitButton("Send response").click());
  const banner = document.querySelector('[role="status"]')!;
  expect(banner.textContent).toContain("Response sent");
  expect(container.contains(banner)).toBe(true);
  expect(submitButton("Send response").compareDocumentPosition(banner) & Node.DOCUMENT_POSITION_PRECEDING).toBeTruthy();
  expect(scroll).toHaveBeenCalled();
  await act(async () => vi.advanceTimersByTime(6000));
  expect(document.querySelector('[role="status"]')?.textContent).toContain("Response sent");
  expect(container.textContent).toContain("腕振りが良い");
});

it("差し戻しの送信に失敗したらバナーは出ない", async () => {
  apiFetch.mockImplementation(async (_path: string, options?: { method?: string }) => {
    if (options?.method === "POST") throw new Error("送信に失敗しました");
    return base;
  });
  await renderPage();
  await fillTextarea(container.querySelector("details textarea")!, "どこが分からないか具体的に教えてください");
  await act(async () => submitButton("質問を付けて差し戻す").click());
  expect(document.querySelector('[role="status"]')).toBeNull();
  expect(container.textContent).toContain("送信に失敗しました");
  expect(scroll).not.toHaveBeenCalled();
});

// 本体 #1067 W1: 4欄が 良い点→改善点→おすすめのドリル→コーチなら明日から何をするか の順で出て、キュー等の欄は無く、送信に cue 等のキーを含めない。
it("W1: 回答の型の4欄が順に出て、送信内容に cue・success_criteria・next_video が入らない", async () => {
  let sentBody = "";
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") {
      sentBody = options.body ?? "";
      return responded;
    }
    return base;
  });
  await renderPage();
  const form = responseForm();
  const fields = [...form.querySelectorAll("label")].filter((l) => l.querySelector("textarea"));
  expect(fields.map((l) => l.querySelector("span.font-semibold")?.textContent)).toEqual(["良い点", "改善点", "おすすめのドリル", "コーチなら明日から何をするか"]);
  for (const stale of ["キュー", "成功の目安", "次に撮る動画", "一言診断", "ボトルネック"]) {
    expect(form.textContent).not.toContain(stale);
  }
  // 各欄の入力補助（プレースホルダー）は固定の文言。
  expect([...form.querySelectorAll("textarea")].map((a) => a.getAttribute("placeholder"))).toEqual([null, null, null, null]);
  const values = ["良い", "課題", "ドリル 10秒×3本", "明日からこうする"];
  const areas = [...form.querySelectorAll("textarea")] as HTMLTextAreaElement[];
  for (const [i, v] of values.entries()) await fillTextarea(areas[i], v);
  await act(async () => submitButton("返答を送る").click());
  const payload = JSON.parse(sentBody);
  expect(payload).toEqual({
    good_point: "良い",
    fix_points: ["課題"],
    drill: "ドリル 10秒×3本",
    hitokoto: "明日からこうする",
    annotation_photo_ids: [],
  });
  for (const key of ["cue", "success_criteria", "next_video"]) {
    expect(key in payload).toBe(false);
  }
  expect(document.querySelector('[role="status"]')?.textContent).toContain("返答を送りました");
});

// 本体 #1176 T1・T2: ドリル欄だけに書き方の補助文が常時出て、aria-describedby でドリル欄と紐付く。他の3欄には補助文が付かない。
it("T1・T2: ドリル欄に具体的な例の placeholder と補助文が付き、他の3欄には補助文が無い", async () => {
  apiFetch.mockImplementation(async (path: string) => (path.includes("/consultations") ? emptyRoom : base));
  await renderPage();
  const form = responseForm();
  const helpText = "ドリル名・意図（どの改善点のためか）・やり方・回数やセット数・意識するポイントを書いてください";
  const areas = [...form.querySelectorAll("textarea")] as HTMLTextAreaElement[];
  const drillArea = areas[2];
  expect(drillArea.closest("label")?.querySelector("span.font-semibold")?.textContent).toBe("おすすめのドリル");
  expect(drillArea.getAttribute("placeholder")).toBeNull();
  const describedBy = drillArea.getAttribute("aria-describedby");
  expect(describedBy).toBeTruthy();
  const help = document.getElementById(describedBy!);
  expect(help?.textContent).toBe(helpText);
  // 補助文はドリル欄の label の中（欄の直下）に常時出ている。
  expect(drillArea.closest("label")?.contains(help!)).toBe(true);
  expect(form.textContent?.split(helpText).length).toBe(2);
  for (const i of [0, 1, 3]) {
    expect(areas[i].hasAttribute("aria-describedby")).toBe(false);
    expect(areas[i].closest("label")?.textContent).not.toContain(helpText);
  }
});

// 本体 #1013 補足 B5: 申込の選手情報は、値のある項目だけが相談内容と並んで出る。
it("B5: 値のある選手情報だけが相談内容と並んで表示される", async () => {
  const withInfo = { ...base, focus_note: "接地で地面を押すこと", pb: "11秒20（2025年）", goal_time: null, wind_speed: "+1.2", body_condition: "" } as unknown as CoachReviewRequest;
  apiFetch.mockImplementation(async (path: string) => (path.includes("/consultations") ? emptyRoom : withInfo));
  await renderPage();
  const request = container.querySelector('section[aria-label="選手の依頼"]')!;
  const info = request.querySelector('dl[aria-label="選手情報"]')!;
  // 本体 #1201 T7：並びはフォームと同じ「自己ベスト → 風速 → 目標タイム → 意識していること」。値のある項目だけ出る。
  expect([...info.querySelectorAll("dt")].map((d) => d.textContent)).toEqual(["自己ベスト", "風速", "意識していること"]);
  expect([...info.querySelectorAll("dd")].map((d) => d.textContent)).toEqual(["11秒20（2025年）", "+1.2", "接地で地面を押すこと"]);
  expect(request.textContent).toContain("スタートが遅いです");
  expect(questionHeadings()).not.toContain("相談内容");
  expect(request.textContent).not.toContain("目標タイム");
  expect(request.textContent).not.toContain("その時の体のコンディション");
});

// 本体 #1201 T7：コンディションは入力をやめたが、値のある既存依頼では従来どおり最後の行に出る。
it("#1201 T7: 全項目のある既存依頼は（どの選手か）→自己ベスト→風速→目標タイム→意識していること→コンディションの順", async () => {
  const legacy = { ...base, subject_description: "3レーン", focus_note: "接地で地面を押すこと", pb: "11秒20（2025年）", goal_time: "10秒台", wind_speed: "+1.2", body_condition: "前日に脚が張っていた" } as unknown as CoachReviewRequest;
  apiFetch.mockImplementation(async (path: string) => (path.includes("/consultations") ? emptyRoom : legacy));
  await renderPage();
  const info = container.querySelector('section[aria-label="選手の依頼"] dl[aria-label="選手情報"]')!;
  expect([...info.querySelectorAll("dt")].map((d) => d.textContent)).toEqual(["動画の中でどの選手か", "自己ベスト", "風速", "目標タイム", "意識していること", "その時の体のコンディション"]);
  expect([...info.querySelectorAll("dd")].at(-1)?.textContent).toBe("前日に脚が張っていた");
});

it("B5: 選手情報が1つも無い依頼（過去の申込）は、選手情報の欄を出さない", async () => {
  apiFetch.mockImplementation(async (path: string) => (path.includes("/consultations") ? emptyRoom : base));
  await renderPage();
  expect(container.querySelector('dl[aria-label="選手情報"]')).toBeNull();
  expect(container.textContent).not.toContain("意識していること");
  expect(container.textContent).toContain("スタートが遅いです");
});

// 本体 #1175 T9：コーチ側では「動画の中でどの選手か」を選手情報の先頭行に出す（意識していることより上）。値の無い既存依頼では出さない。
it("T9: 動画の中でどの選手かは選手情報の先頭行に出る", async () => {
  const withSubject = { ...base, subject_description: "3レーン、青いユニフォーム", focus_note: "接地で地面を押すこと", pb: "11秒20（2025年）" } as unknown as CoachReviewRequest;
  apiFetch.mockImplementation(async (path: string) => (path.includes("/consultations") ? emptyRoom : withSubject));
  await renderPage();
  const info = container.querySelector('section[aria-label="選手の依頼"] dl[aria-label="選手情報"]')!;
  expect([...info.querySelectorAll("dt")].map((d) => d.textContent)).toEqual(["動画の中でどの選手か", "自己ベスト", "意識していること"]);
  expect(info.querySelector("dd")?.textContent).toBe("3レーン、青いユニフォーム");
});

it("T9: 動画の中でどの選手かだけがある依頼でも選手情報の欄が出て、null の既存依頼では出ない", async () => {
  const onlySubject = { ...base, subject_description: "私だけが映っています" } as unknown as CoachReviewRequest;
  apiFetch.mockImplementation(async (path: string) => (path.includes("/consultations") ? emptyRoom : onlySubject));
  await renderPage();
  expect([...container.querySelectorAll('dl[aria-label="選手情報"] dt')].map((d) => d.textContent)).toEqual(["動画の中でどの選手か"]);
});

// 本体 #1086 W5：依頼に固定した追加項目が、固定の4項目の後に回答欄として出て、送信内容に順に入る。
it("W5: 依頼に固定した追加項目の欄が固定4項目の後に出て、本文を順に送る", async () => {
  let sentBody = "";
  const withItems = { ...base, offer_items: ["スタート局面の詳しい分析", "Second half"] } as CoachReviewRequest;
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") {
      sentBody = options.body ?? "";
      return responded;
    }
    return withItems;
  });
  await renderPage();
  const form = responseForm();
  const fields = [...form.querySelectorAll("label")].filter((l) => l.querySelector("textarea"));
  expect(fields.map((l) => l.querySelector("span.font-semibold")?.textContent)).toEqual([
    "良い点", "改善点", "おすすめのドリル", "コーチなら明日から何をするか", "スタート局面の詳しい分析", "Second half",
  ]);
  const areas = [...form.querySelectorAll("textarea")] as HTMLTextAreaElement[];
  for (const [i, v] of ["良い", "課題", "ドリル", "明日から", "低く出る", "後半は腕"].entries()) await fillTextarea(areas[i], v);
  await act(async () => submitButton("返答を送る").click());
  expect(JSON.parse(sentBody).offer_items).toEqual(["低く出る", "後半は腕"]);
});

it("W5: 追加項目のない依頼は従来どおり4欄だけで、offer_items を送らない", async () => {
  let sentBody = "";
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") {
      sentBody = options.body ?? "";
      return responded;
    }
    return { ...base, offer_items: [] };
  });
  await renderPage();
  const form = responseForm();
  expect(form.querySelectorAll("textarea")).toHaveLength(4);
  const areas = [...form.querySelectorAll("textarea")] as HTMLTextAreaElement[];
  for (const [i, v] of ["良い", "課題", "ドリル", "明日から"].entries()) await fillTextarea(areas[i], v);
  await act(async () => submitButton("返答を送る").click());
  expect("offer_items" in JSON.parse(sentBody)).toBe(false);
});

it("W5: 追加項目の欄のエラーはその欄の下に出る", async () => {
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") throw new ApiRequestError(422, { error: { code: "validation_error", message: "入力を確認してください", fields: { "offer_items.0": "「スタート局面の詳しい分析」を入力してください" } } });
    return { ...base, offer_items: ["スタート局面の詳しい分析"] };
  });
  await renderPage();
  const areas = [...responseForm().querySelectorAll("textarea")] as HTMLTextAreaElement[];
  for (const [i, v] of ["良い", "課題", "ドリル", "明日から"].entries()) await fillTextarea(areas[i], v);
  await act(async () => submitButton("返答を送る").click());
  const label = [...responseForm().querySelectorAll("label")].find((l) => l.querySelector("span.font-semibold")?.textContent === "スタート局面の詳しい分析")!;
  expect(label.textContent).toContain("「スタート局面の詳しい分析」を入力してください");
});

// プレミアム（本体 #1053 補足）：動画はグループごとに出し、各グループの意識・目的と、レース全体のグループの動画のタイム等を併記する（T8）。
// 返却はグループごとの自由記入＋最後のまとめ（T9）。旧形の一言診断・枠は出さない。
const premiumRequest = {
  ...base,
  plan: "premium",
  question: "",
  pb: "10秒98",
  goal_time: "10秒80",
  video_count: 3,
  premium_groups: [
    { position: 1, kind: "race", title: "レース全体", focus_note: "後半の失速を減らしたい", videos: [
      { position: 1, video_url: "https://example.test/1.mp4", thumbnail_url: null, race_time: "11秒02", wind_speed: "+1.2", body_condition: "脚が張っていた", subject_description: "3レーン、青いユニフォーム" },
    ] },
    { position: 2, kind: "practice", title: "ミニハードル", focus_note: "接地を体の真下に", videos: [
      { position: 2, video_url: "https://example.test/2.mp4", thumbnail_url: null, subject_description: "画面の手前、黒いスパイク" },
      { position: 3, video_url: "https://example.test/3.mp4", thumbnail_url: null, subject_description: null },
    ] },
  ],
} as unknown as CoachReviewRequest;

it("プレミアム：グループごとに動画と意識・目的・レースの入力を出し、返却はグループごとの記入と最後のまとめ", async () => {
  const sent: unknown[] = [];
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") {
      sent.push(JSON.parse(options.body ?? "{}"));
      return {
        ...premiumRequest,
        status: "returned",
        response: { ...responded.response, good_point: null, fix_points: null, drill: null, hitokoto: null, summary: "全体のまとめ",
          sections: [{ group_position: 1, title: "レース全体", body: "レースの回答" }, { group_position: 2, title: "ミニハードル", body: "練習の回答" }] },
      };
    }
    return premiumRequest;
  });
  await renderPage();
  const groups = container.querySelector('[data-testid="premium-video-groups"]')!;
  const race = groups.querySelector('[data-testid="premium-group-1"]')!.textContent!;
  const practice = groups.querySelector('[data-testid="premium-group-2"]')!.textContent!;
  expect(race).toContain("レース全体");
  expect(race).toContain("後半の失速を減らしたい");
  expect(race).toContain("11秒02");
  expect(race).toContain("+1.2");
  expect(practice).toContain("ミニハードル");
  expect(practice).toContain("接地を体の真下に");
  // 本体 #1175 T9：動画の中でどの選手かは動画ごとの先頭行。レース情報の無いグループでも出て、null の動画では出ない。
  const rowLabels = (group: string) => [...groups.querySelectorAll(`[data-testid="${group}"] li`)].map((li) => [...li.querySelectorAll("dt")].map((d) => d.textContent));
  expect(rowLabels("premium-group-1")).toEqual([["動画の中でどの選手か", "この時のタイム", "風速", "その時の体のコンディション"]]);
  expect(rowLabels("premium-group-2")).toEqual([["動画の中でどの選手か"], []]);
  expect(practice).toContain("画面の手前、黒いスパイク");
  expect(practice).not.toContain("この時のタイム");
  expect(container.textContent).toContain("10秒98");

  const form = container.querySelector('[data-testid="premium-response-form"]') as HTMLFormElement;
  const labels = [...form.querySelectorAll("label > span.font-semibold")].map((s) => s.textContent);
  expect(labels).toEqual(["レース全体", "ミニハードル", "まとめ"]);
  expect(form.textContent).not.toContain("一言診断");
  const areas = [...form.querySelectorAll("textarea")] as HTMLTextAreaElement[];
  // 本体 #2279: id/name が無い入力欄は DevTools Issues に欄ごとに数えられる。
  expect(areas.map((t) => t.getAttribute("name"))).toEqual(["sections.1", "sections.2", "summary"]);
  await fillTextarea(areas[0], "レースの回答");
  await fillTextarea(areas[1], "練習の回答");
  await fillTextarea(areas[2], "全体のまとめ");
  await act(async () => submitButton("回答を送る").click());
  expect(sent).toEqual([{ sections: [{ group_position: 1, body: "レースの回答", annotation_photo_ids: [] }, { group_position: 2, body: "練習の回答", annotation_photo_ids: [] }], summary: "全体のまとめ" }]);
  // 返却後の表示：グループごとの記入のあと、まとめが末尾に出る。
  const article = container.querySelector('article[aria-label="コーチの回答"]')!;
  const text = article.textContent!;
  expect(text.indexOf("レースの回答")).toBeLessThan(text.indexOf("練習の回答"));
  expect(text.indexOf("練習の回答")).toBeLessThan(text.indexOf("全体のまとめ"));
  expect(article.querySelector('[data-testid="premium-summary"]')?.textContent).toContain("まとめ");
});

// 本体 #1893：コーチ本人の回答確認でも、選手側と同じくグループごとに質問文と動画を回答本文の前に付ける。
it("プレミアム返却後：回答カード内の各グループに質問文と動画が回答より前に出て、まとめは最後", async () => {
  const answered = {
    ...premiumRequest,
    status: "returned",
    response: { ...responded.response, good_point: null, fix_points: null, drill: null, hitokoto: null, summary: "全体のまとめ",
      sections: [{ group_position: 1, title: "レース全体", body: "レースの回答" }, { group_position: 2, title: "ミニハードル", body: "練習の回答" }] },
  } as unknown as CoachReviewRequest;
  apiFetch.mockImplementation(async (path: string) => (path.includes("/consultations") ? emptyRoom : answered));
  await renderPage();
  const article = container.querySelector('article[aria-label="コーチの回答"]')!;
  const context1 = article.querySelector('[data-testid="premium-answer-context-1"]')!;
  const context2 = article.querySelector('[data-testid="premium-answer-context-2"]')!;
  expect(context1.textContent).toContain("後半の失速を減らしたい");
  expect(context1.querySelector("video")?.getAttribute("src")).toBe("https://example.test/1.mp4");
  expect(context2.textContent).toContain("接地を体の真下に");
  expect([...context2.querySelectorAll("video")].map((v) => v.getAttribute("src")))
    .toEqual(["https://example.test/2.mp4", "https://example.test/3.mp4"]);
  const text = article.textContent!;
  expect(text.indexOf("後半の失速を減らしたい")).toBeLessThan(text.indexOf("レースの回答"));
  expect(text.indexOf("接地を体の真下に")).toBeLessThan(text.indexOf("練習の回答"));
  expect(text.indexOf("練習の回答")).toBeLessThan(text.indexOf("全体のまとめ"));
});

it("プレミアム返却後・動画削除済み：回答カード内にも削除済み注記が出て動画は出ない", async () => {
  const purged = {
    ...premiumRequest,
    status: "returned",
    videos_purged: true,
    premium_groups: premiumRequest.premium_groups!.map((group) => ({
      ...group,
      videos: group.videos.map((video) => ({ ...video, video_url: null })),
    })),
    response: { ...responded.response, good_point: null, fix_points: null, drill: null, hitokoto: null, summary: "全体のまとめ",
      sections: [{ group_position: 1, title: "レース全体", body: "レースの回答" }, { group_position: 2, title: "ミニハードル", body: "練習の回答" }] },
  } as unknown as CoachReviewRequest;
  apiFetch.mockImplementation(async (path: string) => (path.includes("/consultations") ? emptyRoom : purged));
  await renderPage();
  const article = container.querySelector('article[aria-label="コーチの回答"]')!;
  expect(article.querySelector('[data-testid="premium-answer-context-1"]')?.textContent)
    .toContain("動画は削除済みです。回答の文章は引き続き見られます。動画は復元できません。");
  expect(article.querySelector('[data-testid="premium-answer-context-2"]')?.textContent)
    .toContain("動画は削除済みです。回答の文章は引き続き見られます。動画は復元できません。");
  expect(article.querySelector("video")).toBeNull();
  expect(article.textContent).toContain("レースの回答");
});

// 本体 #1269 T3：グループの記入の見出しは「意識していること・目的・見てほしいこと」。値の無いグループでは見出しごと出ない。
it("#1269 T3: プレミアムのグループ記入の見出しが新しい文言で、値の無いグループには出ない", async () => {
  const groupsReq = {
    ...premiumRequest,
    premium_groups: [
      { ...premiumRequest.premium_groups![0], focus_note: "後半の失速を減らしたい。接地の仕方を見てほしい" },
      { ...premiumRequest.premium_groups![1], focus_note: null },
    ],
  } as unknown as CoachReviewRequest;
  apiFetch.mockImplementation(async (path: string) => (path.includes("/consultations") ? emptyRoom : groupsReq));
  await renderPage();
  const g1 = container.querySelector('[data-testid="premium-group-1"]')!.textContent!;
  const g2 = container.querySelector('[data-testid="premium-group-2"]')!.textContent!;
  expect(g1).toContain("意識していること・目的・見てほしいこと");
  expect(g1).toContain("後半の失速を減らしたい。接地の仕方を見てほしい");
  expect(g2).not.toContain("意識していること");
});
it("#1269 T5: 英語表示では見出しが英訳で出る", async () => {
  const { installEnglish, setActiveLocale } = await import("@/lib/i18n");
  const { en } = await import("@/lib/i18n-en");
  installEnglish(en);
  setActiveLocale("en");
  localeState.value = "en";
  try {
    apiFetch.mockImplementation(async (path: string) => (path.includes("/consultations") ? emptyRoom : premiumRequest));
    await renderPage();
    const g1 = container.querySelector('[data-testid="premium-group-1"]')!.textContent!;
    expect(g1).toContain("Focus, purpose, or what to look at");
    expect(g1).not.toContain("見てほしいこと");
  } finally {
    setActiveLocale("ja");
  }
});

// 本体 #1153：コーチの添削回答では、自分のレッスンや公開している SNS への案内は警告なしで送れる。私的な誘導は初回だけ警告で止める。
async function fillStandard(text: string) {
  const areas = [...responseForm().querySelectorAll("textarea")] as HTMLTextAreaElement[];
  await fillTextarea(areas[0], "腕振りが良い");
  await fillTextarea(areas[1], "接地を直す");
  await fillTextarea(areas[2], "もも上げ");
  await fillTextarea(areas[3], text);
}

const newContactNote = "URL・メールアドレス・電話番号・SNS の ID など、連絡先そのものは書けません。自分のレッスンや、公開しているホームページへの案内はできます。";

it("#1153 スタンダード：公開先への案内文は警告なしで送れ、新しい注意文が出る", async () => {
  const posts: string[] = [];
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") {
      posts.push(options.body ?? "");
      return responded;
    }
    return base;
  });
  await renderPage();
  expect(responseForm().textContent).toContain(newContactNote);
  await fillStandard("個人レッスンもやっています。Instagramで練習動画を公開しています。プロフィールのリンクを見てください");
  await act(async () => submitButton("返答を送る").click());
  expect(posts).toHaveLength(1);
  expect(JSON.parse(posts[0]).hitokoto).toContain("個人レッスンもやっています");
  expect(container.querySelector('[role="alert"]')).toBeNull();
});

it("#1153 スタンダード：私的な誘導は初回だけ警告で止め、同じ文でもう一度押すと送る", async () => {
  const posts: string[] = [];
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") {
      posts.push(options.body ?? "");
      return responded;
    }
    return base;
  });
  await renderPage();
  await fillStandard("続きは LINE交換しましょう");
  await act(async () => submitButton("返答を送る").click());
  expect(posts).toHaveLength(0);
  const alert = container.querySelector('[role="alert"]')?.textContent ?? "";
  expect(alert).toContain("外で個別に連絡を取り合うように読める言葉が入っています。");
  expect(alert).not.toContain("外の連絡手段へ誘うように読める言葉");
  await act(async () => submitButton("返答を送る").click());
  expect(posts).toHaveLength(1);
});

it("#1153 en：注意文と警告文が英語で出る", async () => {
  localeState.value = "en";
  apiFetch.mockImplementation(async (path: string, options?: { method?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    return base;
  });
  await renderPage();
  expect(container.textContent).toContain("You may mention your own lessons and your public website");
});

it("#1153 プレミアム：新しい注意文が出て、公開先の案内は警告なし・私的な誘導は初回だけ警告", async () => {
  const sent: unknown[] = [];
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") {
      sent.push(JSON.parse(options.body ?? "{}"));
      return { ...premiumRequest, status: "returned", response: { ...responded.response, summary: "まとめ", sections: [] } };
    }
    return premiumRequest;
  });
  await renderPage();
  const form = container.querySelector('[data-testid="premium-response-form"]') as HTMLFormElement;
  expect(form.textContent).toContain(newContactNote);
  const areas = [...form.querySelectorAll("textarea")] as HTMLTextAreaElement[];
  await fillTextarea(areas[0], "レースの回答");
  await fillTextarea(areas[1], "練習の回答");
  await fillTextarea(areas[2], "DMください");
  await act(async () => submitButton("回答を送る").click());
  expect(sent).toHaveLength(0);
  expect(form.querySelector('[role="alert"]')?.textContent).toContain("外で個別に連絡を取り合うように読める言葉が入っています。");
  await fillTextarea(areas[2], "個別指導も受け付けています。TikTok でもドリルを出しています");
  await act(async () => submitButton("回答を送る").click());
  expect(sent).toHaveLength(1);
});

// 本体 #1181 T10：clarifying の依頼に補足フォームを出し、送ると消えて補足が回答の最後に出る。文字数の上限は1000。
it("T10: 確認質問が届いた依頼で補足フォームが出て、送ると消える", async () => {
  const clarifying = {
    ...responded,
    status: "clarifying",
    work_order: undefined,
    response: { ...responded.response, clarify_body: "ドリルの間隔は何mですか", clarify_requested_at: "2026-11-14T10:00:00+09:00" },
  } as unknown as CoachReviewRequest;
  const answered = {
    ...clarifying,
    status: "returned",
    response: { ...(clarifying.response as object), clarification: "1.5m 間隔です", clarified_at: "2026-11-14T11:00:00+09:00" },
  } as unknown as CoachReviewRequest;
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST" && path.endsWith("/clarification")) return answered;
    return clarifying;
  });
  await renderPage();
  const form = container.querySelector('form[aria-label="補足を書く"]') as HTMLFormElement;
  expect(form).not.toBeNull();
  expect(form.textContent).toContain("選手から確認質問が届きました");
  expect(container.querySelector("article")!.textContent).toContain("ドリルの間隔は何mですか");
  const textarea = form.querySelector("textarea") as HTMLTextAreaElement;
  const button = form.querySelector('button[type="submit"]') as HTMLButtonElement;
  expect(form.textContent).toContain("0/1000");
  expect(button.disabled).toBe(true);
  await fillTextarea(textarea, "あ".repeat(1001));
  expect(form.textContent).toContain("1001/1000");
  expect(button.disabled).toBe(false);
  expect(form.textContent).toContain("1文字オーバー");
  await act(async () => button.click());
  expect(document.activeElement).toBe(textarea);
  expect(apiFetch.mock.calls.some(([path, options]) => options?.method === "POST" && path.endsWith("/clarification"))).toBe(false);
  await fillTextarea(textarea, "あ".repeat(1000));
  expect(button.disabled).toBe(false);
  await fillTextarea(textarea, "1.5m 間隔です");
  await act(async () => {
    form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  });
  const call = apiFetch.mock.calls.find(([path, options]) => String(path).endsWith("/clarification") && options?.method === "POST")!;
  expect(JSON.parse(call[1].body)).toEqual({ clarification: "1.5m 間隔です" });
  expect(container.querySelector('form[aria-label="補足を書く"]')).toBeNull();
  expect(document.querySelector('[role="status"]')?.textContent).toContain("補足を送りました");
  const article = container.querySelector("article")!;
  expect(article.textContent).toContain("コーチの補足");
  expect(article.textContent).toContain("1.5m 間隔です");
});

it("T10: 補足の送信で連絡先の指摘が返ると、その文言を出してフォームは残る", async () => {
  const clarifying = {
    ...responded,
    status: "clarifying",
    response: { ...responded.response, clarify_body: "質問", clarify_requested_at: "2026-11-14T10:00:00+09:00" },
  } as unknown as CoachReviewRequest;
  apiFetch.mockImplementation(async (path: string, options?: { method?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") {
      throw new ApiRequestError(422, { error: { code: "validation_error", message: "入力内容を確認してください", fields: { clarification: "URL・メールアドレス・電話番号・SNS の ID など、連絡先らしきものは書けません" } } });
    }
    return clarifying;
  });
  await renderPage();
  const form = container.querySelector('form[aria-label="補足を書く"]') as HTMLFormElement;
  await fillTextarea(form.querySelector("textarea") as HTMLTextAreaElement, "詳しくは coach@example.com へ");
  await act(async () => {
    form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  });
  expect(container.querySelector('form[aria-label="補足を書く"]')).not.toBeNull();
  expect(container.textContent).toContain("連絡先らしきものは書けません");
});

// 本体 #1597 T4：児童安全の運営連絡導線（依頼ID入り mailto）。
it("#1597 T4: 運営連絡導線の mailto に依頼IDと添付しない注意が入る", async () => {
  apiFetch.mockImplementation(async (path: string) => path.includes("/consultations") ? emptyRoom : { ...base, id: "req-1597" });
  await renderPage();
  expect(container.textContent).toContain("児童安全に関する運営への連絡");
  expect(container.textContent).toContain("当局へ直接通報し、運営へは並行して知らせてください（運営の返信を待たないでください）");
  expect(container.textContent).toContain("ダウンロード・スクリーンショット・保存・転送をしないでください");
  const link = [...container.querySelectorAll("a")].find((a) => a.getAttribute("href")?.startsWith("mailto:tracktalk.office@gmail.com"));
  expect(link).toBeTruthy();
  const href = decodeURIComponent(link!.getAttribute("href")!);
  expect(href).toContain("児童安全に関する連絡（依頼ID: req-1597）");
  expect(href).toContain("依頼ID: req-1597");
  expect(href).toContain("ファイルを添付しないでください");
});

// 本体 #2093：下限を下げ、案内・カウンタを表示言語で分ける（日本語は文字数だけ、英語は単語数だけ）。
it("#2093: 日本語表示のスタンダードは文字数だけの案内・カウンタで、words案内を出さない", async () => {
  const posts: unknown[] = [];
  apiFetch.mockImplementation(async (path: string, options?: { method?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") posts.push(path);
    return { ...base, answer_min_length_version: 1 };
  });
  await renderPage();
  const form = responseForm();
  expect(form.textContent).toContain("回答は全体で330文字以上、目安は470文字です");
  expect(form.textContent).toContain("0/1000");
  expect(form.textContent).not.toContain("words");
  expect(submitButton("返答を送る").disabled).toBe(true);
  await act(async () => submitButton("返答を送る").form!.requestSubmit());
  expect(form.textContent).toContain("良い点は50文字以上で入力してください");
  expect(form.textContent).toContain("回答全体で330文字以上で入力してください");
  expect(form.textContent).not.toContain("words");
  expect(posts).toEqual([]);
});

it("#2093: 英語表示のスタンダードは単語数だけの案内・カウンタで、文字数案内を出さない", async () => {
  const { installEnglish, setActiveLocale } = await import("@/lib/i18n");
  const { en } = await import("@/lib/i18n-en");
  installEnglish(en);
  setActiveLocale("en");
  localeState.value = "en";
  try {
    apiFetch.mockImplementation(async (path: string) =>
      path.includes("/consultations") ? emptyRoom : { ...base, answer_min_length_version: 1 },
    );
    await renderPage();
    const form = [...container.querySelectorAll("form")].find((f) => f.textContent?.includes("170 words"))!;
    expect(form.textContent).toContain("Write at least 170 words in total, aiming for about 230 words");
    expect(form.textContent).not.toContain("characters");
    expect(form.textContent).not.toContain("/1000");
    const areas = [...form.querySelectorAll("textarea")] as HTMLTextAreaElement[];
    await fillTextarea(areas[0], "keep your hips tall");
    expect(form.textContent).toContain("4 words");
    await act(async () => {
      form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    });
    expect(form.textContent).toContain("Enter the strong point in at least 30 words.");
    expect(form.textContent).toContain("Enter at least 170 words in total.");
    expect(form.textContent).not.toContain("characters");
  } finally {
    setActiveLocale("ja");
  }
});

it("#2093: プレミアムのまとめは空欄不可で、100文字未満は送信前に止まる", async () => {
  const sent: unknown[] = [];
  const req = { ...premiumRequest, answer_min_length_version: 1 };
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") {
      sent.push(JSON.parse(options.body ?? "{}"));
      return { ...req, status: "returned", response: { ...responded.response, summary: "ま".repeat(100), sections: [] } };
    }
    return req;
  });
  await renderPage();
  const form = container.querySelector('[data-testid="premium-response-form"]') as HTMLFormElement;
  expect(form.textContent).toContain("各グループは200文字以上で、まとめは空欄にできず100文字以上で書いてください。");
  expect(form.textContent).not.toContain("words");
  const areas = [...form.querySelectorAll("textarea")] as HTMLTextAreaElement[];
  await fillTextarea(areas[0], "あ".repeat(199));
  await fillTextarea(areas[1], "い".repeat(200));
  expect(submitButton("回答を送る").disabled).toBe(true);
  await act(async () => submitButton("回答を送る").form!.requestSubmit());
  expect(form.textContent).toContain("このグループは200文字以上で入力してください");
  expect(form.textContent).toContain("まとめは100文字以上で入力してください");
  expect(sent).toEqual([]);
  await fillTextarea(areas[0], "あ".repeat(200));
  await fillTextarea(areas[2], "ま".repeat(99));
  expect(submitButton("回答を送る").disabled).toBe(true);
  await act(async () => submitButton("回答を送る").form!.requestSubmit());
  expect(form.textContent).toContain("まとめは100文字以上で入力してください");
  expect(sent).toEqual([]);
  await fillTextarea(areas[2], "ま".repeat(100));
  await act(async () => submitButton("回答を送る").click());
  expect(sent).toHaveLength(1);
});

it("#2093: 英語表示のプレミアムは単語数だけの案内・カウンタで、まとめ49 wordsは止まる", async () => {
  const { installEnglish, setActiveLocale } = await import("@/lib/i18n");
  const { en } = await import("@/lib/i18n-en");
  installEnglish(en);
  setActiveLocale("en");
  localeState.value = "en";
  const words = (n: number) => "word ".repeat(n).trim();
  try {
    const req = { ...premiumRequest, answer_min_length_version: 1 };
    const sent: unknown[] = [];
    apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
      if (!options?.method && path.includes("/consultations")) return emptyRoom;
      if (options?.method === "POST") {
        sent.push(JSON.parse(options.body ?? "{}"));
        return { ...req, status: "returned", response: { ...responded.response, summary: words(50), sections: [] } };
      }
      return req;
    });
    await renderPage();
    const form = container.querySelector('[data-testid="premium-response-form"]') as HTMLFormElement;
    expect(form.textContent).toContain("Write at least 100 words for each group and at least 50 words for the summary (the summary cannot be left blank).");
    expect(form.textContent).not.toContain("characters");
    expect(form.textContent).not.toContain("/2000");
    const areas = [...form.querySelectorAll("textarea")] as HTMLTextAreaElement[];
    await fillTextarea(areas[0], words(99));
    await fillTextarea(areas[1], words(100));
    await fillTextarea(areas[2], words(49));
    expect(form.textContent).toContain("99 words");
    await act(async () => {
      form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    });
    expect(form.textContent).toContain("Enter this group in at least 100 words.");
    expect(form.textContent).toContain("Enter the summary in at least 50 words.");
    expect(sent).toEqual([]);
    await fillTextarea(areas[0], words(100));
    await fillTextarea(areas[2], words(50));
    await act(async () => {
      form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    });
    expect(sent).toHaveLength(1);
  } finally {
    setActiveLocale("ja");
  }
});


// 本体 #2287：英語表示でも日本語本文は文字数で数えて表示し、判定と一致させる。合計も出す。
it("#2287: 英語表示で日本語本文は文字数表示になり、直すと赤字エラーが消える", async () => {
  const { installEnglish, setActiveLocale } = await import("@/lib/i18n");
  const { en } = await import("@/lib/i18n-en");
  installEnglish(en);
  setActiveLocale("en");
  localeState.value = "en";
  try {
    apiFetch.mockImplementation(async (path: string) =>
      path.includes("/consultations") ? emptyRoom : { ...base, answer_min_length_version: 1 },
    );
    await renderPage();
    const form = [...container.querySelectorAll("form")].find((f) => f.textContent?.includes("170 words"))!;
    const areas = [...form.querySelectorAll("textarea")] as HTMLTextAreaElement[];
    await fillTextarea(areas[0], "あ".repeat(60));
    expect(form.textContent).toContain("Write at least 330 characters in total");
    expect(form.textContent).toContain("Minimum met (60/50 characters)");
    expect(form.textContent).toContain("60/1000 characters");
    expect(form.textContent).toContain("Total: 60/330 characters");
    expect(form.textContent).not.toContain("minimum.170");
    expect(form.textContent).not.toContain("words");
    await act(async () => {
      form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    });
    expect(form.textContent).toContain("Enter the point to improve in at least 100 characters.");
    expect(form.textContent).toContain("Enter at least 330 characters in total.");
    // 下限を満たすまで直すと、再送信しなくても赤字エラーが消える。
    await fillTextarea(areas[1], "い".repeat(110));
    await fillTextarea(areas[2], "う".repeat(60));
    await fillTextarea(areas[3], "え".repeat(110));
    expect(form.textContent).not.toContain("Enter the point to improve in at least 100 characters.");
    expect(form.textContent).not.toContain("Enter at least 330 characters in total.");
    expect(form.textContent).toContain("Total: 340/330 characters");
  } finally {
    setActiveLocale("ja");
  }
});

// 本体 #2287：日本語表示でも英語本文は単語数で数えて表示する。
it("#2287: 日本語表示で英語本文は単語数表示になる", async () => {
  apiFetch.mockImplementation(async (path: string) =>
    path.includes("/consultations") ? emptyRoom : { ...base, answer_min_length_version: 1 },
  );
  await renderPage();
  const form = responseForm();
  const areas = [...form.querySelectorAll("textarea")] as HTMLTextAreaElement[];
  await fillTextarea(areas[0], "word ".repeat(30).trim());
  expect(form.textContent).toContain("回答は全体で170 words以上");
  expect(form.textContent).toContain("下限クリア（30/30 words）");
  expect(form.textContent).toContain("合計30/170 words");
  expect(submitButton("返答を送る").disabled).toBe(true);
  await act(async () => submitButton("返答を送る").form!.requestSubmit());
  expect(form.textContent).toContain("ドリルは30 words以上で入力してください");
  expect(form.textContent).toContain("回答全体で170 words以上で入力してください");
});

// 本体 #2287：上限超過はその場で警告し、送信前に止め、直すと警告と赤字エラーが消える。
it("#2287: スタンダードの上限超過をその場で警告し、直すと消える", async () => {
  const posts: unknown[] = [];
  apiFetch.mockImplementation(async (path: string, options?: { method?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") posts.push(path);
    return { ...base, answer_min_length_version: 1 };
  });
  await renderPage();
  const form = responseForm();
  const areas = [...form.querySelectorAll("textarea")] as HTMLTextAreaElement[];
  await fillTextarea(areas[0], "あ".repeat(1001));
  expect(form.textContent).toContain("1文字オーバー");
  expect(submitButton("返答を送る").disabled).toBe(true);
  await act(async () => submitButton("返答を送る").form!.requestSubmit());
  expect(form.textContent).toContain("良い点は1000文字以内で入力してください");
  expect(posts).toEqual([]);
  await fillTextarea(areas[0], "あ".repeat(100));
  expect(form.textContent).not.toContain("1文字オーバー");
  expect(form.textContent).not.toContain("良い点は1000文字以内で入力してください");
});

// 本体 #2287：プレミアムも合計表示・上限超過警告・エラー消去が同じ形。
it("#2287: プレミアムの合計表示と上限超過警告、直すと赤字エラーが消える", async () => {
  const sent: unknown[] = [];
  const req = { ...premiumRequest, answer_min_length_version: 1 };
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") sent.push(JSON.parse(options.body ?? "{}"));
    return req;
  });
  await renderPage();
  const form = container.querySelector('[data-testid="premium-response-form"]') as HTMLFormElement;
  const areas = [...form.querySelectorAll("textarea")] as HTMLTextAreaElement[];
  expect(submitButton("回答を送る").disabled).toBe(true);
  await act(async () => form.requestSubmit());
  expect(form.textContent).toContain("このグループは200文字以上で入力してください");
  expect(form.textContent).toContain("まとめは100文字以上で入力してください");
  await fillTextarea(areas[0], "あ".repeat(200));
  await fillTextarea(areas[1], "い".repeat(200));
  await fillTextarea(areas[2], "ま".repeat(100));
  expect(form.textContent).not.toContain("このグループは200文字以上で入力してください");
  expect(form.textContent).not.toContain("まとめは100文字以上で入力してください");
  expect(form.textContent).toContain("合計500/500字");
  await fillTextarea(areas[0], "あ".repeat(2001));
  expect(form.textContent).toContain("1文字オーバー");
  expect(submitButton("回答を送る").disabled).toBe(true);
  await act(async () => submitButton("回答を送る").form!.requestSubmit());
  expect(form.textContent).toContain("「レース全体」は2000文字以内で入力してください");
  expect(sent).toEqual([]);
  await fillTextarea(areas[0], "あ".repeat(200));
  expect(form.textContent).not.toContain("「レース全体」は2000文字以内で入力してください");
});

// #2392（本体 #2287）：プレミアム動画単位（版2）の下限エラーも、直したら入力中に消える。
it("#2392: プレミアム動画単位の下限エラーを直すと再送信なしで消える", async () => {
  const sent: unknown[] = [];
  const req = { ...premiumRequest, answer_min_length_version: 2 };
  apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") sent.push(JSON.parse(options.body ?? "{}"));
    return req;
  });
  await renderPage();
  const form = container.querySelector('[data-testid="premium-response-form"]') as HTMLFormElement;
  const areas = [...form.querySelectorAll("textarea")] as HTMLTextAreaElement[];
  await fillTextarea(areas[0], "あ".repeat(99));
  await fillTextarea(areas[1], "い".repeat(100));
  expect(submitButton("回答を送る").disabled).toBe(true);
  await act(async () => submitButton("回答を送る").form!.requestSubmit());
  expect(form.textContent).toContain("この動画は100文字以上で入力してください");
  expect(sent).toEqual([]);
  await fillTextarea(areas[0], "あ".repeat(100));
  expect(form.textContent).not.toContain("この動画は100文字以上で入力してください");
  expect(sent).toEqual([]);
});

it("#2392: 英語表示でもプレミアム動画単位の下限エラーを直すと再送信なしで消える", async () => {
  const { installEnglish, setActiveLocale } = await import("@/lib/i18n");
  const { en } = await import("@/lib/i18n-en");
  installEnglish(en);
  setActiveLocale("en");
  localeState.value = "en";
  const words = (n: number) => "word ".repeat(n).trim();
  try {
    const sent: unknown[] = [];
    const req = { ...premiumRequest, answer_min_length_version: 2 };
    apiFetch.mockImplementation(async (path: string, options?: { method?: string; body?: string }) => {
      if (!options?.method && path.includes("/consultations")) return emptyRoom;
      if (options?.method === "POST") sent.push(JSON.parse(options.body ?? "{}"));
      return req;
    });
    await renderPage();
    const form = container.querySelector('[data-testid="premium-response-form"]') as HTMLFormElement;
    const areas = [...form.querySelectorAll("textarea")] as HTMLTextAreaElement[];
    await fillTextarea(areas[0], words(49));
    await fillTextarea(areas[1], words(50));
    await act(async () => {
      form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    });
    expect(form.textContent).toContain("Enter this video's response in at least 50 words.");
    expect(sent).toEqual([]);
    await fillTextarea(areas[0], words(50));
    expect(form.textContent).not.toContain("Enter this video's response in at least 50 words.");
    expect(sent).toEqual([]);
  } finally {
    setActiveLocale("ja");
  }
});

// 本体 #2287：連絡先など長さ以外の赤字エラーは、長さを直しても消さない。
it("#2287: 連絡先の赤字エラーは入力で消えない", async () => {
  apiFetch.mockImplementation(async (path: string, options?: { method?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") {
      throw new ApiRequestError(422, {
        error: {
          code: "validation_error",
          message: "入力内容を確認してください",
          fields: { good_point: "URL・メールアドレス・電話番号・SNS の ID など、連絡先らしきものは書けません" },
        },
      });
    }
    return { ...base, answer_min_length_version: 1 };
  });
  await renderPage();
  const form = responseForm();
  const areas = [...form.querySelectorAll("textarea")] as HTMLTextAreaElement[];
  await fillTextarea(areas[0], "あ".repeat(60));
  await fillTextarea(areas[1], "い".repeat(110));
  await fillTextarea(areas[2], "う".repeat(60));
  await fillTextarea(areas[3], "え".repeat(110));
  await act(async () => submitButton("返答を送る").click());
  expect(form.textContent).toContain("連絡先らしきものは書けません");
  await fillTextarea(areas[0], "か".repeat(60));
  expect(form.textContent).toContain("連絡先らしきものは書けません");
});

// 本体 #2092：プレミアムの案内文を消し、各記入欄の上にグループの質問文と小さい動画を付ける。
it("#2092 プレミアム：案内文が無く、記入欄の上に質問文と小さい動画が出る", async () => {
  apiFetch.mockImplementation(async (path: string) => (path.includes("/consultations") ? emptyRoom : premiumRequest));
  await renderPage();
  const form = container.querySelector('[data-testid="premium-response-form"]')!;
  expect(form.textContent).not.toContain("動画のグループごとに自由に書き");
  expect(form.textContent).toContain("入力中の回答は、この端末に下書きとして自動保存されます。");
  const context1 = form.querySelector('[data-testid="premium-form-context-1"]')!;
  const context2 = form.querySelector('[data-testid="premium-form-context-2"]')!;
  expect(context1.textContent).toContain("後半の失速を減らしたい");
  expect(context2.textContent).toContain("接地を体の真下に");
  const videos1 = [...context1.querySelectorAll("video")];
  expect(videos1.map((v) => v.getAttribute("src"))).toEqual(["https://example.test/1.mp4"]);
  expect(videos1[0].controls).toBe(true);
  // 依頼詳細の動画と同じ大きさ（幅180px・高さ220pxまで・全体が見える object-contain）。
  expect(videos1[0].classList).toContain("w-[180px]");
  expect(videos1[0].classList).toContain("max-h-[220px]");
  expect(videos1[0].classList).toContain("object-contain");
  expect([...context2.querySelectorAll("video")].map((v) => v.getAttribute("src")))
    .toEqual(["https://example.test/2.mp4", "https://example.test/3.mp4"]);
  // 質問文と動画は、そのグループの記入欄より上にある。
  const areas = [...form.querySelectorAll("textarea")] as HTMLTextAreaElement[];
  expect(context1.compareDocumentPosition(areas[0]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(context2.compareDocumentPosition(areas[1]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  // 依頼詳細のプレミアム動画も小さい表示になる。
  const detailVideo = container.querySelector('[data-testid="premium-group-1"] video')!;
  expect(detailVideo.classList).toContain("max-w-[180px]");
  expect(detailVideo.classList).toContain("max-h-[220px]");
  expect(detailVideo.classList).toContain("object-contain");
});

// 本体 #2092：下部3つ（返却・取引条件・児童安全）の形と高さを揃える。
it("#2092 下部3つの形・高さが揃う", async () => {
  const withTerms = {
    ...base,
    work_order: {
      id: "w1",
      terms_version: 5,
      created_at: "2026-11-01T03:00:00Z",
      terms: { items: [{ label: "報酬", value: "¥350" }], amount_yen: 350, deliver_by: "2026-11-02T03:00:00Z", payment_due: "2026-12-15T00:00:00+09:00", consigned_at: "2026-11-01T03:00:00Z" },
    },
  } as unknown as CoachReviewRequest;
  apiFetch.mockImplementation(async (path: string) => (path.includes("/consultations") ? emptyRoom : withTerms));
  await renderPage();
  const boxes = ["この依頼を返却する", "取引条件", "児童安全に関する運営への連絡"].map((label) => {
    const summary = [...container.querySelectorAll("summary")].find((el) => el.textContent === label)!;
    expect(summary, label).toBeTruthy();
    return summary.closest("details")!;
  });
  for (const box of boxes) {
    for (const cls of ["rounded-2xl", "border", "border-white/20", "bg-white/5", "p-4", "text-sm"]) {
      expect(box.classList).toContain(cls);
    }
    const summary = box.querySelector("summary")!;
    for (const cls of ["flex", "min-h-11", "cursor-pointer", "items-center", "text-sm", "font-semibold"]) {
      expect(summary.classList).toContain(cls);
    }
  }
});

// 本体 #2092：下書きは再読み込み（再マウント）で復元され、送信後に残らない。
it("#2092 スタンダード：下書きが復元され、送信後に破棄される", async () => {
  apiFetch.mockImplementation(async (path: string, options?: { method?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") return responded;
    return base;
  });
  await renderPage();
  const areas = [...responseForm().querySelectorAll("textarea")] as HTMLTextAreaElement[];
  await fillTextarea(areas[0], "下書きの良い点");
  await fillTextarea(areas[1], "下書きの改善点");
  expect(localStorage.getItem("coach-answer-draft:r1:standard")).toContain("下書きの良い点");
  // 再読み込み相当：いったん外して作り直す。
  await act(async () => root.unmount());
  root = createRoot(container);
  await renderPage();
  const restored = [...responseForm().querySelectorAll("textarea")] as HTMLTextAreaElement[];
  expect(restored.map((a) => a.value)).toEqual(["下書きの良い点", "下書きの改善点", "", ""]);
  await fillTextarea(restored[2], "ドリル");
  await fillTextarea(restored[3], "明日から");
  await act(async () => submitButton("返答を送る").click());
  expect(document.querySelector('[role="status"]')?.textContent).toContain("返答を送りました");
  expect(localStorage.getItem("coach-answer-draft:r1:standard")).toBeNull();
});

it("#2092 プレミアム：下書きが復元され、送信後に破棄される", async () => {
  apiFetch.mockImplementation(async (path: string, options?: { method?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") {
      return { ...premiumRequest, status: "returned", response: { ...responded.response, summary: "まとめ", sections: [] } };
    }
    return premiumRequest;
  });
  await renderPage();
  const form = () => container.querySelector('[data-testid="premium-response-form"]')!;
  const areas = [...form().querySelectorAll("textarea")] as HTMLTextAreaElement[];
  await fillTextarea(areas[0], "レースの下書き");
  await fillTextarea(areas[2], "まとめの下書き");
  expect(localStorage.getItem("coach-answer-draft:r1:premium")).toContain("レースの下書き");
  await act(async () => root.unmount());
  root = createRoot(container);
  await renderPage();
  const restored = [...form().querySelectorAll("textarea")] as HTMLTextAreaElement[];
  expect(restored.map((a) => a.value)).toEqual(["レースの下書き", "", "まとめの下書き"]);
  await fillTextarea(restored[1], "練習の回答");
  await act(async () => submitButton("回答を送る").click());
  expect(localStorage.getItem("coach-answer-draft:r1:premium")).toBeNull();
});

// 本体 #2092：文字数不足で送信すると、不足している最初の欄へスクロールしてフォーカスする。
it("#2092 文字数不足で送信すると該当欄へスクロールする", async () => {
  const minRequest = { ...base, answer_min_length_version: 1 } as unknown as CoachReviewRequest;
  apiFetch.mockImplementation(async (path: string) => (path.includes("/consultations") ? emptyRoom : minRequest));
  await renderPage();
  const areas = [...responseForm().querySelectorAll("textarea")] as HTMLTextAreaElement[];
  await fillTextarea(areas[0], "あ".repeat(80));
  expect(submitButton("返答を送る").disabled).toBe(true);
  await act(async () => submitButton("返答を送る").form!.requestSubmit());
  expect(scroll).toHaveBeenCalled();
  expect(document.activeElement).toBe(areas[1]);
  expect(responseForm().textContent).toContain("改善点は100文字以上");
});

it("#2092 プレミアムの文字数不足でも該当欄へスクロールする", async () => {
  const minPremium = { ...premiumRequest, answer_min_length_version: 1 } as unknown as CoachReviewRequest;
  apiFetch.mockImplementation(async (path: string) => (path.includes("/consultations") ? emptyRoom : minPremium));
  await renderPage();
  const form = container.querySelector('[data-testid="premium-response-form"]')!;
  const areas = [...form.querySelectorAll("textarea")] as HTMLTextAreaElement[];
  await fillTextarea(areas[0], "あ".repeat(300));
  expect(submitButton("回答を送る").disabled).toBe(true);
  await act(async () => submitButton("回答を送る").form!.requestSubmit());
  expect(scroll).toHaveBeenCalled();
  expect(document.activeElement).toBe(areas[1]);
});

// 本体 #2286：Start前は「未開始」と出し、報酬額と期限の残り時間を出す。
it("#2286 未開始の状態名・報酬額・残り時間を出す", async () => {
  const notStarted = {
    ...base,
    started_at: null,
    coach_reward_yen: 350,
    due_at: new Date(Date.now() + 26.5 * 60 * 60 * 1000).toISOString(),
  } as unknown as CoachReviewRequest;
  apiFetch.mockImplementation(async (path: string) => (path.includes("/consultations") ? emptyRoom : notStarted));
  await renderPage();
  expect(container.textContent).toContain("状態: 未開始");
  expect(container.textContent).toContain("この依頼の報酬: 350円");
  expect(container.textContent).toContain("残り26時間");
  expect(container.textContent).toContain("選手の依頼");
});

// 本体 #2286：回答送信後も期限・状態・PB・目標が残り、未払い反映の説明が出る。
it("#2286 回答後も期限・状態・PB・目標が残る", async () => {
  const withInfo = { ...base, pb: "11.45", goal_time: "10.8", coach_reward_yen: 350 } as unknown as CoachReviewRequest;
  const sentBack = { ...responded, status: "returned" } as unknown as CoachReviewRequest;
  apiFetch.mockImplementation(async (path: string, options?: { method?: string }) => {
    if (!options?.method && path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") return sentBack;
    return withInfo;
  });
  await renderPage();
  await fillStandard("練習しましょう");
  await act(async () => submitButton("返答を送る").click());
  expect(container.textContent).toContain("状態: 回答済み");
  expect(container.textContent).toContain("返却期限:");
  expect(container.textContent).toContain("11.45");
  expect(container.textContent).toContain("10.8");
  expect(container.textContent).toContain("未払い額へ反映されるまで少し時間がかかる場合があります");
  expect(scroll).toHaveBeenCalled();
});

// 本体 #2286：翻訳準備中は自動で再取得し、訳が来たら切り替わる。
it("#2286 翻訳準備中は自動更新される", async () => {
  const pending = {
    ...base,
    question: "My start is slow",
    question_ja: null,
    question_ja_translation_state: "pending",
  } as unknown as CoachReviewRequest;
  const ready = {
    ...pending,
    question_ja: "スタートが遅いです",
    question_ja_translation_state: "ready",
  } as unknown as CoachReviewRequest;
  let gets = 0;
  apiFetch.mockImplementation(async (path: string) => {
    if (path.includes("/consultations")) return emptyRoom;
    gets += 1;
    return gets === 1 ? pending : ready;
  });
  await renderPage();
  expect(container.textContent).toContain("翻訳を準備中です。表示中の文は原文です。");
  await act(async () => {
    await vi.advanceTimersByTimeAsync(5000);
  });
  expect(gets).toBeGreaterThan(1);
  expect(container.textContent).toContain("スタートが遅いです");
  expect(container.textContent).toContain("原文: My start is slow");
});

// #2329 医療境界。表示言語と回答本文の言語は独立。
async function medicalForm(request: CoachReviewRequest) {
  const post = vi.fn();
  apiFetch.mockImplementation(async (path: string, options?: { method?: string }) => {
    if (path.includes("/consultations")) return emptyRoom;
    if (options?.method === "POST") {
      post();
      return responded;
    }
    return request;
  });
  await renderPage();
  const fields = [...container.querySelectorAll<HTMLTextAreaElement>("textarea[data-answer-field]")];
  const form = fields[0].form!;
  const previews = [...form.querySelectorAll("details")];
  async function insert(index = 0) {
    const preview = previews[index];
    if (!preview.open) await act(async () => preview.querySelector("summary")!.click());
    await act(async () => preview.querySelector("button")!.click());
  }
  const submit = () => act(async () => form.requestSubmit());
  return { form, fields, previews, insert, submit, post };
}

const approved = {
  ja: {
    notice: "回答は競技技術の指導です。診断・治療の指示、練習再開や試合出場の可否判断は書けません。痛みや症状の訴えには、下の定型文で医療機関への受診を勧めてください。",
    templates: [
      "痛みや症状については、動画だけでは原因や状態を判断できません。私は競技技術の指導を行う立場で、診断や治療、練習再開の可否判断はできません。痛みが続く場合や不安がある場合は、無理に練習を続けず、保護者や顧問の先生（成人の方はご自身の判断で）に相談のうえ、医療機関を受診してください。受診の結果、練習内容に制限がかかる場合は、その指示を優先してください。",
      "書かれている症状は、技術指導の範囲を超えています。練習を中止し、すぐに医療機関を受診してください。強い症状がある場合は119番（救急）への連絡も検討してください。未成年の方は、保護者や顧問の先生へもすぐに伝えてください。",
      "体調や気持ちの面でつらい状態が続いている場合は、競技指導の範囲では対応できません。保護者や顧問の先生、学校の相談窓口、医療機関など、身近な相談先へ早めに相談してください。無理に練習を続ける必要はありません。",
      "健康面の情報ありがとうございます。診断や治療に関する助言はできませんので、ここではフォームの技術的な点についてお答えします。",
    ],
  },
  en: {
    notice: "Your review is technical coaching. Don't diagnose, prescribe treatment, or decide whether the athlete can return to training or competition. If they mention pain or symptoms, use a template below to recommend medical care.",
    templates: [
      "I can't determine the cause or severity of pain or symptoms from a video. As a coach, I provide technical guidance on form and training; I can't diagnose, treat, or decide whether you should return to training or competition. If pain continues or you're unsure, please don't push through it — consult a medical professional, and follow their guidance over anything in this review.",
      "What you describe is beyond technical coaching. Please stop training and seek medical care right away. If symptoms are severe, contact your local emergency number. If you are a minor, tell a parent/guardian or your school coach immediately.",
      "If you're struggling physically or mentally, that's beyond what coaching feedback can address. Please reach out early to a trusted adult, a school counselor, or a medical professional. You don't need to keep training through it.",
      "Thanks for sharing that context. I can't give medical advice, so I'll focus my feedback on the technical side of your form.",
    ],
  },
};

for (const locale of ["ja", "en"] as const) {
  it.each([base, premiumRequest])("#2329 " + locale + " 注意と確定文面を回答欄より前に表示する $plan", async (request) => {
    localeState.value = locale;
    const { form, previews, fields } = await medicalForm(request);
    const notice = [...form.querySelectorAll("p")].find((p) => p.textContent === approved[locale].notice)!;
    expect(notice.closest("details")).toBeNull();
    expect(notice.compareDocumentPosition(fields[0]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(previews).toHaveLength(4);
    for (const [index, preview] of previews.entries()) {
      await act(async () => preview.querySelector("summary")!.click());
      expect(preview.open).toBe(true);
      expect(preview.querySelector("p")?.textContent).toBe(approved[locale].templates[index]);
      expect(preview.querySelector("button")?.textContent).toBe(locale === "ja" ? "この文を挿入" : "Insert this text");
    }
  });
}

it("#2329 最初の空欄に挿入し、最後に選んだ欄には空行を挟んで追記して下書き・合計を更新", async () => {
  const { fields, insert, form } = await medicalForm({ ...base, answer_min_length_version: 1 });
  const [care, urgent] = approved.ja.templates;
  await insert();
  expect(fields[0].value).toBe(care);
  expect(document.activeElement).toBe(fields[0]);
  await insert();
  expect(fields[0].value).toBe(care);
  expect(form.textContent).toContain("既に入っています");
  fields[2].focus();
  await fillTextarea(fields[2], "接地");
  await insert(1);
  expect(fields[2].value).toBe("接地\n\n" + urgent);
  expect(document.activeElement).toBe(fields[2]);
  expect(JSON.parse(localStorage.getItem("coach-answer-draft:r1:standard")!).drill).toBe(fields[2].value);
  expect(form.querySelector('[data-testid="answer-total-count"]')?.textContent).toContain(`合計${care.length + urgent.length + 2}/330字`);
});

it.each([1, 2])("#2329 プレミアム版%d は先頭欄が初期値で、選択後は最後の欄を使う", async (version) => {
  const { fields, insert } = await medicalForm({ ...premiumRequest, answer_min_length_version: version });
  await insert();
  expect(fields[0].value).toBe(approved.ja.templates[0]);
  const last = fields.at(-1)!;
  last.focus();
  await insert(2);
  expect(last.value).toBe(approved.ja.templates[2]);
  expect(localStorage.getItem("coach-answer-draft:r1:premium")).toContain(last.value);
});

it.each([[base, 1000], [premiumRequest, 2000]] as const)("#2329 上限超過時は一部も追記しない $plan", async (request, limit) => {
  const { form, fields, insert } = await medicalForm(request);
  fields[0].focus();
  const original = "あ".repeat(limit - 1);
  await fillTextarea(fields[0], original);
  await insert();
  expect(form.querySelector('[role="alert"]')?.textContent).toContain("文字数上限");
  expect(fields[0].value).toBe(original);
});

it("#2329 勧誘と医療の両警告を同時に確認し、同じ回答を再送できる", async () => {
  const { form, submit, post } = await medicalForm(base);
  await fillStandard("軽症です。DMください");
  await submit();
  expect(post).not.toHaveBeenCalled();
  expect(form.querySelectorAll('[role="alert"]')).toHaveLength(2);
  expect(form.textContent).toContain("外で個別に連絡");
  expect(form.textContent).toContain("可否判断と読める表現");
  await submit();
  expect(post).toHaveBeenCalledOnce();
});

it("#2329 プレミアムは下限不足を先に出し、医療表現を修正すれば送れる", async () => {
  localeState.value = "en";
  const { form, fields, submit, post } = await medicalForm({ ...premiumRequest, answer_min_length_version: 2 });
  await fillTextarea(fields[0], "軽症です");
  await submit();
  expect(form.textContent).toContain("この動画は100文字以上");
  expect(form.textContent).not.toContain("This may read");
  await fillTextarea(fields[0], "軽症です" + "あ".repeat(100));
  await fillTextarea(fields[1], "あ".repeat(100));
  await submit();
  expect(post).not.toHaveBeenCalled();
  expect(form.textContent).toContain("This may read as a diagnosis");
  await fillTextarea(fields[0], "接地".repeat(50));
  await submit();
  expect(post).toHaveBeenCalledOnce();
});

it("#2329 定型文だけなら初回に送れる", async () => {
  const { fields, insert, submit, post } = await medicalForm(base);
  for (const [i, field] of fields.entries()) {
    field.focus();
    await insert(i);
  }
  await submit();
  expect(post).toHaveBeenCalledOnce();
});

it("#2329 追加欄は300字の上限を使い、上限ちょうどなら挿入できる", async () => {
  const { form, fields, insert } = await medicalForm({ ...base, offer_items: ["スタート"] });
  const extra = fields[4];
  extra.focus();
  const prefix = "あ".repeat(300 - approved.ja.templates[0].length - 2);
  await fillTextarea(extra, prefix);
  await insert();
  expect(extra.value).toHaveLength(300);
  await insert();
  expect(extra.value).toHaveLength(300);
  expect(form.textContent).toContain("既に入っています");
  await insert(1);
  expect(form.textContent).toContain("文字数上限");
});

it("#2329 医療警告後に別の断定に変更すると再び止まり、そのままなら送れる", async () => {
  const { fields, submit, post } = await medicalForm(base);
  await fillStandard("受診は不要です");
  await submit();
  expect(post).not.toHaveBeenCalled();
  await fillTextarea(fields[3], "湿布を貼って");
  await submit();
  expect(post).not.toHaveBeenCalled();
  await submit();
  expect(post).toHaveBeenCalledOnce();
});

it.each(["ja", "en"] as const)("hides held coach requests (%s)", async (locale) => {
  const { installEnglish, setActiveLocale } = await import("@/lib/i18n");
  installEnglish((await import("@/lib/i18n-en")).en);
  setActiveLocale(locale);
  localeState.value = locale;
  try {
    apiFetch.mockResolvedValue({ ...base, health_hold: true, video_url: "https://example.com/held.mp4" });
    await renderPage();
    expect(container.textContent).toContain(locale === "ja" ? "運営が内容を確認しています" : "Our team is reviewing this request");
    expect(container.textContent).not.toContain(base.question);
    expect(container.querySelector("video,textarea")).toBeNull();
  } finally {
    setActiveLocale("ja");
  }
});

it("allows answering after a masked request is released", async () => {
  apiFetch.mockResolvedValue({ ...base, question: "", health_masked: true });
  await renderPage();
  expect(container.textContent).toContain("依頼の記入内容は運営により削除されました");
  expect(container.querySelector("textarea")).not.toBeNull();
});

it.each([true, false])("選手の依頼で未成年表示を切り替える (%s)", async (minor) => {
  apiFetch.mockImplementation(async (path: string) => path.includes("/consultations") ? emptyRoom : { ...responded, status: "returned", athlete_minor: minor });
  await renderPage();
  expect(container.textContent?.includes("選手（未成年）")).toBe(minor);
  expect(container.textContent).not.toContain("選手（成人）");
});
