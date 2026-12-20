// 記入漏れ・入力エラーのときに、画面上の並びで最初の問題箇所へ移動する共通処理（本体 #2089）。
// 複数の問題が同時にあるときは、判定した順ではなく DOM の並び順で一番上のものを選ぶ。

export type ProblemTarget = {
  // スクロール先（問題のある欄やグループ全体）。
  scroll: Element | null | undefined;
  // フォーカス先。省略時は scroll 自体がフォーカス可能ならそこへ移す。
  focus?: Element | null | undefined;
  // 共通エラー表示に出す文言（欄の下に出すだけの問題では省略する）。
  message?: string;
};

function asTarget(candidate: ProblemTarget | Element | null | undefined): ProblemTarget | null {
  if (!candidate) return null;
  if (candidate instanceof Element) return { scroll: candidate };
  return candidate.scroll ? candidate : null;
}

// 候補の中から DOM の並びで最初のものを返す。つながっていない要素は除く。
export function firstProblemInDocumentOrder(
  candidates: readonly (ProblemTarget | Element | null | undefined)[],
): ProblemTarget | null {
  const targets = candidates
    .map(asTarget)
    .filter((target): target is ProblemTarget => !!target?.scroll?.isConnected);
  if (targets.length === 0) return null;
  return targets.reduce((first, target) =>
    first.scroll!.compareDocumentPosition(target.scroll!) & Node.DOCUMENT_POSITION_PRECEDING ? target : first,
  );
}

// 最初の問題箇所へスクロールし、入力欄があればフォーカスも移す。選んだ候補を返す。
export function scrollToFirstProblem(
  candidates: readonly (ProblemTarget | Element | null | undefined)[],
): ProblemTarget | null {
  const target = firstProblemInDocumentOrder(candidates);
  if (!target?.scroll) return null;
  const scrollEl = target.scroll;
  if (typeof scrollEl.scrollIntoView === "function") {
    scrollEl.scrollIntoView({ block: "center", behavior: "smooth" });
  }
  const focusEl = target.focus ?? scrollEl;
  if (focusEl instanceof HTMLElement && typeof focusEl.focus === "function") {
    // スクロールは上の scrollIntoView に任せ、フォーカスで二重に跳ばない。
    focusEl.focus({ preventScroll: true });
  }
  return target;
}
