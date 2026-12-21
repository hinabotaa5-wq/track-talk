/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const h = vi.hoisted(() => ({
  listFactors: vi.fn(),
  enroll: vi.fn(),
  unenroll: vi.fn(),
}));

vi.mock("@/lib/supabase", () => ({
  createClient: () => ({
    auth: {
      mfa: { listFactors: h.listFactors, enroll: h.enroll, unenroll: h.unenroll },
      refreshSession: async () => ({}),
    },
  }),
}));
vi.mock("@/components/auth-provider", () => ({
  useAuth: () => ({
    session: { user: { id: "u1" } },
    loading: false,
    profile: null,
    refreshProfile: async () => {},
  }),
}));
vi.mock("@/components/confirm-dialog", () => ({ useConfirm: () => async () => true }));
vi.mock("next/navigation", () => ({
  useRouter: () => ({ replace: () => {}, refresh: () => {} }),
}));

import SecurityPage from "./page";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let div: HTMLDivElement;
let root: Root;

async function render() {
  await act(async () => {
    root.render(<SecurityPage />);
  });
  await act(async () => {});
}

function buttonByText(text: string) {
  return [...div.querySelectorAll("button")].find((b) => b.textContent === text) as HTMLButtonElement;
}

beforeEach(() => {
  window.matchMedia = window.matchMedia ?? ((query: string) => ({
    matches: false,
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
  }) as unknown as MediaQueryList);
  h.listFactors.mockReset();
  h.enroll.mockReset();
  h.unenroll.mockReset();
  div = document.createElement("div");
  document.body.appendChild(div);
  root = createRoot(div);
});

afterEach(() => {
  act(() => root.unmount());
  div.remove();
});

describe("SecurityPage", () => {
  it("M-15：読み込みに失敗したら読み込み中のままにせず、再試行できる", async () => {
    h.listFactors.mockResolvedValueOnce({ data: null, error: { message: "unavailable" } });
    await render();
    expect(div.querySelector("[data-testid=security-load-error]")).not.toBeNull();
    expect(div.textContent).toContain("二段階認証の設定を読み込めませんでした");
    expect(div.querySelector("[role=status]")).toBeNull();

    h.listFactors.mockResolvedValueOnce({ data: { totp: [], all: [] }, error: null });
    await act(async () => buttonByText("再試行").click());
    await act(async () => {});
    expect(div.querySelector("[data-testid=security-load-error]")).toBeNull();
    expect(div.textContent).toContain("まだ設定していません");
  });

  it("Google ログインの人にも合う文言にする", async () => {
    h.listFactors.mockResolvedValue({ data: { totp: [], all: [] }, error: null });
    await render();
    expect(div.textContent).toContain("パスワードや Google でのログインに加えて");
  });

  it("未確認の設定を片づけたら、解除メールが届くことがあると案内する", async () => {
    h.listFactors
      .mockResolvedValueOnce({ data: { totp: [], all: [] }, error: null })
      .mockResolvedValueOnce({ data: { totp: [], all: [{ id: "f1", status: "unverified" }] }, error: null });
    h.enroll
      .mockResolvedValueOnce({ data: null, error: { code: "too_many_enrolled_mfa_factors" } })
      .mockResolvedValueOnce({ data: { id: "f2", totp: { qr_code: "data:image/svg+xml,x", secret: "SECRET" } }, error: null });
    h.unenroll.mockResolvedValue({ data: {}, error: null });
    await render();
    await act(async () => buttonByText("設定を始める").click());
    await act(async () => {});
    expect(h.unenroll).toHaveBeenCalledWith({ factorId: "f1" });
    expect(div.textContent).toContain("「二段階認証を解除しました」というメールが届くことがあります");
    expect(div.textContent).toContain("設定済みの二段階認証を解除したものではありません");
  });
});
