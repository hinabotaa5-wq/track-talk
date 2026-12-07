/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { CoachApplication } from "@/lib/types";

// 本体 #1413 T12：コーチのプロフィール編集の「写真（最大4枚）」節。追加・削除ができ、4枚で追加を無効にする。
// 証拠リンク・証拠画像の設定欄は置かない。
const apiFetch = vi.fn();
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => apiFetch(...args) }));
vi.mock("@/lib/shrink-image", () => ({ shrinkImage: async (file: File) => file }));
vi.mock("@/lib/cloudinary-upload", () => ({ uploadToCloudinary: async (_kind: string, _file: File, signed: { public_id: string }) => ({ public_id: signed.public_id }) }));
const { CoachGalleryForm } = await import("./coach-photo");

const base = {
  name: "コーチ", tier: "coach", events: ["100m"], best_record: "", achievements: "", years: 1, sns_urls: [], hitokoto: "",
  status: "pending", applied_at: "2026-12-01T00:00:00Z", reviewed_at: null, on_duty: false, daily_cap: 1, photo_url: "p",
  pledged: false, payouts_ready: false, service_types: [],
  proof_url: "https://worldathletics.org/athletes/x", proof_image_url: "https://img/proof",
} as unknown as CoachApplication;
const withPhotos = (ids: string[]): CoachApplication => ({ ...base, profile_photo_public_ids: ids, profile_photo_urls: ids.map((id) => `https://img/${id}`) });

let root: Root;
let container: HTMLDivElement;
let saved: CoachApplication[];
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
  apiFetch.mockReset();
  saved = [];
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); });

const renderForm = async (app: CoachApplication) => {
  await act(async () => root.render(<CoachGalleryForm application={app} token="t" onSaved={(a) => { saved.push(a); }} />));
};
const fileInput = () => container.querySelector<HTMLInputElement>('input[type="file"]');

it("T12：現在の写真を順番どおりに出し、削除で残りの並びを PUT /v1/coach/me/photos に送る", async () => {
  apiFetch.mockImplementation(async (_path: string, init: { body: string }) => ({ application: withPhotos(JSON.parse(init.body).photo_public_ids) }));
  await renderForm(withPhotos(["a", "b", "c"]));
  expect([...container.querySelectorAll("img")].map((img) => img.getAttribute("src"))).toEqual(["https://img/a", "https://img/b", "https://img/c"]);
  expect(container.textContent).toContain("並び替えはできない");
  const del = container.querySelector<HTMLButtonElement>('button[aria-label="写真2を削除"]')!;
  await act(async () => del.click());
  expect(apiFetch).toHaveBeenCalledWith("/v1/coach/me/photos", expect.objectContaining({ method: "PUT", token: "t" }));
  expect(JSON.parse(apiFetch.mock.calls[0][1].body)).toEqual({ photo_public_ids: ["a", "c"] });
  expect(saved.at(-1)?.profile_photo_public_ids).toEqual(["a", "c"]);
});

it("T12：ファイルを選ぶと署名付きで上げ、末尾に足した並びを保存する", async () => {
  apiFetch.mockImplementation(async (path: string, init: { body?: string }) => {
    if (path === "/v1/uploads/image") return { public_id: "track-talk/new" };
    return { application: withPhotos(JSON.parse(init.body ?? "{}").photo_public_ids) };
  });
  await renderForm(withPhotos(["a"]));
  const file = new File(["x"], "p.jpg", { type: "image/jpeg" });
  const input = fileInput()!;
  Object.defineProperty(input, "files", { value: [file], configurable: true });
  await act(async () => input.dispatchEvent(new Event("change", { bubbles: true })));
  await act(async () => {});
  const put = apiFetch.mock.calls.find(([path]) => path === "/v1/coach/me/photos");
  expect(JSON.parse(put![1].body)).toEqual({ photo_public_ids: ["a", "track-talk/new"] });
  expect(saved.at(-1)?.profile_photo_public_ids).toEqual(["a", "track-talk/new"]);
});

it("T12：4枚に達したら追加の入力を出さず、その旨を表示する", async () => {
  await renderForm(withPhotos(["a", "b", "c", "d"]));
  expect(fileInput()).toBeNull();
  expect(container.textContent).toContain("写真は4枚まで登録できます");
});

it("T12：証拠リンク・証拠画像の設定欄は置かない（現在値も編集欄も出さない）", async () => {
  await renderForm(withPhotos([]));
  expect(container.textContent).not.toContain("証拠");
  expect(container.textContent).not.toContain("公式記録");
  expect(container.querySelector('input[type="url"], input[type="text"]')).toBeNull();
  expect(container.innerHTML).not.toContain("https://img/proof");
});

it("T12：API のフィールドエラーを表示する", async () => {
  const { ApiRequestError } = await import("@/lib/api");
  apiFetch.mockRejectedValue(new ApiRequestError(422, { error: { code: "validation_error", message: "入力内容を確認してください", fields: { photo_public_ids: "写真は4枚まで登録できます" } } } as never));
  await renderForm(withPhotos(["a"]));
  await act(async () => container.querySelector<HTMLButtonElement>('button[aria-label="写真1を削除"]')!.click());
  expect(container.textContent).toContain("写真は4枚まで登録できます");
});
