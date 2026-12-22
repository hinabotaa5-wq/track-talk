// コーチ回答の文字数下限（本体 #1924）。API（answer_min_length.go）と判定を揃える。
// 日本語は空白・改行・URLを除いた文字数、英語はURLを除いた単語数。
// 言語は回答本文で判定する（日本語文字の割合20%以上で日本語）。

const urlPattern = /(https?:\/\/|www\.)\S+/gi;

function stripURLs(s: string): string {
  return s.replace(urlPattern, " ");
}

export function answerCharCount(s: string): number {
  return [...stripURLs(s)].filter((ch) => !/\s/.test(ch)).length;
}

export function answerWordCount(s: string): number {
  return stripURLs(s)
    .split(/\s+/)
    .filter((tok) => /[\p{L}\p{N}]/u.test(tok)).length;
}

export function answerIsJapanese(texts: string[], fallbackLocale: string): boolean {
  let jp = 0;
  let latin = 0;
  for (const s of texts) {
    for (const ch of stripURLs(s)) {
      if (/[\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Han}]/u.test(ch)) jp++;
      else if (/\p{Script=Latin}/u.test(ch)) latin++;
    }
  }
  if (jp + latin === 0) return !fallbackLocale.toLowerCase().startsWith("en");
  return jp * 5 >= jp + latin;
}

export type AnswerMinField = { key: string; value: string; minJP: number; minEN: number };

// 下限の値（本体 #2093、#2285）。動画単位のプレミアムは動画ごと100文字／50 words。旧グループ形式は各グループ200文字／100 words、まとめ100文字／50 words。
// スタンダードは各グループと同じ2/3の比例で下げ、切りよく丸めた：
// 合計500→330文字／250→170 words、各項目80→50・150→100文字／45→30・80→55 words。
// API（answer_min_length.go の定数）と必ず揃える。
export const premiumVideoMinJP = 100;
export const premiumVideoMinEN = 50;
export const premiumSectionMinJP = 200;
export const premiumSectionMinEN = 100;
export const premiumSummaryMinJP = 100;
export const premiumSummaryMinEN = 50;
export const standardTotalMinJP = 330;
export const standardTotalMinEN = 170;
export const standardFieldMins: readonly { minJP: number; minEN: number }[] = [
  { minJP: 50, minEN: 30 }, // 良い点
  { minJP: 100, minEN: 55 }, // 改善点
  { minJP: 50, minEN: 30 }, // ドリル
  { minJP: 50, minEN: 30 }, // コーチなら明日から何をするか
];

// answerMinState は欄ごとの現在数・下限・不足と、合計の不足を返す。
export function answerMinState(
  fields: AnswerMinField[],
  totalMinJP: number,
  totalMinEN: number,
  fallbackLocale: string,
): { japanese: boolean; counts: number[]; mins: number[]; remaining: number[]; total: number; totalMin: number; totalRemaining: number; ok: boolean } {
  const japanese = answerIsJapanese(fields.map((f) => f.value), fallbackLocale);
  const counts = fields.map((f) => (japanese ? answerCharCount(f.value) : answerWordCount(f.value)));
  const mins = fields.map((f) => (japanese ? f.minJP : f.minEN));
  const remaining = counts.map((c, i) => Math.max(0, mins[i] - c));
  const total = counts.reduce((a, b) => a + b, 0);
  const totalMin = japanese ? totalMinJP : totalMinEN;
  const totalRemaining = totalMin > 0 ? Math.max(0, totalMin - total) : 0;
  return { japanese, counts, mins, remaining, total, totalMin, totalRemaining, ok: remaining.every((r) => r === 0) && totalRemaining === 0 };
}
