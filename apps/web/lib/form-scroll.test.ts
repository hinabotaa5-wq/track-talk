/** @vitest-environment jsdom */
import { afterEach, expect, it, vi } from "vitest";
import { firstProblemInDocumentOrder, scrollToFirstProblem } from "./form-scroll";

afterEach(() => { document.body.innerHTML = ""; vi.restoreAllMocks(); });

// 本体 #2089：記入漏れが複数あるときは、判定順ではなく画面の上から順に最初の箇所へ移動する。
it("DOM の並びで最初の問題を選び、スクロールとフォーカスを移す", () => {
  document.body.innerHTML = `<input id="top"><textarea id="bottom"></textarea>`;
  const top = document.querySelector<HTMLInputElement>("#top")!;
  const bottom = document.querySelector<HTMLTextAreaElement>("#bottom")!;
  const scrolls: string[] = [];
  for (const el of [top, bottom]) {
    el.scrollIntoView = vi.fn(() => { scrolls.push(el.id); });
  }
  // 判定順は下→上でも、上にある方を選ぶ。
  const chosen = scrollToFirstProblem([{ scroll: bottom, message: "下" }, { scroll: top, message: "上" }]);
  expect(chosen?.message).toBe("上");
  expect(scrolls).toEqual(["top"]);
  expect(document.activeElement).toBe(top);
});

it("グループ全体へスクロールして中のファイル入力へフォーカスできる", () => {
  document.body.innerHTML = `<div id="group"><input type="file" id="file"></div><input id="later">`;
  const group = document.querySelector("#group")!;
  const file = document.querySelector<HTMLInputElement>("#file")!;
  const later = document.querySelector<HTMLInputElement>("#later")!;
  group.scrollIntoView = vi.fn();
  later.scrollIntoView = vi.fn();
  const chosen = scrollToFirstProblem([{ scroll: later }, { scroll: group, focus: file }]);
  expect(chosen?.scroll).toBe(group);
  expect(group.scrollIntoView).toHaveBeenCalled();
  expect(document.activeElement).toBe(file);
});

it("候補が無い・つながっていない要素だけなら何もしない", () => {
  const detached = document.createElement("input");
  expect(firstProblemInDocumentOrder([null, undefined, detached])).toBeNull();
  expect(scrollToFirstProblem([])).toBeNull();
});
