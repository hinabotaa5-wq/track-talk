import type { SyntheticEvent } from "react";

// 通常フォームは送信時、独立したボタンはその入力ブロック内だけを確認する。
export function validateLength(event: SyntheticEvent<HTMLElement>) {
  let scope: HTMLElement | null = event.currentTarget;
  while (scope && !(scope instanceof HTMLFormElement) && !scope.querySelector("[data-char-limit]")) scope = scope.parentElement;
  if (!scope) return;
  for (const input of scope.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>("[data-char-limit]")) {
    if (input.disabled) continue;
    const values = input.dataset.perLine ? input.value.split("\n") : [input.value];
    if (!values.some(value => [...value.trim()].length > Number(input.dataset.charLimit))) continue;
    event.preventDefault();
    event.stopPropagation();
    input.focus({preventScroll:true});
    input.scrollIntoView?.({block:"center"});
    return;
  }
}
