import { translationBlockNotices, type TranslationState } from "@/lib/coaching-display";

// 自動翻訳ラベル・準備中・失敗の表示（本体 #1567）。ブロックごとに1回だけ出すため、
// ブロック内の項目の表示状態をまとめて渡す。対象外・自分の文（not_applicable のみ）では何も出さない。
export function TranslationNotices({ states }: { states: TranslationState[] }) {
  const notices = translationBlockNotices(states);
  if (notices.length === 0) return null;
  return (
    <div className="space-y-0.5">
      {notices.map((text) => (
        <p key={text} className="text-xs text-slate-400">{text}</p>
      ))}
    </div>
  );
}
