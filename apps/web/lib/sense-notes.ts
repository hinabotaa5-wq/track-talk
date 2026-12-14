import { currentLocale, englishLoaded, L, weekdayLabel } from "@/lib/i18n";
// 感覚メモ: 練習で体を動かして感じた感覚を、本人だけが書き溜める。投稿とは別で、誰にも公開しない。

import { todayInTokyo } from "./format";

export const senseNoteMaxLength = 300;

// 器(ためるビン)1杯に入る感覚の数。
export const senseJarSize = 6;

// まとめを作るのに要る、前のまとめのあとに書いた感覚メモの数。ビン1杯と同じ数にして、満杯になったらまとめられるようにする。
// API の senseSummaryMinNotes と揃えること。
export const senseSummaryMinNotes = 6;

export type SenseNote = {
  id: string;
  body: string;
  event: string | null;
  event_label: string | null;
  day: string;
  created_at: string;
  updated_at: string;
};

export type SenseNoteStats = {
  total: number;
  days: number;
  streak: number;
  today: number;
};

// 契約共有用の感覚メモ。既存の SenseNote に共有状態を足しただけで、既存の型は変えない。
export type ContractSenseNote = SenseNote & {
  shared: boolean;
};

export type SenseNoteSharingResponse = {
  notes: ContractSenseNote[];
  view_closed: boolean;
};

export const senseNotePlaceholder = "例) リズムをつけて走ったらリラックスできた";

// いまの器の中身。満杯になったら次の器に移り、満杯にした器の数を filled で返す。
export function senseJarLevel(total: number) {
  const safe = Math.max(0, Math.floor(total));
  return { filled: Math.floor(safe / senseJarSize), current: safe % senseJarSize };
}

// 保存直後と、今日のメモを保存済みの画面で同じ一文を表示する。連続1日目は続けた日数を出さない。
export function senseCheer(stats: Pick<SenseNoteStats, "streak">) {
  if (stats.streak <= 1) return L("また明日も書こう！");
  return L("{streak}日続けて書けてる。また明日も書こう！", { streak: stats.streak });
}

// 日付の新しい順(同じ日は保存の新しい順)に並べる。日付を選んで書けるので、書いた順とは限らない。
export function sortSenseNotes(notes: SenseNote[]) {
  return [...notes].sort((a, b) => b.day.localeCompare(a.day) || b.created_at.localeCompare(a.created_at));
}

// "2026-10-16" を "10月16日(金)" にする。年が今年でなければ年も付ける。
export function senseDayLabel(day: string, now = new Date()) {
  const [y, m, d] = day.split("-").map(Number);
  if (!y || !m || !d) return day;
  const week = weekdayLabel(new Date(Date.UTC(y, m - 1, d)).getUTCDay());
  const thisYear = Number(todayInTokyo(now).slice(0, 4));
  if (currentLocale() === "en" && englishLoaded()) {
    const date = new Intl.DateTimeFormat("en-GB", {
      timeZone: "UTC", day: "numeric", month: "short", ...(y === thisYear ? {} : { year: "numeric" as const }),
    }).format(new Date(Date.UTC(y, m - 1, d)));
    return `${week}, ${date}`;
  }
  return y === thisYear ? L("{m}月{d}日({week})", { m, d, week }) : L("{y}年{m}月{d}日({week})", { y, m, d, week });
}

// 器の中の粒の色。アクセントの青の濃淡を少しずつ変えて、積み重なりが見えるようにする。
const grainColors = ["#6ccdff", "#1f9fff", "#a8e1ff", "#38b6ff", "#0a7cff", "#d4f0ff"];

export function senseGrainColor(index: number) {
  return grainColors[((index % grainColors.length) + grainColors.length) % grainColors.length];
}

// ふりかえり(AI)。未要約の感覚メモを保存順に6個ずつまとめる。
export type SenseSummary = {
  prompt_version: number;
  stale: boolean;
  id: string;
  from_day: string;
  to_day: string;
  note_count: number;
  notes: SenseNote[] | null;
  summary: { overview: string; good: string[]; concerns: string[]; next: string[] };
  created_at: string;
};

export type SenseSummaryHistory = { summaries: SenseSummary[]; next_cursor: string | null };

export type SenseSummaryResponse = {
  summary: SenseSummary | null;
  // まだまとめていない数と、まとめに要る数。
  pending_notes?: number;
  min_notes?: number;
};

// まとめた期間。"10月14日(火)〜10月20日(月)"。
export function senseSummaryRangeLabel(summary: Pick<SenseSummary, "from_day" | "to_day">, now = new Date()) {
  return L("{v0}〜{v1}", { v0: senseDayLabel(summary.from_day, now), v1: senseDayLabel(summary.to_day, now) });
}
