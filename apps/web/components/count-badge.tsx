// 未対応・未読の件数を出す赤バッジ（赤丸＋白文字、本体 #2384）。管理画面のタブとコーチ画面のタイルで共通に使う。
// 件数が 0 以下なら何も出さない。2桁以上は丸が横に伸び（min-w-5＋px-1）、100 以上はベルと同じく「99+」にする。
// 読み上げは親（ボタンやリンク）の aria-label で件数ごと持たせるので、バッジ自体は aria-hidden にする。
// 位置は className で決める（既定は親の右上。親に relative が要る）。
export function countBadgeText(count: number) {
  return count > 99 ? "99+" : String(count);
}

export function CountBadge({ count, className = "absolute -right-1 -top-1" }: { count: number; className?: string }) {
  if (!(count > 0)) return null;
  return (
    <span
      aria-hidden
      data-testid="count-badge"
      className={`pointer-events-none flex h-5 min-w-5 items-center justify-center rounded-full bg-red-500 px-1 text-[11px] font-bold leading-none text-white ${className}`}
    >
      {countBadgeText(Math.floor(count))}
    </span>
  );
}
