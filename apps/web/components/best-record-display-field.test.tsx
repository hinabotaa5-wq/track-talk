/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { BestRecordDisplayField } from "./best-record-display-field";

let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); });

// 本体 #1191：記録の表示モードの共用2択フィールド。
it("2択のラジオを出し、選ぶと onChange に値が渡る", async () => {
  const onChange = vi.fn();
  await act(async () => root.render(<BestRecordDisplayField value="best_record" onChange={onChange} name="best-record-display" />));
  const radios = [...container.querySelectorAll<HTMLInputElement>('input[type="radio"]')];
  expect(radios).toHaveLength(2);
  expect(container.textContent).toContain("記録の表示");
  expect(container.textContent).toContain("記録を表示");
  expect(container.textContent).toContain("『現役コーチ』と表示");
  expect(radios[0].checked).toBe(true);
  expect(radios[1].checked).toBe(false);
  await act(async () => radios[1].click());
  expect(onChange).toHaveBeenCalledWith("active_coach");
});

it("name を渡すとラジオのグループ名になる", async () => {
  await act(async () => root.render(<BestRecordDisplayField value="active_coach" onChange={() => {}} name="custom-name" />));
  const radios = [...container.querySelectorAll<HTMLInputElement>('input[type="radio"]')];
  expect(radios.map((r) => r.name)).toEqual(["custom-name", "custom-name"]);
  expect(radios[1].checked).toBe(true);
});
