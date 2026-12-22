import { L } from "@/lib/i18n";
import { charLimitLevel, formatCount } from "@/lib/text-limit";

// 入力欄の文字数カウンター（本体 #2289）。上限の90%以上で警告色、超過で赤字と説明を出す。
// 入力は切らないので、超過分をどう直せばよいかを文で示す。
export function charLimitCounterText(count: number, max: number): string {
  return L("{count}/{max}文字", { count: formatCount(count), max: formatCount(max) });
}

// prefix は本文が英語のときの語数など、カウンターの前に並べる表示。
export function CharLimitCounter({ count, max, id, prefix, className = "" }: { count: number; max: number; id?: string; prefix?: string; className?: string }) {
  const level = charLimitLevel(count, max);
  const color = level === "over" ? "text-red-400" : level === "near" ? "text-amber-300" : "text-slate-300";
  return (
    <span id={id} aria-live="polite" data-char-limit={level} className={`block text-right text-xs ${className}`}>
      <span className={color}>
        {prefix ? `${prefix} · ` : ""}
        {charLimitCounterText(count, max)}
      </span>
      {level === "over" ? (
        <span className="block text-left text-red-400">{L("上限を{over}文字超えています。送信前に短くしてください", { over: formatCount(count - max) })}</span>
      ) : null}
    </span>
  );
}
