/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { checkReferralInput, LoadedReferralCard, ReferralInput, type ReferralWarning } from "./coaching-referral";

const mocks = vi.hoisted(() => ({ api: vi.fn() }));
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => mocks.api(...args) }));

let container: HTMLDivElement;
let root: Root;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  mocks.api.mockReset();
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); });

const note = "紹介コードを使って購入すると、この購入ではあなたの紹介コードは発行されません。";

async function renderInput(code: string, referral: unknown, warning: ReferralWarning = false) {
  mocks.api.mockResolvedValue({ referral });
  await act(async () => root.render(<ReferralInput token="test" code={code} onChange={() => {}} warning={warning} />));
}

it.each([
  { name: "IDを持たない人", referral: null },
  { name: "周が終了した人", referral: { code: "K7M3QX", active: false, friend_count: 2, granted_at: "2026-11-14T09:00:00Z", expires_at: null } },
])("有効な紹介コードを持たない人が紹介コードを入れると、自分のコードが発行されない旨を添える（$name）", async ({ referral }) => {
  await renderInput("ABCDEF", referral);
  expect(container.textContent).toContain(note);
});

it.each<{ name: string; code: string; referral: unknown; warning: ReferralWarning }>([
  { name: "空欄", code: "", referral: null, warning: false },
  { name: "有効なIDを持つ人", code: "ABCDEF", referral: { code: "K7M3QX", active: true, friend_count: 0, granted_at: null, expires_at: null }, warning: false },
  { name: "使えないIDの警告中", code: "ABCDEF", referral: null, warning: "invalid" },
])("注記を出さない（$name）", async ({ code, referral, warning }) => {
  await renderInput(code, referral, warning);
  expect(container.textContent).not.toContain(note);
});

it("紹介者にすでに数えられている購入者には、その旨を伝える（本体 #686）", async () => {
  mocks.api.mockResolvedValue({ valid: false, already_counted: true });
  expect(await checkReferralInput("ABCDEF", "test")).toBe("counted");
  mocks.api.mockResolvedValue({ valid: false, already_counted: false });
  expect(await checkReferralInput("ABCDEF", "test")).toBe("invalid");
  expect(await checkReferralInput("  ", "test")).toBe("ok");
  await renderInput("", null, "counted");
  expect(container.textContent).toContain("この紹介コードの紹介者には、あなたの購入がすでに数えられています。");
});

it("入力欄のラベルは「紹介コード」だけで、「友達からもらった場合」を含まない", async () => {
  await renderInput("", null);
  const label = container.querySelector("label");
  expect(label?.firstChild?.textContent).toBe("紹介コード");
  expect(container.textContent).not.toContain("友達からもらった場合");
});

const conditions = "3,000円以上の申込みで使える¥1,000クーポン2枚・有効期限6か月・本人のみ・1回の申込に1枚まで";
const endedNotice = "このコードは終了しました。紹介コードを使わずに購入すると、新しい紹介コードが発行されます。";
const endedClasses = ["line-through", "decoration-red-500", "text-slate-500"];

async function renderCard(referral: unknown) {
  mocks.api.mockResolvedValue({ referral });
  await act(async () => root.render(<LoadedReferralCard token="test" />));
  const strong = container.querySelector("strong");
  if (!strong) throw new Error("紹介コードが描画されていない");
  return strong;
}

const copyButton = () => [...container.querySelectorAll("button")].find((b) => b.textContent === "コピー");

it("終了した紹介コードは赤い取り消し線で薄く表示し、IDの文字列はそのまま残す（本体 #920 A1・A2）", async () => {
  const strong = await renderCard({ code: "CWN8X2", active: false, friend_count: 1, granted_at: null, expires_at: null });
  expect(strong.textContent).toBe("CWN8X2");
  for (const c of [...endedClasses, "decoration-2", "font-mono", "tracking-wider"]) expect(strong.classList).toContain(c);
  expect(copyButton()).toBeUndefined();
  expect(container.textContent).toContain(endedNotice);
});

it("特典付与済みで終了した周でも同じ見た目にし、付与済みの表示は残す（本体 #920 A3）", async () => {
  const strong = await renderCard({ code: "K7M3QX", active: false, friend_count: 2, granted_at: "2026-11-14T09:00:00Z", expires_at: "2027-05-14T09:00:00Z" });
  expect(strong.textContent).toBe("K7M3QX");
  for (const c of [...endedClasses, "font-mono", "tracking-wider"]) expect(strong.classList).toContain(c);
  expect(container.textContent).toContain("¥1,000クーポン2枚（合計2,000円分）をプレゼントしました");
  expect(container.textContent).toContain(endedNotice);
  expect(copyButton()).toBeUndefined();
});

it("有効な紹介コードには取り消し線も薄い色も付けず、コピーボタンを出す（本体 #920 A4）", async () => {
  const strong = await renderCard({ code: "K7M3QX", active: true, friend_count: 1, granted_at: null, expires_at: null });
  expect(strong.textContent).toBe("K7M3QX");
  for (const c of endedClasses) expect(strong.classList).not.toContain(c);
  expect(strong.className).toBe("font-mono tracking-wider");
  expect(copyButton()).toBeDefined();
  expect(container.textContent).not.toContain(endedNotice);
});

it("compact は見出し・ID・コピー・状態だけでコピー結果も表示する", async () => {
  const writeText = vi.fn(async () => {});
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
  mocks.api.mockResolvedValue({ referral: { code: "ABC123", active: true, friend_count: 1, granted_at: null, expires_at: null } });
  await act(async () => root.render(<LoadedReferralCard token="test" variant="compact" />));
  expect(container.querySelector("h2")?.textContent).toBe("2人に紹介すると2,000円分無料！");
  expect(container.querySelector("h2")?.classList).toContain("text-sm");
  expect(container.querySelector("section")?.classList).toContain("p-3");
  expect(container.textContent).toContain("あなたの紹介コード ABC123");
  expect(container.textContent).toContain("あと1人で¥1,000クーポン2枚（合計2,000円分）");
  expect(container.textContent).toContain(conditions);
  expect(container.textContent).not.toContain("購入すると、紹介コードが発行されます。");
  await act(async () => copyButton()!.click());
  expect(writeText).toHaveBeenCalledWith("ABC123");
  expect(container.querySelector('[role="status"]')?.textContent).toBe("コピーしました");
});

it.each(["full", "compact"] as const)("%s の終了IDは取り消し線・グレー・コピーなしで、付与詳細はfullだけに出る", async (variant) => {
  mocks.api.mockResolvedValue({ referral: { code: "ABC123", active: false, friend_count: 2, granted_at: "2026-11-14T09:00:00Z", expires_at: "2027-05-14T09:00:00Z" } });
  await act(async () => root.render(<LoadedReferralCard token="test" variant={variant} />));
  for (const c of endedClasses) expect(container.querySelector("strong")?.classList).toContain(c);
  expect(copyButton()).toBeUndefined();
  expect(container.textContent).toContain("¥1,000クーポン2枚（合計2,000円分）をプレゼントしました");
  expect(container.textContent).toContain(conditions);
  for (const text of ["購入すると、紹介コードが発行されます。", "付与日", "有効期限 2027", "¥1,000クーポン2枚（合計2,000円分）：3,000円以上の申込みで使えます／付与日から6か月有効", endedNotice]) {
    expect(container.textContent?.includes(text)).toBe(variant === "full");
  }
});

// 共有ボタン（本体 #996）。
const shareButton = () => [...container.querySelectorAll("button")].find((b) => b.textContent === "共有");
const shareText = "TrackTalkでコーチにフォーム添削してもらえるよ。購入のときに紹介コード「K7M3QX」を入れてね。";
const shareUrl = "https://track-talk.netlify.app/referral";
const activeReferral = { code: "K7M3QX", active: true, friend_count: 0, granted_at: null, expires_at: null };
const status = () => container.querySelector('[role="status"]');

function stubShare(share: ((data: ShareData) => Promise<void>) | undefined) {
  Object.defineProperty(navigator, "share", { configurable: true, writable: true, value: share });
}
function stubClipboard(writeText: (text: string) => Promise<void>) {
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
}
afterEach(() => { stubShare(undefined); });

async function renderActive(variant: "full" | "compact" = "full") {
  mocks.api.mockResolvedValue({ referral: activeReferral });
  await act(async () => root.render(<LoadedReferralCard token="test" variant={variant} />));
}

it.each(["full", "compact"] as const)("S1・S2：有効な紹介コード（%s）ではコピーボタンの隣に共有ボタンを出す", async (variant) => {
  await renderActive(variant);
  const share = shareButton();
  expect(share).toBeDefined();
  expect(share?.previousElementSibling).toBe(copyButton());
});

it.each(["full", "compact"] as const)("コピー・共有ボタンは縮まず1行で、収まらない幅では次の行へ回る（%s）", async (variant) => {
  await renderActive(variant);
  for (const button of [copyButton(), shareButton()]) {
    expect(button).toBeDefined();
    for (const c of ["shrink-0", "whitespace-nowrap", "px-3"]) expect(button!.classList).toContain(c);
  }
  expect(copyButton()!.parentElement?.classList).toContain("flex-wrap");
});

it.each(["full", "compact"] as const)("S3：終了した紹介コード（%s）にはコピーも共有も出さない", async (variant) => {
  mocks.api.mockResolvedValue({ referral: { ...activeReferral, active: false } });
  await act(async () => root.render(<LoadedReferralCard token="test" variant={variant} />));
  expect(copyButton()).toBeUndefined();
  expect(shareButton()).toBeUndefined();
});

it("S4・S5：navigator.share を共有文とURLで1回だけ呼び、成功時はクリップボードもステータスも使わない", async () => {
  const share = vi.fn(async () => {});
  const writeText = vi.fn(async () => {});
  stubShare(share); stubClipboard(writeText);
  await renderActive();
  await act(async () => shareButton()!.click());
  expect(share).toHaveBeenCalledTimes(1);
  expect(share).toHaveBeenCalledWith({ text: shareText, url: shareUrl });
  expect(writeText).not.toHaveBeenCalled();
  expect(status()).toBeNull();
});

it("S6：共有シートのキャンセル（AbortError）では何もしない", async () => {
  const share = vi.fn(async () => { throw new DOMException("cancelled", "AbortError"); });
  const writeText = vi.fn(async () => {});
  stubShare(share); stubClipboard(writeText);
  await renderActive();
  await act(async () => shareButton()!.click());
  expect(share).toHaveBeenCalledTimes(1);
  expect(writeText).not.toHaveBeenCalled();
  expect(status()).toBeNull();
});

it("S7：navigator.share が無い環境では共有文とURLをコピーして知らせる", async () => {
  const writeText = vi.fn(async () => {});
  stubShare(undefined); stubClipboard(writeText);
  await renderActive();
  await act(async () => shareButton()!.click());
  expect(writeText).toHaveBeenCalledWith(`${shareText}\n${shareUrl}`);
  expect(status()?.textContent).toBe("共有文をコピーしました");
});

it("S8：AbortError 以外で失敗したら S7 と同じくコピーに切り替える", async () => {
  const share = vi.fn(async () => { throw new DOMException("denied", "NotAllowedError"); });
  const writeText = vi.fn(async () => {});
  stubShare(share); stubClipboard(writeText);
  await renderActive();
  await act(async () => shareButton()!.click());
  expect(share).toHaveBeenCalledTimes(1);
  expect(writeText).toHaveBeenCalledWith(`${shareText}\n${shareUrl}`);
  expect(status()?.textContent).toBe("共有文をコピーしました");
});

it("S9：コピーにも失敗したら「共有できませんでした」を出す", async () => {
  const writeText = vi.fn(async () => { throw new Error("denied"); });
  stubShare(undefined); stubClipboard(writeText);
  await renderActive();
  await act(async () => shareButton()!.click());
  expect(writeText).toHaveBeenCalledTimes(1);
  expect(status()?.textContent).toBe("共有できませんでした");
});

// ---- 本体 #1009：表示中の利用者の紹介だけを出す ----
// この試験は auth-provider を mock しない（Provider の既定コンテキスト＝session なし）ので、キーは token にフォールバックする。
function deferredReferral() {
  let resolve!: (value: { referral: unknown }) => void;
  const promise = new Promise<{ referral: unknown }>((res) => { resolve = res; });
  return { promise, resolve };
}
const referralA = { code: "AAAAAA", active: true, friend_count: 1, granted_at: null, expires_at: null };
const referralB = { code: "BBBBBB", active: true, friend_count: 0, granted_at: null, expires_at: null };
const firePageshow = async (persisted: boolean) => {
  const event = new Event("pageshow");
  Object.defineProperty(event, "persisted", { value: persisted });
  await act(async () => { window.dispatchEvent(event); });
  await act(async () => { await Promise.resolve(); });
};

it("T5（カード）：A の紹介コードのあと B に切り替えると、B の取得が終わるまで A の紹介コード・状態を出さず、終わったら B の紹介だけを出す", async () => {
  mocks.api.mockResolvedValueOnce({ referral: referralA });
  await act(async () => root.render(<LoadedReferralCard token="tok-a" />));
  expect(container.textContent).toContain("AAAAAA");
  expect(container.textContent).toContain("あと1人で¥1,000クーポン2枚（合計2,000円分）");

  const b = deferredReferral();
  mocks.api.mockReturnValueOnce(b.promise);
  await act(async () => root.render(<LoadedReferralCard token="tok-b" />));
  expect(container.textContent).not.toContain("AAAAAA");
  expect(container.textContent).not.toContain("あと1人で¥1,000クーポン2枚（合計2,000円分）");
  expect(container.querySelector("section")).toBeNull();
  expect(mocks.api).toHaveBeenLastCalledWith("/v1/me/coaching/referral", { token: "tok-b" });

  await act(async () => { b.resolve({ referral: referralB }); });
  expect(container.textContent).toContain("BBBBBB");
  expect(container.textContent).not.toContain("AAAAAA");
});

it("T5（カード）：B に紹介がなければ、B の取得完了後もカードを出さない。遅れて返った A の取得も出さない", async () => {
  const a = deferredReferral();
  mocks.api.mockReturnValueOnce(a.promise);
  await act(async () => root.render(<LoadedReferralCard token="tok-a" />));
  const b = deferredReferral();
  mocks.api.mockReturnValueOnce(b.promise);
  await act(async () => root.render(<LoadedReferralCard token="tok-b" />));
  await act(async () => { a.resolve({ referral: referralA }); });
  expect(container.textContent).not.toContain("AAAAAA");
  await act(async () => { b.resolve({ referral: null }); });
  expect(container.querySelector("section")).toBeNull();
});

it("T5（入力欄）：A の紹介状態のあと B に切り替えると、B の取得が終わるまで A の状態で注記を出さず、終わったら B の状態で出す", async () => {
  // A は紹介コードを持たない（注記が出る）。
  mocks.api.mockResolvedValueOnce({ referral: null });
  await act(async () => root.render(<ReferralInput token="tok-a" code="ABCDEF" onChange={() => {}} warning={false} />));
  expect(container.textContent).toContain(note);

  const b = deferredReferral();
  mocks.api.mockReturnValueOnce(b.promise);
  await act(async () => root.render(<ReferralInput token="tok-b" code="ABCDEF" onChange={() => {}} warning={false} />));
  expect(container.textContent).not.toContain(note);

  // B は有効な紹介コードを持つ（注記は出ない）。
  await act(async () => { b.resolve({ referral: referralB }); });
  expect(container.textContent).not.toContain(note);

  // C は紹介コードを持たない。B の状態（有効）は C の取得完了まで使わず、完了後に C の状態で注記を出す。
  const c = deferredReferral();
  mocks.api.mockReturnValueOnce(c.promise);
  await act(async () => root.render(<ReferralInput token="tok-c" code="ABCDEF" onChange={() => {}} warning={false} />));
  expect(container.textContent).not.toContain(note);
  await act(async () => { c.resolve({ referral: null }); });
  expect(container.textContent).toContain(note);
});

it("T6：pageshow（persisted）で現在の token の紹介を取り直し、persisted でなければ取り直さない", async () => {
  mocks.api.mockResolvedValueOnce({ referral: referralA });
  await act(async () => root.render(<LoadedReferralCard token="tok-a" />));
  expect(container.textContent).toContain("AAAAAA");
  mocks.api.mockClear();
  await firePageshow(false);
  expect(mocks.api).not.toHaveBeenCalled();
  mocks.api.mockResolvedValueOnce({ referral: { ...referralA, code: "NEWNEW" } });
  await firePageshow(true);
  expect(mocks.api).toHaveBeenCalledTimes(1);
  expect(mocks.api).toHaveBeenCalledWith("/v1/me/coaching/referral", { token: "tok-a" });
  expect(container.textContent).toContain("NEWNEW");
});

it("T7：ログアウト（token なし）では前の紹介コードを出さず、取得もしない", async () => {
  mocks.api.mockResolvedValueOnce({ referral: referralA });
  await act(async () => root.render(<LoadedReferralCard token="tok-a" />));
  mocks.api.mockClear();
  await act(async () => root.render(<LoadedReferralCard token={null} />));
  expect(container.textContent).not.toContain("AAAAAA");
  expect(mocks.api).not.toHaveBeenCalled();
});

it("T7：取得に失敗したら紹介コードを出さない（未読込のまま）", async () => {
  mocks.api.mockRejectedValueOnce(new Error("fail"));
  await act(async () => root.render(<LoadedReferralCard token="tok-a" />));
  expect(container.querySelector("section")).toBeNull();
  mocks.api.mockRejectedValueOnce(new Error("fail"));
  await act(async () => root.render(<ReferralInput token="tok-b" code="ABCDEF" onChange={() => {}} warning={false} />));
  expect(container.textContent).not.toContain(note);
});

// 本体 #1031：発行済みの特典チケット（クーポン導入前の付与）は、発行時の条件のまま表示し、クーポンとは書かない。
it("発行済みの特典チケットの付与は、特典チケットの条件で表示する", async () => {
  mocks.api.mockResolvedValue({ referral: { code: "ABC123", active: false, friend_count: 2, granted_at: "2026-11-14T09:00:00Z", expires_at: "2027-05-14T09:00:00Z", reward_kind: "ticket" } });
  await act(async () => root.render(<LoadedReferralCard token="test" variant="full" />));
  expect(container.textContent).toContain("紹介特典をプレゼントしました");
  expect(container.textContent).toContain("特典チケット：付与日から6か月有効／付与された本人だけが使えます／払戻しはできません");
  expect(container.textContent).not.toContain("¥1,000クーポン2枚（合計2,000円分）をプレゼントしました");
  expect(container.textContent).not.toContain("¥2,000クーポン：");
});

// 本体 #1278 T9: 紹介コードの入力は共通の Input。
it("紹介コードの input は共通の Input のクラス（rounded-md・border-white/25）を持ち、属性を引き継ぐ", async () => {
  await renderInput("ABCDEF", null);
  const input = container.querySelector("input")!;
  expect(input.className).toContain("rounded-md");
  expect(input.className).toContain("border-white/25");
  expect(input.className).not.toContain("bg-transparent");
  expect(input.getAttribute("maxlength")).toBe("32");
  expect(input.getAttribute("autocomplete")).toBe("off");
  expect(input.type).toBe("text");
});

// 本体 #1453 T9：マイページの進捗ラベルと条件文は ¥2,000 表記。英語表示でも ¥2,000 のまま（ドル換算しない）。
it.each([
  { friend_count: 0, ja: "あと2人で¥1,000クーポン2枚（合計2,000円分）", en: "2 more friends for two ¥1,000 coupons (¥2,000 total)" },
  { friend_count: 1, ja: "あと1人で¥1,000クーポン2枚（合計2,000円分）", en: "1 more friend for two ¥1,000 coupons (¥2,000 total)" },
])("進捗ラベルは ¥2,000 クーポンで、英語表示でも円のまま（friend_count=$friend_count）", async ({ friend_count, ja, en: label }) => {
  const { installEnglish, setActiveLocale } = await import("@/lib/i18n");
  const { en } = await import("@/lib/i18n-en");
  mocks.api.mockResolvedValue({ referral: { code: "ABC123", active: true, friend_count, granted_at: null, expires_at: null } });
  await act(async () => root.render(<LoadedReferralCard token="test" variant="compact" />));
  expect(container.textContent).toContain(ja);
  expect(container.textContent).not.toContain("¥500");
  installEnglish(en);
  setActiveLocale("en");
  try {
    await act(async () => root.render(<LoadedReferralCard token="test" variant="compact" key="en" />));
    expect(container.textContent).toContain(label);
    expect(container.textContent).toContain("Refer 2 friends, get ¥2,000 off!");
    expect(container.textContent).not.toContain("$");
  } finally {
    setActiveLocale("ja");
  }
});

// 本体 #1601 T-A2：full（付与前）にも条件行を出し、旧特典チケットではクーポン条件ではなく特典チケット条件を出す。
it("full の付与前カードに条件行を出す（本体 #1601）", async () => {
  await renderActive("full");
  expect(container.textContent).toContain(conditions);
});

it("旧特典チケットのカードでは特典チケット条件を出し、クーポン条件は出さない（本体 #1601）", async () => {
  mocks.api.mockResolvedValue({ referral: { code: "ABC123", active: false, friend_count: 2, granted_at: "2026-11-14T09:00:00Z", expires_at: "2027-05-14T09:00:00Z", reward_kind: "ticket" } });
  await act(async () => root.render(<LoadedReferralCard token="test" variant="compact" />));
  expect(container.textContent).toContain("特典チケット：付与日から6か月有効／付与された本人だけが使えます／払戻しはできません");
  expect(container.textContent).not.toContain(conditions);
});
