/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ConfirmProvider } from "@/components/confirm-dialog";
import { ApiRequestError } from "@/lib/api";
import { en } from "@/lib/i18n-en";
import { OpsAlertTestSend } from "./admin-ops";

const apiFetch = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch }));

// 本体 #2177: 運用監視の「警告メールの試験送信」。

let container: HTMLDivElement;
let root: Root;

beforeEach(async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  apiFetch.mockReset();
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
  await act(async () =>
    root.render(
      <ConfirmProvider>
        <OpsAlertTestSend token="admin-token" />
      </ConfirmProvider>,
    ),
  );
});

afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  vi.unstubAllGlobals();
});

function sendButton(): HTMLButtonElement {
  const button = container.querySelector<HTMLButtonElement>('[data-testid="ops-alert-test"] button');
  if (!button) throw new Error("send button missing");
  return button;
}

function dialogButton(label: string): HTMLButtonElement {
  const dialog = container.querySelector('[role="alertdialog"]');
  const button = [...(dialog?.querySelectorAll("button") ?? [])].find((b) => b.textContent === label);
  if (!button) throw new Error(`dialog button ${label} missing`);
  return button;
}

async function click(button: HTMLButtonElement) {
  await act(async () => {
    button.click();
  });
}

function statusText(): string {
  return container.querySelector('[role="status"]')?.textContent ?? "";
}

it("shows the button and sends nothing when the confirmation is cancelled", async () => {
  expect(sendButton().textContent).toBe("試験送信する");
  await click(sendButton());
  expect(container.querySelector('[role="alertdialog"]')?.textContent).toContain(
    "設定済みの宛先へ警告メールの試験送信を1通送りますか？",
  );
  await click(dialogButton("やめる"));
  expect(container.querySelector('[role="alertdialog"]')).toBeNull();
  expect(apiFetch).not.toHaveBeenCalled();
  expect(statusText()).toBe("");
});

it("posts without a body, disables the button while sending, and reports success", async () => {
  let resolve: (value: unknown) => void = () => {};
  apiFetch.mockReturnValue(new Promise((r) => { resolve = r; }));
  await click(sendButton());
  await click(dialogButton("試験送信する"));
  expect(apiFetch).toHaveBeenCalledTimes(1);
  expect(apiFetch).toHaveBeenCalledWith("/v1/admin/ops/alert-test", { token: "admin-token", method: "POST" });
  expect(sendButton().disabled).toBe(true);
  expect(sendButton().textContent).toBe("送信中…");
  await act(async () => resolve({ sent: true }));
  expect(sendButton().disabled).toBe(false);
  expect(statusText()).toBe("試験メールを送信しました。受信箱を確認してください。");
  expect(statusText()).not.toContain("届きました");
});

it.each([
  ["ops_alert_email_missing", "設定されていないため送信しませんでした"],
  ["ops_alert_email_placeholder", "設定例のプレースホルダーのままのため送信しませんでした"],
  ["mail_not_configured", "メールの送信設定（SMTP または Resend）がないため送信しませんでした"],
])("shows the setup reason for %s", async (code, want) => {
  apiFetch.mockRejectedValue(new ApiRequestError(409, { error: { code, message: "server text" } }));
  await click(sendButton());
  await click(dialogButton("試験送信する"));
  expect(statusText()).toContain(want);
  expect(sendButton().disabled).toBe(false);
});

it("shows the cooldown message on 429", async () => {
  apiFetch.mockRejectedValue(new ApiRequestError(429, { error: { code: "rate_limited", message: "server text" } }));
  await click(sendButton());
  await click(dialogButton("試験送信する"));
  expect(statusText()).toBe("試験送信は60秒に1回までです。しばらく待ってから再度お試しください。");
});

it("shows the daily limit message on 429 ops_alert_test_daily_limit (#2192)", async () => {
  apiFetch.mockRejectedValue(new ApiRequestError(429, { error: { code: "ops_alert_test_daily_limit", message: "server text" } }));
  await click(sendButton());
  await click(dialogButton("試験送信する"));
  expect(statusText()).toBe("試験送信は1日10回までです。日本時間の0時以降にもう一度お試しください。");
});

it.each([
  ["502", new ApiRequestError(502, { error: { code: "ops_alert_send_failed", message: "smtp: auth failed" } })],
  ["network", new ApiRequestError(0, { error: { code: "network", message: "x" } })],
])("shows a generic failure for %s without raw details", async (_name, error) => {
  apiFetch.mockRejectedValue(error);
  await click(sendButton());
  await click(dialogButton("試験送信する"));
  expect(statusText()).toBe("送信できませんでした。時間をおいて再度お試しください。");
  expect(container.textContent).not.toContain("smtp");
});

it("never shows a recipient address and has English for every label", () => {
  expect(container.textContent).not.toMatch(/@/);
  for (const key of [
    "警告メールの試験送信",
    "設定済みの宛先へ、警告メールの試験送信を1通送ります。届いたかと不達通知が来ていないかは受信箱で確認してください。",
    "試験送信する",
    "送信中…",
    "設定済みの宛先へ警告メールの試験送信を1通送りますか？",
    "異常は起こさず、試験であることが分かる固定の文面を送ります。",
    "試験メールを送信しました。受信箱を確認してください。",
    "試験送信は60秒に1回までです。しばらく待ってから再度お試しください。",
    "送信できませんでした。時間をおいて再度お試しください。",
    "送信の設定に問題があるため送信しませんでした。",
    "警告メールの宛先（OPS_ALERT_EMAIL）が設定されていないため送信しませんでした。宛先を設定してから再度お試しください。",
    "警告メールの宛先（OPS_ALERT_EMAIL）が設定例のプレースホルダーのままのため送信しませんでした。実在する宛先に設定してから再度お試しください。",
    "メールの送信設定（SMTP または Resend）がないため送信しませんでした。送信設定をしてから再度お試しください。",
  ]) {
    expect(en[key], key).toBeTruthy();
  }
});
