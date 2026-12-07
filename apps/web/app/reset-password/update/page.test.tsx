/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { beforeEach, describe, expect, it, vi } from "vitest";

const h = vi.hoisted(() => ({
  updateUser: vi.fn(),
  signOut: vi.fn(),
}));

vi.mock("@/lib/supabase", () => ({
  createClient: () => ({
    auth: {
      updateUser: h.updateUser,
      signOut: h.signOut,
      onAuthStateChange: () => ({ data: { subscription: { unsubscribe: () => {} } } }),
      getSession: async () => ({ data: { session: { access_token: "tok" } } }),
    },
  }),
}));
vi.mock("@/lib/password-recovery", () => ({
  isRecentRecoverySession: () => true,
  recoveryWindowSeconds: 3600,
}));
vi.mock("@/lib/pwned-password", () => ({
  isPwnedPassword: async () => false,
  pwnedPasswordMessage: "このパスワードは漏洩しています",
}));

import UpdatePasswordPage from "./page";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function setValue(input: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
  setter.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
}

async function renderAndFill() {
  const div = document.createElement("div");
  document.body.appendChild(div);
  let root: Root | undefined;
  await act(async () => {
    root = createRoot(div);
    root.render(<UpdatePasswordPage />);
  });
  await act(async () => {});
  const inputs = div.querySelectorAll("input[type='password']");
  await act(async () => {
    setValue(inputs[0] as HTMLInputElement, "new-password-1");
    setValue(inputs[1] as HTMLInputElement, "new-password-1");
  });
  return {
    div,
    async submit() {
      const form = div.querySelector("form")!;
      await act(async () => {
        form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
      });
      await act(async () => {});
    },
    async unmount() {
      await act(async () => {
        root!.unmount();
      });
      div.remove();
    },
  };
}

describe("パスワード再設定ページ（防御監査 AUT-FULL-09）", () => {
  beforeEach(() => {
    h.updateUser.mockReset();
    h.signOut.mockReset();
    h.signOut.mockResolvedValue({ error: null });
  });

  it("再設定が成功したら他のセッションを失効させる", async () => {
    h.updateUser.mockResolvedValue({ error: null });
    const view = await renderAndFill();
    try {
      await view.submit();
      expect(h.updateUser).toHaveBeenCalledTimes(1);
      expect(h.signOut).toHaveBeenCalledTimes(1);
      expect(h.signOut).toHaveBeenCalledWith({ scope: "others" });
      expect(view.div.textContent).toContain("パスワードを変更しました。");
    } finally {
      await view.unmount();
    }
  });

  it("再設定が失敗したら失効させない", async () => {
    h.updateUser.mockResolvedValue({ error: { message: "weak password" } });
    const view = await renderAndFill();
    try {
      await view.submit();
      expect(h.updateUser).toHaveBeenCalledTimes(1);
      expect(h.signOut).not.toHaveBeenCalled();
    } finally {
      await view.unmount();
    }
  });
});
