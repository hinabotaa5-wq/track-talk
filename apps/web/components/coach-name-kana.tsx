import type { ReactNode } from "react";

// コーチ名（国旗＋名前）とその下のカタカナの読み（本体 #1386）を描く。
// 読みの水平中心は、国旗を除いた名前の中心に合わせる（本体 #1404、2026-12-07 運営者決定）。
// - 読みが無いときは、名前の要素（h1／h2／p）だけを従来と同じ形で描く（ラッパーも余白も足さない）。
// - 読みがあるときは2列のグリッドにし、名前の要素を subgrid で「国旗の列＋名前の列」に分け、読みを名前の列に置いて中央揃えにする。
//   名前の要素のテキストは従来どおり「国旗＋名前」で、読みは名前の要素の外に出す。
// - 国旗があるときは、読みの幅を名前の列の幅に数えない（contain: inline-size）。読みの方が広くても名前と国旗は従来の位置のまま、
//   読みが名前の中心から左右へ均等にはみ出す（左は国旗の下に入る）。
// - 名前が折り返すときは各行を名前の列の中央に寄せ、読みの中心と揃える。
// - 国旗が無いときは読みの幅も列に数え、読みの方が広いときは名前の方が読みの中心へ寄る（写真側へはみ出さない）。
export function CoachNameWithKana({
  as: Tag,
  nameClassName,
  nameProps,
  flag,
  flagTestID = true,
  name,
  kana,
  gapClassName,
  centered = false,
}: {
  as: "h1" | "h2" | "p";
  nameClassName: string;
  nameProps?: { id?: string };
  flag: string;
  flagTestID?: boolean;
  name: ReactNode;
  kana: string | null;
  // 名前と読みの間隔。親の space-y と同じ値にして、従来の間隔を保つ。
  gapClassName: "gap-y-1" | "gap-y-1.5";
  // カード全体が中央揃えの一覧では、名前と読みの塊ごと中央に置く。
  centered?: boolean;
}) {
  const flagSpan = flag ? <span aria-hidden="true" data-testid={flagTestID ? "coach-flag" : undefined}>{flag} </span> : null;
  if (!kana) {
    return <Tag {...nameProps} className={nameClassName}>{flagSpan}{name}</Tag>;
  }
  return (
    <div data-testid="coach-name-kana" className={`grid w-fit max-w-full grid-cols-[auto_minmax(0,1fr)] ${gapClassName}${centered ? " mx-auto" : ""}`}>
      <Tag {...nameProps} className={`${nameClassName} col-span-2 grid grid-cols-subgrid items-baseline`}>
        {flag ? <span aria-hidden="true" data-testid={flagTestID ? "coach-flag" : undefined} className="col-start-1 whitespace-pre">{flag} </span> : null}
        <span data-testid="coach-name-text" className="col-start-2 min-w-0 justify-self-center text-center">{name}</span>
      </Tag>
      <p data-testid="coach-kana" className={`col-start-2 flex justify-center whitespace-nowrap text-xs text-slate-300${flag ? " [contain:inline-size]" : ""}`}>{kana}</p>
    </div>
  );
}
