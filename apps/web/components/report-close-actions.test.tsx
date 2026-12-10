/** @vitest-environment jsdom */
import { act, createElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ReportCloseActions } from "./report-close-actions";
import type { AdminReport } from "@/lib/types";

const fetch = vi.hoisted(() => vi.fn());
const confirmDialog = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api", async (original) => ({ ...(await original<typeof import("@/lib/api")>()), apiFetch: fetch }));
vi.mock("@/components/confirm-dialog", async (original) => ({
  ...(await original<typeof import("@/components/confirm-dialog")>()),
  useConfirm: () => confirmDialog,
}));

import { ApiRequestError } from "@/lib/api";

let root: Root, container: HTMLDivElement;
const onClosed = vi.fn();

const report = (over: Partial<AdminReport>) =>
  ({ id: "r1", target_type: "post", target_id: "t1", status: "open", target_hidden: false, ...over }) as AdminReport;

function button() {
  return [...container.querySelectorAll("button")].find((b) => b.textContent === "対応を終える");
}

async function show(r: AdminReport) {
  await act(async () => root.render(createElement(ReportCloseActions, { report: r, token: "token", onClosed })));
}

async function clickClose() {
  await act(async () => button()!.dispatchEvent(new MouseEvent("click", { bubbles: true })));
}

beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  fetch.mockReset();
  fetch.mockResolvedValue(undefined);
  confirmDialog.mockReset();
  confirmDialog.mockResolvedValue(true);
  onClosed.mockReset();
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});

afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
});

// T1（本体 #1555）：未対応なら7種すべてに出し、未対応でなければ出さない。
it("T1: 未対応の通報は7種すべてに「対応を終える」が出る", async () => {
  const types: AdminReport["target_type"][] = [
    "post",
    "comment",
    "injury_note",
    "review_response",
    "coaching_message",
    "coaching_consultation",
    "practice_rating",
  ];
  for (const target_type of types) {
    await show(report({ target_type }));
    expect(button(), target_type).toBeDefined();
  }
});

it("T1: 未対応でない通報には出ない", async () => {
  for (const status of ["reviewed", "actioned", "dismissed"] as const) {
    await show(report({ status }));
    expect(button(), status).toBeUndefined();
  }
});

it("押すと close API を呼び、ボタンが消えて onClosed が呼ばれる", async () => {
  await show(report({}));
  await clickClose();
  expect(fetch).toHaveBeenCalledWith("/v1/admin/reports/r1/close", { method: "POST", token: "token" });
  expect(button()).toBeUndefined();
  expect(onClosed).toHaveBeenCalledTimes(1);
});

// T5：確認でやめたら API を呼ばない。確認文面は種別で出し分ける。
it("T5: 確認でやめたら API を呼ばない", async () => {
  confirmDialog.mockResolvedValue(false);
  await show(report({}));
  await clickClose();
  expect(fetch).not.toHaveBeenCalled();
  expect(button()).toBeDefined();
  expect(onClosed).not.toHaveBeenCalled();
});

it("T5: 確認文面は保存期間の削除が止まる3種とそれ以外で出し分ける", async () => {
  const cases: [AdminReport["target_type"], string][] = [
    ["post", "画面からは未対応に戻せません。"],
    ["coaching_message", "画面からは未対応に戻せません。保存期間を過ぎたやりとりは、このあと消える対象になります。"],
    ["coaching_consultation", "画面からは未対応に戻せません。保存期間を過ぎた相談と動画は、このあと消える対象になります。"],
    ["review_response", "画面からは未対応に戻せません。保存期間を過ぎた添削の動画は、このあと消える対象になります。"],
  ];
  for (const [target_type, body] of cases) {
    confirmDialog.mockClear();
    await show(report({ target_type }));
    await clickClose();
    expect(confirmDialog, target_type).toHaveBeenCalledWith({
      title: "この通報の対応を終えますか？",
      body,
      confirmLabel: "対応を終える",
    });
    // 次の種別でもボタンが出るよう、完了状態を戻す。
    await act(async () => root.render(createElement("div")));
  }
});

// T6：送信中は無効化、失敗は理由表示＋やり直し可、404 は終えた扱い。
it("T6: 送信中はボタンが無効化され二重に押せない", async () => {
  let resolveFetch: (v: unknown) => void = () => {};
  fetch.mockImplementation(() => new Promise((resolve) => { resolveFetch = resolve; }));
  await show(report({}));
  await clickClose();
  expect(button()!.disabled).toBe(true);
  await clickClose();
  expect(fetch).toHaveBeenCalledTimes(1);
  await act(async () => resolveFetch(undefined));
  expect(button()).toBeUndefined();
});

it("T6: 失敗したら API の理由を表示し、ボタンが残ってやり直せる", async () => {
  fetch.mockRejectedValueOnce(
    new ApiRequestError(403, { error: { code: "mfa_required", message: "この操作には二段階認証が必要です" } }),
  );
  await show(report({}));
  await clickClose();
  const alert = container.querySelector('[role="alert"]');
  expect(alert?.textContent).toContain("この操作には二段階認証が必要です");
  expect(button()).toBeDefined();
  expect(onClosed).not.toHaveBeenCalled();
  await clickClose();
  expect(fetch).toHaveBeenCalledTimes(2);
  expect(button()).toBeUndefined();
  expect(onClosed).toHaveBeenCalledTimes(1);
});

it("T6: 404 では「すでに終えています」が残り、ボタンが消えて onClosed が呼ばれる", async () => {
  fetch.mockRejectedValue(new ApiRequestError(404, { error: { code: "not_found", message: "見つかりませんでした" } }));
  await show(report({}));
  await clickClose();
  expect(container.textContent).toContain("すでに終えています");
  expect(button()).toBeUndefined();
  expect(onClosed).toHaveBeenCalledTimes(1);
});

// T7：secondary の Button で描画し、下線テキストにしない。
it("T7: ボタンは secondary の Button で描画し、下線テキストにしない", async () => {
  await show(report({}));
  const b = button()!;
  expect(b.className).toContain("border-white/25");
  expect(b.className).toContain("rounded-full");
  expect(b.className).not.toContain("underline");
  expect(b.className).not.toContain("bg-red-600");
  expect(b.getAttribute("type")).toBe("button");
});
