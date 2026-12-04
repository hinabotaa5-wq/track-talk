/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ApiRequestError } from "@/lib/api";
import { CoachInviteForm } from "./coach-invite";
const apiFetch = vi.fn();
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => apiFetch(...args) }));
let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  apiFetch.mockReset();
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); });

async function fillAndSubmit(code: string) {
  const input = container.querySelector<HTMLInputElement>('input[aria-label="招待コード"]')!;
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  await act(async () => { setter.call(input, code); input.dispatchEvent(new Event("input", { bubbles: true })); });
  await act(async () => container.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
}

it("送信が成功すると、応答の application が親へ渡る", async () => {
  const application = { name: "Elliot Jones", status: "approved" };
  apiFetch.mockResolvedValue({ application });
  const onAccepted = vi.fn();
  await act(async () => root.render(<CoachInviteForm token="test" onAccepted={onAccepted} />));
  await fillAndSubmit("ABCD1234");
  expect(apiFetch).toHaveBeenCalledWith("/v1/coach/invite", expect.objectContaining({ method: "POST" }));
  expect(JSON.parse(apiFetch.mock.calls[0][1].body)).toEqual({ code: "ABCD1234" });
  expect(onAccepted).toHaveBeenCalledWith(application);
});

it("エラー時はフィールドエラーが表示される", async () => {
  apiFetch.mockRejectedValue(new ApiRequestError(422, { error: { code: "validation_error", message: "入力内容を確認してください", fields: { code: "この招待コードは使えません" } } }));
  const onAccepted = vi.fn();
  await act(async () => root.render(<CoachInviteForm token="test" onAccepted={onAccepted} />));
  await fillAndSubmit("ZZZZZZZZ");
  expect(container.textContent).toContain("この招待コードは使えません");
  expect(onAccepted).not.toHaveBeenCalled();
});
