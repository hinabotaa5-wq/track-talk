// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import ConsentPage from "./page";

const { state, apiFetch, replace, refreshProfile } = vi.hoisted(() => ({
  state: {
    session: null as { user: { id: string } } | null,
    profile: null as { overseas_consent: boolean; documents_consent: boolean } | null,
    loading: true,
    token: null as string | null,
  },
  apiFetch: vi.fn(),
  replace: vi.fn(),
  refreshProfile: vi.fn(),
}));
vi.mock("next/navigation", () => ({ useRouter: () => ({ replace }), useSearchParams: () => new URLSearchParams("next=/coaching") }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => ({ ...state, refreshProfile }) }));
vi.mock("@/lib/api", () => ({ apiFetch, ApiRequestError: class extends Error {} }));

let root: Root;
let div: HTMLDivElement;
let resolveResidence: (value: { country: string; state: string }) => void;

beforeEach(() => {
  vi.clearAllMocks();
  state.session = null;
  state.profile = null;
  state.loading = true;
  state.token = null;
  apiFetch.mockImplementation((path: string) => {
    if (path === "/v1/me/residence") return new Promise((resolve) => { resolveResidence = resolve; });
    if (path === "/v1/me/consents/text-retention") return Promise.resolve({ deadline: null });
    return Promise.resolve(undefined);
  });
  div = document.createElement("div");
  document.body.append(div);
  root = createRoot(div);
});
afterEach(async () => {
  await act(async () => root.unmount());
  div.remove();
});

const checkbox = () => div.querySelector<HTMLInputElement>('input[type="checkbox"]');
const consentButton = () => [...div.querySelectorAll("button")].find((b) => b.textContent === "同意して続ける");

// #2247: ログイン確認中（token がまだ無い）に同意フォームを出すと、その間に入れたチェックが
// ログイン確定・居住国取得後の描き直しで失われ、「同意して続ける」が押せないまま残った。
it("ログイン状態と居住国が分かるまで、同意フォームを出さずに読み込み中を表示する", async () => {
  await act(async () => root.render(<ConsentPage />));
  expect(div.textContent).toContain("読み込み中...");
  expect(checkbox()).toBeNull();
  expect(consentButton()).toBeUndefined();

  // ログインは分かったが、居住国はまだ取得中。
  state.loading = false;
  state.token = "token";
  state.session = { user: { id: "runner" } };
  state.profile = { overseas_consent: false, documents_consent: false };
  await act(async () => root.render(<ConsentPage />));
  expect(checkbox()).toBeNull();
  expect(consentButton()).toBeUndefined();

  await act(async () => resolveResidence({ country: "JP", state: "" }));
  const check = checkbox();
  if (!check) throw new Error("checkbox missing");
  expect(consentButton()?.disabled).toBe(true);
  await act(async () => check.click());
  // 国外提供は別のチェック（#2316 1H-04）。両方入れるまで押せない。
  expect(consentButton()?.disabled).toBe(true);
  const checks = Array.from(div.querySelectorAll<HTMLInputElement>('input[type="checkbox"]'));
  expect(checks).toHaveLength(2);
  await act(async () => checks[1].click());
  expect(consentButton()?.disabled).toBe(false);
  expect(replace).not.toHaveBeenCalled();
});

it("未ログインと分かったら、同意フォームを出さずにログインへ移る", async () => {
  state.loading = false;
  await act(async () => root.render(<ConsentPage />));
  expect(checkbox()).toBeNull();
  expect(replace).toHaveBeenCalledWith(expect.stringMatching(/^\/login/));
});
