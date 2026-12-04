/** @vitest-environment jsdom */
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { CoachInvite } from "@/lib/types";
import Page from "./page";
const apiFetch = vi.fn();
vi.mock("@/components/auth-provider", () => ({ useAuth: () => ({ token: "tok" }) }));
vi.mock("next/link", () => ({ default: ({ href, children, ...props }: { href: string; children: ReactNode }) => <a href={href} {...props}>{children}</a> }));
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => apiFetch(...args) }));
vi.mock("@/lib/cloudinary-upload", () => ({ uploadToCloudinary: async (_kind: string, _file: unknown, signed: { public_id: string }) => ({ public_id: signed.public_id }) }));
vi.mock("@/lib/shrink-image", () => ({ shrinkImage: async (file: File) => file }));
const existing: CoachInvite = { code: "EXISTCD1", label: "", name: "既存コーチ", country_code: "JP", created_at: "2026-12-01T00:00:00Z", used_by: null, used_at: null };
const issued: CoachInvite = { code: "NEWCD123", label: "", name: "新規コーチ", country_code: "JP", created_at: "2026-12-04T00:00:00Z", used_by: null, used_at: null };
let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  apiFetch.mockReset();
  vi.stubGlobal("confirm", () => true);
  apiFetch.mockImplementation((path: string, options?: { method?: string }) => {
    if (path === "/v1/admin/coaching/invite-codes" && options?.method === "POST") return Promise.resolve({ invite: issued });
    if (path === "/v1/admin/coaching/invite-codes") return Promise.resolve({ invites: [existing] });
    if (path.startsWith("/v1/admin/coaching/invite-codes/") && options?.method === "DELETE") return Promise.resolve({ code: "EXISTCD1", deleted: true });
    if (path === "/v1/uploads/image") return Promise.resolve({ cloud_name: "demo", api_key: "key", timestamp: 1, public_id: "track-talk/new-photo", signature: "sig", upload_preset: "", allowed_formats: "jpg", resource_type: "image" });
    return Promise.resolve({});
  });
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); vi.unstubAllGlobals(); });
async function render() {
  await act(async () => root.render(<Page />));
  await act(async () => { await Promise.resolve(); });
}
const setter = (proto: HTMLInputElement | HTMLTextAreaElement) => Object.getOwnPropertyDescriptor(proto.constructor.prototype, "value")!.set!;
async function type(input: HTMLInputElement | HTMLTextAreaElement, value: string) {
  await act(async () => { setter(input).call(input, value); input.dispatchEvent(new Event("input", { bubbles: true })); });
}
async function fillRequired(withPhoto: boolean) {
  const form = container.querySelector("form")!;
  const inputs = [...form.querySelectorAll("input")];
  const areas = [...form.querySelectorAll("textarea")];
  await type(inputs[1], "新規コーチ");
  const eventButton = [...form.querySelectorAll("button")].find((b) => b.textContent === "100m")!;
  await act(async () => eventButton.click());
  await type(inputs[2], "100m 10秒00");
  await type(areas[0], "全国大会の実績");
  await type(areas[1], "https://example.com/coach");
  if (withPhoto) {
    const fileInput = form.querySelector<HTMLInputElement>('input[type="file"]')!;
    const file = new File(["x"], "photo.jpg", { type: "image/jpeg" });
    Object.defineProperty(fileInput, "files", { value: [file], configurable: true });
    await act(async () => fileInput.dispatchEvent(new Event("change", { bubbles: true })));
  }
}
const submit = () => act(async () => container.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));

it("フォームから発行でき、一覧に未使用として出る", async () => {
  await render();
  expect(container.textContent).toContain("EXISTCD1");
  expect(container.textContent).toContain("未使用");
  await fillRequired(true);
  await submit();
  await act(async () => { await Promise.resolve(); });
  const post = apiFetch.mock.calls.find(([path, options]) => path === "/v1/admin/coaching/invite-codes" && options?.method === "POST");
  expect(post).toBeTruthy();
  expect(JSON.parse(post![1].body)).toMatchObject({ name: "新規コーチ", photo_public_id: "track-talk/new-photo", events: ["100m"] });
  expect(container.textContent).toContain("発行した招待コード");
  expect(container.textContent).toContain("NEWCD123");
});

it("写真未選択では発行できない", async () => {
  await render();
  await fillRequired(false);
  await submit();
  expect(container.textContent).toContain("顔写真を選んでください");
  expect(apiFetch.mock.calls.some(([path, options]) => path === "/v1/admin/coaching/invite-codes" && options?.method === "POST")).toBe(false);
});

it("未使用の削除ができる", async () => {
  await render();
  expect(container.textContent).toContain("EXISTCD1");
  const remove = [...container.querySelectorAll("button")].find((b) => b.textContent === "削除")!;
  await act(async () => remove.click());
  await act(async () => { await Promise.resolve(); });
  expect(apiFetch.mock.calls.some(([path, options]) => path === "/v1/admin/coaching/invite-codes/EXISTCD1" && options?.method === "DELETE")).toBe(true);
  expect(container.textContent).not.toContain("EXISTCD1");
});

// 本体 #1191：招待コード発行の記録の表示モード。
it("記録の表示で「『現役コーチ』と表示」を選ぶと best_record_display を送る（本体 #1191）", async () => {
  await render();
  await fillRequired(true);
  const radios = [...container.querySelectorAll<HTMLInputElement>('input[type="radio"][name="invite-best-record-display"]')];
  expect(radios).toHaveLength(2);
  expect(radios[0].checked).toBe(true);
  await act(async () => radios[1].click());
  await submit();
  await act(async () => { await Promise.resolve(); });
  const post = apiFetch.mock.calls.find(([path, options]) => path === "/v1/admin/coaching/invite-codes" && options?.method === "POST");
  expect(post).toBeTruthy();
  expect(JSON.parse(post![1].body)).toMatchObject({ best_record_display: "active_coach" });
});

it("一覧では active_coach の招待に「現役コーチ」と表示の印が出る（本体 #1191）", async () => {
  apiFetch.mockImplementation((path: string) => {
    if (path === "/v1/admin/coaching/invite-codes") return Promise.resolve({ invites: [{ ...existing, best_record_display: "active_coach" }] });
    return Promise.resolve({});
  });
  await render();
  expect(container.textContent).toContain("記録の表示：『現役コーチ』と表示");
});
