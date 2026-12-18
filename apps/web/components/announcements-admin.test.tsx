/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { AnnouncementsAdmin } from "./announcements-admin";

const fetch = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api", () => ({ apiFetch: fetch, apiErrorText: () => "失敗" }));
vi.mock("@/components/confirm-dialog", () => ({ useConfirm: () => vi.fn() }));

let root: Root, container: HTMLDivElement;

function type(el: HTMLInputElement | HTMLTextAreaElement, value: string) {
  const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
  Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(el, value);
  el.dispatchEvent(new Event("input", { bubbles: true }));
}

function button(text: string) {
  return [...container.querySelectorAll("button")].find((b) => b.textContent === text)!;
}

beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  fetch.mockReset();
  fetch.mockImplementation(async (path: string, init?: RequestInit) => {
    if (path === "/v1/admin/announcements/recipients") return { in_app: 120, push: 45, push_configured: true };
    if (path === "/v1/admin/announcements" && init?.method === "POST") return { in_app: 120, push_recipients: 44 };
    return { announcements: [] };
  });
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});

afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
});

it("人数を見て「送信」と入力するまで、全員には送れない", async () => {
  await act(async () => root.render(<AnnouncementsAdmin token="t" />));
  expect(button("全員に送る...").disabled).toBe(true);
  await act(async () => {
    type(container.querySelector("input")!, "コーチ機能が始まりました");
    type(container.querySelector("textarea")!, "パーソナル指導を受けられます");
  });
  expect(button("全員に送る...").disabled).toBe(true);
  expect(button("自分にだけ試し送信").disabled).toBe(true);
  const check = container.querySelector<HTMLInputElement>('input[type="checkbox"]')!;
  expect(check.checked).toBe(false);
  await act(async () => {
    container.querySelector<HTMLInputElement>('input[type="radio"]')!.click();
    check.click();
  });
  expect(button("全員に送る...").disabled).toBe(true);
  await act(async () => button("自分にだけ試し送信").click());
  await act(async () => button("全員に送る...").click());
  expect(container.textContent).toContain("ベル: 120人");
  expect(container.textContent).toContain("プッシュ: 45人");
  const send = button("全員に送信");
  expect(send.disabled).toBe(true);
  const confirmInput = container.querySelector<HTMLInputElement>('[role="alertdialog"] input')!;
  await act(async () => type(confirmInput, "そうしん"));
  expect(send.disabled).toBe(true);
  await act(async () => type(confirmInput, "送信"));
  expect(send.disabled).toBe(false);
  await act(async () => send.click());
  const post = fetch.mock.calls.find(([path, init]) => path === "/v1/admin/announcements" && init?.method === "POST")!;
  const payload = JSON.parse(post[1].body as string);
  expect(payload).toMatchObject({ title: "コーチ機能が始まりました", body: "パーソナル指導を受けられます", url: "/coaching", push: true, confirm: "送信" });
  expect(payload.id).toMatch(/^[0-9a-f-]{36}$/);
  expect(container.textContent).toContain("ベル 120人、プッシュ 44人に送りました");
});

it("主要タブに規約・プライバシーを足した移動先から選べる（#1866）", async () => {
  await act(async () => root.render(<AnnouncementsAdmin token="t" />));
  const radios = container.querySelectorAll<HTMLInputElement>('input[type="radio"]');
  expect([...radios].map((input) => input.value)).toEqual(["/coaching", "/memo", "/competitions", "/terms", "/privacy"]);
  expect(container.textContent).not.toContain("サイト内のパス");
  await act(async () => {
    type(container.querySelector("input")!, "規約改定のお知らせ");
    type(container.querySelector("textarea")!, "詳細です");
    radios[3].click();
  });
  await act(async () => button("自分にだけ試し送信").click());
  const request = fetch.mock.calls.find(([path]) => path === "/v1/admin/announcements/test")!;
  expect(JSON.parse(request[1].body as string).url).toBe("/terms");
  await act(async () => button("全員に送る...").click());
  expect(JSON.parse(request[1].body as string).push).toBe(false);
  expect(container.textContent).toContain("プッシュ: 送らない");
  expect(container.textContent).toContain("タップで開く: 規約");
});

it("送信の記録では規約・プライバシーの行き先を名前で出す（#1866）", async () => {
  fetch.mockImplementation(async () => ({
    announcements: [
      {
        id: "a1",
        title: "プライバシー改定",
        body: "詳細です",
        url: "/privacy",
        created_at: "2026-12-15T00:00:00Z",
        in_app_count: 10,
        finished_at: "2026-12-15T00:00:00Z",
        push_recipients: 0,
        canceled_at: null,
        sender_id: "admin-1",
      },
    ],
  }));
  await act(async () => root.render(<AnnouncementsAdmin token="t" />));
  expect(container.textContent).toContain("開く: プライバシー");
});

it("同じ文面で試し送信するまで全員には送れず、文面を変えたら試し直しが要る（穴調査 8-4）", async () => {
  await act(async () => root.render(<AnnouncementsAdmin token="t" />));
  await act(async () => {
    type(container.querySelector("input")!, "お知らせ");
    type(container.querySelector("textarea")!, "本文です");
    container.querySelector<HTMLInputElement>('input[type="radio"]')!.click();
  });
  expect(button("全員に送る...").disabled).toBe(true);
  expect(container.textContent).toContain("この文面で自分に試し送信すると、全員に送れるようになります。");
  await act(async () => button("自分にだけ試し送信").click());
  expect(button("全員に送る...").disabled).toBe(false);
  expect(container.textContent).not.toContain("この文面で自分に試し送信すると");
  await act(async () => type(container.querySelector("textarea")!, "本文を直しました"));
  expect(button("全員に送る...").disabled).toBe(true);
  await act(async () => button("自分にだけ試し送信").click());
  expect(button("全員に送る...").disabled).toBe(false);
});

it("試し送信に失敗したら全員には送れないまま", async () => {
  fetch.mockImplementation(async (path: string) => {
    if (path === "/v1/admin/announcements/test") throw new Error("down");
    return { announcements: [] };
  });
  await act(async () => root.render(<AnnouncementsAdmin token="t" />));
  await act(async () => {
    type(container.querySelector("input")!, "お知らせ");
    type(container.querySelector("textarea")!, "本文です");
    container.querySelector<HTMLInputElement>('input[type="radio"]')!.click();
  });
  await act(async () => button("自分にだけ試し送信").click());
  expect(button("全員に送る...").disabled).toBe(true);
});
