// 言語の異なるコーチとのやり取りの訳の出し方（本体 #916、表示状態と自動翻訳ラベルは #1567、双方向化は #1912）。
// API は閲覧者ごとに表示状態（ready／pending／failed／not_applicable）を返し、
// ready のときだけ *_en／*_ja に訳が入る。ここでは表示言語と「自分の書いた文か」でも二重に判定する。
// - 選手側（選手・保護者）が書いた文：表示言語が en で英訳、ja で和訳があるとき、訳を主に原文を併記。
// - コーチが書いた文：表示言語が ja で和訳、en で英訳があるとき、訳を主に原文を併記。
// - 自分の書いた文・対象外（not_applicable）は常に原文だけ。ラベルも出さない。
import { currentLocale, L, translateStoredText, type Locale } from "./i18n";
import type { PlanMenu } from "./types";

export type TranslationState = "ready" | "pending" | "failed" | "not_applicable";

export type DisplayedText = {
  // 主に出す文（訳があれば訳、なければ原文）。
  text: string;
  // 併記する原文。訳を出さないときは null。
  original: string | null;
  // 原文の言語（lang 属性用）。判定できないときは undefined（属性を付けない）。
  originalLang?: "ja" | "en";
  // 表示状態。古い API（状態が無い）では訳の有無から決める。
  state: TranslationState;
};

// state は第一の訳（選手側の文は英訳、コーチの文は和訳）の表示状態、altState は逆向きの訳の表示状態。
type Options = { mine: boolean; locale?: Locale; state?: TranslationState | null; altState?: TranslationState | null };

// detectOriginalLang は原文の言語を判定する。かなを含む文は日本語、
// かなを含まず英字が主体の文は英語。漢字だけ・数字だけなど判定できない文は undefined。
export function detectOriginalLang(text: string): "ja" | "en" | undefined {
  if (/[ぁ-んァ-ヶー]/.test(text)) return "ja";
  const letters = text.match(/[A-Za-z]/g)?.length ?? 0;
  const han = text.match(/[一-鿿]/g)?.length ?? 0;
  if (letters >= 2 && han === 0) return "en";
  if (letters >= 4 && letters > han * 2) return "en";
  return undefined;
}

function pick(original: string, translated: string | null | undefined, want: boolean, state?: TranslationState | null, locale?: Locale): DisplayedText {
  const has = typeof translated === "string" && translated.trim() !== "";
  // API の表示状態が対象外・生成中・失敗のときは、訳が入っていても出さない。
  if (want && has && (state === undefined || state === null || state === "ready")) {
    return { text: translated, original, originalLang: detectOriginalLang(original), state: "ready" };
  }
  // 英語表示で機械翻訳が出ないときも、辞書にある定型文（グループ名・チップ文・固定見出し等）は
  // 辞書の英訳を出す（本体 #2096）。定型文なので原文併記・自動翻訳ラベルは付けない。
  if (locale === "en") {
    const stored = translateStoredText(original, locale);
    if (stored !== original) return { text: stored, original: null, state: "not_applicable" };
  }
  const resolved: TranslationState = !want
    ? "not_applicable"
    : state === "pending" || state === "failed"
      ? state
      : "not_applicable";
  return { text: original, original: null, originalLang: detectOriginalLang(original), state: resolved };
}

// 選手側（選手・保護者）が書いた文。en は英訳、ja は和訳（日本コーチ×英語ユーザーの向き）。
export function athleteText(original: string, en: string | null | undefined, ja: string | null | undefined, { mine, locale = currentLocale(), state, altState }: Options): DisplayedText {
  return locale === "en"
    ? pick(original, en, !mine, state, locale)
    : pick(original, ja, !mine, altState, locale);
}

// コーチが書いた文。ja は和訳、en は英訳（日本コーチ×英語ユーザーの向き）。
export function coachText(original: string, ja: string | null | undefined, en: string | null | undefined, { mine, locale = currentLocale(), state, altState }: Options): DisplayedText {
  return locale === "ja"
    ? pick(original, ja, !mine, state, locale)
    : pick(original, en, !mine, altState, locale);
}

// コーチの直す点（配列）。要素ごとに判定し、数が原文と合わない訳は使わない。
// 一部だけ訳がある場合は、訳がある要素だけ訳を主に出す（成功分の表示）。
export function coachTexts(originals: string[], ja: string[] | null | undefined, en: string[] | null | undefined, options: Options): DisplayedText[] {
  const usableJa = Array.isArray(ja) && ja.length === originals.length ? ja : null;
  const usableEn = Array.isArray(en) && en.length === originals.length ? en : null;
  // 集計状態（pending／failed）が混ざっていても、訳がある要素は成功分として表示する。
  return originals.map((o, i) => {
    const translatedJa = usableJa ? usableJa[i] : null;
    const translatedEn = usableEn ? usableEn[i] : null;
    const shown = (options.locale ?? currentLocale()) === "ja" ? translatedJa : translatedEn;
    const state = shown && shown.trim() !== "" ? "ready" : options.state;
    const altState = shown && shown.trim() !== "" ? "ready" : options.altState;
    return coachText(o, translatedJa, translatedEn, { ...options, state, altState });
  });
}

// コーチのメニュー。項目ごとに訳があれば訳を使い、1つでも訳を使ったら原文のメニュー全体を併記する。
// 日の数が原文と合わない訳は使わない。構造（日ごとの並び）は原文どおり。
export function coachMenu(menu: PlanMenu, ja: PlanMenu | null | undefined, en: PlanMenu | null | undefined, { mine, locale = currentLocale(), state }: Options): { menu: PlanMenu; original: PlanMenu | null; state: TranslationState } {
  const translated = locale === "ja" ? ja : en;
  if (mine || state === "not_applicable" || !translated || !Array.isArray(translated.days) || translated.days.length !== menu.days.length) {
    return { menu, original: null, state: mine || state === "not_applicable" ? "not_applicable" : (state ?? "not_applicable") };
  }
  const jaMenu = translated;
  let used = false;
  const mark = (o: string | undefined, t: string | undefined) => {
    if (!o || !t || t.trim() === "") return o;
    used = true;
    return t;
  };
  const shown: PlanMenu = {
    title: mark(menu.title, jaMenu.title) ?? menu.title,
    days: menu.days.map((d, i) => ({ day: mark(d.day, jaMenu.days[i]?.day) ?? d.day, content: mark(d.content, jaMenu.days[i]?.content) ?? d.content })),
  };
  if (menu.period !== undefined) shown.period = mark(menu.period, jaMenu.period);
  if (menu.note !== undefined) shown.note = mark(menu.note, jaMenu.note);
  if (!used) return { menu, original: null, state: state ?? "not_applicable" };
  // 一部成功でも訳を表示する。状態は API の集計（pending／failed が混ざればその旨も出す）。
  return { menu: shown, original: menu, state: state ?? "ready" };
}

// 種目の行。英語は1種目なら単数形（Event: 100m）、複数なら複数形（Events: …）。
// 日本語はどちらも「種目: …」。
export function eventListLabel(labels: string[]): string {
  const joined = labels.join(L("、"));
  return labels.length === 1 ? `${L("種目")}: ${joined}` : L("種目: {v0}", { v0: joined });
}

// 自動翻訳ラベル・準備中・失敗の文言（本体 #1567 で指定された文面そのまま）。
export function translationNoticeText(state: TranslationState, locale: Locale = currentLocale()): string | null {
  switch (state) {
    case "ready":
      return locale === "en"
        ? "Machine-translated. Check the original if anything is unclear."
        : "自動翻訳です。気になるときは原文も確認してください。";
    case "pending":
      // 準備中は原文が主表示される。翻訳のように見せないよう、その旨を明記する（本体 #2286）。
      return locale === "en"
        ? "Translation is being prepared. The text shown is the original."
        : "翻訳を準備中です。表示中の文は原文です。";
    case "failed":
      return locale === "en" ? "This part could not be machine-translated." : "この部分は自動翻訳できませんでした。";
    default:
      return null;
  }
}

// ブロック単位の通知（ラベルは1回だけ）。ready／pending／failed が混ざるブロックでは各文言を1回ずつ出す。
export function translationBlockNotices(states: TranslationState[], locale: Locale = currentLocale()): string[] {
  const out: string[] = [];
  for (const state of ["ready", "pending", "failed"] as const) {
    if (states.includes(state)) {
      const text = translationNoticeText(state, locale);
      if (text) out.push(text);
    }
  }
  return out;
}

// 併記する原文の見た目（直下に小さく）。各画面で同じクラスを使う。
export const originalTextClass = "mt-1 whitespace-pre-wrap break-words border-l-2 border-white/20 pl-2 text-xs text-slate-400";
