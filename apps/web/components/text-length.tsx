"use client";

import { useState, type ClipboardEvent } from "react";
import { L } from "@/lib/i18n";
import { charLimitState, pasteCutCount } from "@/lib/text-length";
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

// useTruncationNotice は、maxLength のある欄で貼り付け超過分が切れたことを知らせるための状態。
// onPaste を textarea に付け、onChange のたびに notifyChange(新しい値) を呼ぶ。
// 上限未満まで消すと通知は消える。欄が複数ある画面（プレミアムのグループ等）では
// pasteCutCount を直接使って欄ごとに状態を持つ。
export function useTruncationNotice(max: number) {
  const [cut, setCut] = useState(0);
  return {
    cut,
    onPaste: (e: ClipboardEvent<HTMLTextAreaElement>) => {
      const el = e.currentTarget;
      setCut(pasteCutCount(el.value, el.selectionStart, el.selectionEnd, e.clipboardData.getData("text"), max));
    },
    notifyChange: (value: string) => {
      if (value.length < max) setCut(0);
    },
  };
}

// CharCounter は選手側の記入欄のカウンタ。現在数/上限を常時出し、接近で警告色、
// 満杯・超過で赤にする。貼り付けで切れた分（cut）があれば、その旨と文字数を出す。
export function CharCounter({ value, max, cut = 0 }: { value: string; max: number; cut?: number }) {
  const state = charLimitState(value, max);
  return (
    <div className="space-y-0.5">
      <p className={`text-xs ${counterColor(state.near, state.full || state.over)}`}>
        {L("{length}/{max}文字", { length: state.length, max })}
      </p>
      {cut > 0 && state.length >= max ? (
        <p role="status" className="text-xs text-amber-200">
          {L("上限{max}文字を超えたため、貼り付けた文章のうち{cut}文字は入力されませんでした", { max, cut })}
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
        <span className={minRemaining !== undefined && minRemaining > 0 ? "text-amber-300" : "text-slate-300"}>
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
          {L("上限を{over}文字超えています。{over}文字以上減らしてください", { over: state.overBy })}
        </p>
      ) : null}
    </div>
  );
}
