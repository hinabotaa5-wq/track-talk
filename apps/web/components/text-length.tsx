"use client";

import { L } from "@/lib/i18n";
import { charLimitState } from "@/lib/text-length";
import { answerWordCount } from "@/lib/answer-min-length";

// 文字数カウンタの共通部品（本体 #2287）。選手の記入欄とコーチ回答欄で同じ形にする。
// プレミアムの動画単位化（レーンA）でも、選手記入欄は CharCounter、コーチ回答欄は
// AnswerLengthCounter を上限・下限の値を差し替えてそのまま使う想定。
// ルート要素は div にする（label > span を前提にした既存の取得を壊さないため）。

function counterColor(near: boolean, fullOrOver: boolean): string {
  if (fullOrOver) return "text-red-400";
  if (near) return "text-amber-300";
  return "text-slate-300";
}

export function CharCounter({ value, max }: { value: string; max: number }) {
  const state = charLimitState(value, max);
  return (
    <div className="space-y-0.5">
      <p className={`text-xs ${counterColor(state.near, state.full || state.over)}`}>
        {L("{length}/{max}文字", { length: state.length, max })}
      </p>
      {state.over ? (
        <p role="status" className="text-xs text-red-400">
          {L("{max}文字以内で入力してください（{over}文字オーバー）", { max, over: state.overBy })}
        </p>
      ) : null}
    </div>
  );
}

// AnswerLengthCounter はコーチ回答欄のカウンタ行。左に下限ヒント、右に上限カウンタを出す。
// 単位は表示言語ではなく本文の言語判定（japanese）で決め、下限判定と表示を一致させる。
// 日本語本文は文字数、英語本文は単語数で数える。英語本文でも上限（文字数）の90%以上に
// 近づいたら文字数を併記し、単語数の目安と文字数の上限を同じ画面で読めるようにする。
export function AnswerLengthCounter({
  value,
  maxChars,
  japanese,
  minCount,
  min,
  minRemaining,
}: {
  value: string;
  maxChars: number;
  japanese: boolean;
  // 下限の現在数・下限値・不足。下限対象でない欄（追加項目等）は渡さない。
  minCount?: number;
  min?: number;
  minRemaining?: number;
}) {
  const state = charLimitState(value, maxChars);
  const showChars = japanese || state.near || state.full || state.over;
  const words = answerWordCount(value);
  const minHint =
    minCount === undefined || min === undefined || minRemaining === undefined
      ? null
      : minRemaining > 0
        ? japanese
          ? L("下限まであと{v0}字（{count}/{min}字）", { v0: minRemaining, count: minCount, min })
          : L("下限まであと{v0} words（{count}/{min} words）", { v0: minRemaining, count: minCount, min })
        : japanese
          ? L("下限クリア（{count}/{min}字）", { count: minCount, min })
          : L("下限クリア（{count}/{min} words）", { count: minCount, min });
  return (
    <div className="space-y-0.5">
      <div className="flex items-baseline justify-between gap-2 text-xs">
        <span className="text-slate-300">
          {minHint ?? ""}
        </span>
        <span className={counterColor(state.near, state.full || state.over)}>
          {japanese ? (
            L("{length}/{max}文字", { length: state.length, max: maxChars })
          ) : (
            <>
              {L("{v0} words", { v0: words })}
              {showChars ? <> {L("（{length}/{max}文字）", { length: state.length, max: maxChars })}</> : null}
            </>
          )}
        </span>
      </div>
      {state.over ? (
        <p role="status" className="text-xs text-red-400">
          {L("{max}文字以内で入力してください（{over}文字オーバー）", { max: maxChars, over: state.overBy })}
        </p>
      ) : null}
    </div>
  );
}
