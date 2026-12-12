/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { SenseSummary } from "@/lib/sense-notes";
import { SenseNoteCalendar } from "./sense-note-calendar";
import { SenseSummaryCard, SenseSummaryResult, useSenseSummaries } from "./sense-summary";

const apiFetch = vi.fn();
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => apiFetch(...args) }));
const saved: SenseSummary = {
  prompt_version: 2, stale: false, id: "summary-1", from_day: "2026-10-01", to_day: "2026-10-06", note_count: 6,
  summary: { overview: "リズムをつかめてきた", good: ["接地が安定した"], concerns: [], next: ["腕振りを意識する"] },
  notes: [{ id: "note-1", day: "2026-10-01", body: "真下に押せた\n30m×5", event: "100m", event_label: "100m", created_at: "2026-10-01T00:00:00Z", updated_at: "2026-10-01T00:00:00Z" }],
  created_at: "2026-10-06T00:00:00Z",
};
let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
  apiFetch.mockReset();
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); });
function SummaryHarness({ total = 12, month, compact = false }: { total?: number; month?: string; compact?: boolean }) {
  const state = useSenseSummaries("test", total, month);
  return <SenseSummaryCard state={state} compact={compact} />;
}
async function render() {
  await act(async () => root.render(<SummaryHarness />));
}
async function click(label: string) {
  const button = [...container.querySelectorAll("button")].find((el) => el.textContent === label);
  if (!button) throw new Error(`ボタンがありません: ${label}`);
  await act(async () => button.click());
}
it("履歴を開くと要約と元の感覚を読める", async () => {
  apiFetch.mockImplementation(async (path: string) => path.endsWith("/summaries")
    ? { summaries: [saved], next_cursor: null } : { pending_notes: 0, min_notes: 6 });
  await render();
  const details = container.querySelector("details")!;
  expect(details.open).toBe(false);
  await act(async () => details.querySelector("summary")!.click());
  expect(details.open).toBe(true);
  expect(details.textContent).toContain("接地が安定した");
  expect(details.textContent).toContain("真下に押せた\n30m×5");
  expect(details.textContent).toContain("100m");
});
it("作成した要約を先頭に追加し、過去の履歴も読み込める", async () => {
  const created = { ...saved, id: "summary-2", summary: { ...saved.summary, overview: "新しいまとめ" } };
  apiFetch.mockImplementation(async (path: string, options?: { method?: string }) => {
    if (options?.method === "POST") return { summary: created, pending_notes: 0 };
    if (path.includes("cursor=")) return { summaries: [{ ...saved, id: "summary-0" }], next_cursor: null };
    if (path.endsWith("/summaries")) return { summaries: [saved], next_cursor: "older" };
    return { pending_notes: 6, min_notes: 6 };
  });
  await render();
  await click("6個の感覚をまとめる");
  expect(container.querySelector("details")?.textContent).toContain("新しいまとめ");
  expect(container.querySelectorAll("details")).toHaveLength(2);
  expect(container.textContent).toContain("あと6個");
  await click("過去のまとめをもっと見る");
  expect(container.querySelectorAll("details")).toHaveLength(3);
  expect(container.textContent).not.toContain("過去のまとめをもっと見る");
});
it("古い要約は元の感覚が未保存と表示し、取得に失敗したら再試行できる", async () => {
  apiFetch.mockRejectedValue(new Error("offline"));
  await render();
  expect(container.querySelector('[role="alert"]')?.textContent).toContain("読み込めませんでした");
  apiFetch.mockImplementation(async (path: string) => path.endsWith("/summaries")
    ? { summaries: [{ ...saved, notes: null }], next_cursor: null } : { pending_notes: 0, min_notes: 6 });
  await click("もう一度読み込む");
  expect(container.textContent).toContain("保存する前に作成されたものです");
});
it("作成前に始まった再読み込みが遅れても、新しいまとめを消さない", async () => {
  apiFetch.mockImplementation(async (path: string) => path.endsWith("/summaries")
    ? { summaries: [saved], next_cursor: null } : { pending_notes: 6, min_notes: 6 });
  await render();
  let resolveHistory!: (value: unknown) => void;
  const oldHistory = new Promise((resolve) => { resolveHistory = resolve; });
  const created = { ...saved, id: "new", summary: { ...saved.summary, overview: "新しいまとめ" } };
  apiFetch.mockImplementation(async (path: string, options?: { method?: string }) => {
    if (options?.method === "POST") return { summary: created, pending_notes: 1 };
    if (path.endsWith("/summaries")) return oldHistory;
    return { pending_notes: 7, min_notes: 6 };
  });
  await act(async () => root.render(<SummaryHarness total={13} />));
  await click("6個の感覚をまとめる");
  await act(async () => resolveHistory({ summaries: [saved], next_cursor: null }));
  expect(container.querySelectorAll("details")).toHaveLength(2);
  expect(container.querySelector("details")?.textContent).toContain("新しいまとめ");
  expect(container.textContent).toContain("あと5個");
});

it("過去月に移ると作成順で古い履歴まで読み、日付を戻して書いたまとめも取りこぼさない", async () => {
  const backdated = { ...saved, id: "backdated", to_day: "2026-08-20", created_at: "2026-10-05T00:00:00Z" };
  const older = { ...saved, id: "older", to_day: "2026-09-15", created_at: "2026-09-15T00:00:00Z" };
  apiFetch.mockImplementation(async (path: string) => {
    if (path.includes("cursor=")) return { summaries: [older], next_cursor: null };
    if (path.endsWith("/summaries")) return { summaries: [backdated], next_cursor: "next-page" };
    return { pending_notes: 0, min_notes: 6 };
  });
  await act(async () => root.render(<SummaryHarness month="2026-10" />));
  // to_day が過去でも、作成日が表示月内なら次ページを確認する。
  expect(apiFetch).toHaveBeenCalledWith(expect.stringContaining("cursor=next-page"), expect.anything());
  expect(container.querySelectorAll("details")).toHaveLength(2);
});

it("瓶の横では作成状況とボタンを表示し、まとめ本文はカレンダーに任せる", async () => {
  apiFetch.mockImplementation(async (path: string, options?: { method?: string }) => {
    if (options?.method === "POST") return { summary: saved, pending_notes: 0 };
    if (path.endsWith("/summaries")) return { summaries: [saved], next_cursor: null };
    return { pending_notes: 6, min_notes: 6 };
  });
  await act(async () => root.render(<SummaryHarness compact />));
  expect(container.querySelector("details")).toBeNull();
  await click("6個の感覚をまとめる");
  expect(container.textContent).toContain("あと6個でまとめられます");
  expect(container.textContent).not.toContain(saved.summary.overview);
});

it("新しい要約へスクロールして文字を順に表示する", async () => {
  vi.useFakeTimers();
  const scroll = vi.fn();
  const previous = HTMLElement.prototype.scrollIntoView;
  HTMLElement.prototype.scrollIntoView = scroll;
  vi.stubGlobal("requestAnimationFrame", (callback: FrameRequestCallback) => setTimeout(() => callback(Date.now()), 16));
  vi.stubGlobal("cancelAnimationFrame", (id: number) => clearTimeout(id));
  try {
    const state = { busy: false, createdSummary: saved } as ReturnType<typeof useSenseSummaries>;
    await act(async () => root.render(<SenseSummaryResult state={state}><div>カレンダー</div></SenseSummaryResult>));
    const text = container.querySelector('[aria-hidden="true"].whitespace-pre-wrap')!;
    expect(text.textContent).not.toContain(saved.summary.overview);
    await act(async () => vi.advanceTimersByTime(32));
    expect(scroll).toHaveBeenCalled();
    expect(text.textContent).toContain("リ");
    expect(text.textContent).not.toContain(saved.summary.overview);
    await act(async () => vi.advanceTimersByTime(10000));
    expect(text.textContent).toContain(saved.summary.overview);
    expect(text.textContent).toContain("腕振りを意識する");
    expect(text.textContent).not.toContain("▍");
    const dialog = container.querySelector('[role="dialog"]')!;
    expect(dialog.className).toContain("absolute inset-0");
    expect(container.querySelector('[inert]')?.textContent).toContain("カレンダー");
    await act(async () => (container.querySelector('[aria-label="AI要約を閉じる"]') as HTMLButtonElement).click());
    expect(container.querySelector('[role="dialog"]')).toBeNull();
    expect(container.querySelector('[inert]')).toBeNull();
    expect(container.textContent).toContain("カレンダー");
  } finally {
    await act(async () => root.render(null));
    HTMLElement.prototype.scrollIntoView = previous;
    vi.unstubAllGlobals();
    vi.useRealTimers();
  }
});

it("次の作成に失敗したとき、前回の要約を新しい結果として再表示しない", async () => {
  let attempts = 0;
  apiFetch.mockImplementation(async (path: string, options?: { method?: string }) => {
    if (options?.method === "POST") {
      if (++attempts === 1) return { summary: saved, pending_notes: 6 };
      throw new Error("failed");
    }
    if (path.endsWith("/summaries")) return { summaries: [], next_cursor: null };
    return { pending_notes: 6, min_notes: 6 };
  });
  function ResultHarness() {
    const state = useSenseSummaries("test", 18);
    return <><SenseSummaryCard state={state} compact /><output>{state.createdSummary?.id ?? ""}</output></>;
  }
  await act(async () => root.render(<ResultHarness />));
  await click("6個の感覚をまとめる");
  expect(container.querySelector("output")?.textContent).toBe(saved.id);
  await click("6個の感覚をまとめる");
  expect(container.querySelector("output")?.textContent).toBe("");
  expect(container.textContent).toContain("まとめを作れませんでした");
});

it("旧版のカードだけ作り直しを表示し、履歴の対象をその場で置き換える", async () => {
  const old = { ...saved, prompt_version: 1, stale: true };
  const current = { ...saved, id: "current" };
  let resolve!: (value: unknown) => void;
  apiFetch.mockImplementation(async (path: string, options?: { method?: string }) => {
    if (options?.method === "POST") return new Promise((done) => { resolve = done; });
    if (path.endsWith("/summaries")) return { summaries: [current, old], next_cursor: null };
    return { pending_notes: 6, min_notes: 6 };
  });
  await render();
  const label = "新しいまとめ方で作り直す";
  expect([...container.querySelectorAll("button")].filter((b) => b.textContent === label)).toHaveLength(1);
  await click(label);
  expect((container.querySelectorAll("details")[1].querySelector("button") as HTMLButtonElement).disabled).toBe(true);
  expect([...container.querySelectorAll("button")].find((b) => b.textContent === "6個の感覚をまとめる")?.disabled).toBe(true);
  const updated = { ...saved, summary: { ...saved.summary, overview: "新しいまとめ方の結果" } };
  await act(async () => resolve({ summary: updated }));
  expect(container.querySelectorAll("details")).toHaveLength(2);
  expect(container.querySelectorAll("details")[1].textContent).toContain(updated.summary.overview);
  expect(container.textContent).not.toContain(label);
  expect(apiFetch).toHaveBeenCalledWith(`/v1/me/sense-notes/summaries/${saved.id}/regenerate`, expect.objectContaining({ method: "POST", token: "test" }));
});

it("作り直しに失敗しても前の要約を残し、エラーを伝えて再試行できる", async () => {
  apiFetch.mockImplementation(async (path: string, options?: { method?: string }) => {
    if (options?.method === "POST") throw new Error("offline");
    if (path.endsWith("/summaries")) return { summaries: [{ ...saved, prompt_version: 1, stale: true }], next_cursor: null };
    return { pending_notes: 0, min_notes: 6 };
  });
  await render();
  await click("新しいまとめ方で作り直す");
  expect(container.querySelector('[role="alert"]')?.textContent).toContain("まとめを作り直せませんでした");
  expect(container.querySelector("details")?.textContent).toContain(saved.summary.overview);
  expect(container.querySelector("details button")?.hasAttribute("disabled")).toBe(false);
});

it("カレンダーの要約も同じ作り直し操作で更新し、処理中は詳細を読み続けられる", async () => {
  const old = { ...saved, prompt_version: 1, stale: true };
  let resolve!: (value: unknown) => void;
  apiFetch.mockImplementation(async (path: string, options?: { method?: string }) => {
    if (options?.method === "POST") return new Promise((done) => { resolve = done; });
    if (path.endsWith("/summaries")) return { summaries: [old], next_cursor: null };
    return { pending_notes: 0, min_notes: 6 };
  });
  function CalendarHarness() {
    const state = useSenseSummaries("test", 6);
    return <SenseSummaryResult state={state}><SenseNoteCalendar notes={[]} summaries={state.summaries} onSummaryRegenerate={state.regenerate} summaryBusy={state.actionBusy} summaryError={state.error} token="test" month="2026-10" selectedDay={saved.to_day} onMonthChange={() => {}} loading={false} failed={false} onRetry={() => {}} onDeleted={() => {}} /></SenseSummaryResult>;
  }
  await act(async () => root.render(<CalendarHarness />));
  await click("新しいまとめ方で作り直す");
  expect(container.querySelectorAll('[role="dialog"]')).toHaveLength(1);
  expect(container.querySelector('[aria-label="新しいAI要約"]')).toBeNull();
  expect(container.querySelector("details")?.textContent).toContain(saved.summary.overview);
  await act(async () => resolve({ summary: { ...saved, summary: { ...saved.summary, overview: "カレンダーでも更新" } } }));
  expect(container.querySelector("details")?.textContent).toContain("カレンダーでも更新");
  expect(container.textContent).not.toContain("新しいまとめ方で作り直す");
});
