/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { beforeEach, describe, expect, it, vi } from "vitest";

const h = vi.hoisted(() => ({
  updateUser: vi.fn(),
  signOut: vi.fn(),
}));

vi.mock("@/lib/supabase", () => ({
  createClient: () => ({ auth: { updateUser: h.updateUser, signOut: h.signOut } }),
}));
vi.mock("@/lib/confirm-password", () => ({
  confirmCurrentPassword: async () => "",
}));
vi.mock("@/lib/pwned-password", () => ({
  isPwnedPassword: async () => false,
  pwnedPasswordMessage: "このパスワードは漏洩しています",
}));
vi.mock("@/components/auth-provider", () => ({
  useAuth: () => ({ session: null, loading: false }),
}));
vi.mock("./auth-captcha", () => ({
  useCaptcha: () => ({ required: false, token: "", ready: true, captchaToken: undefined, reset: () => {}, widget: null }),
}));

import { PasswordSection } from "./account-forms";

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
    root.render(<PasswordSection email="a@example.com" />);
  });
  const inputs = div.querySelectorAll("input[type='password']");
  await act(async () => {
    setValue(inputs[0] as HTMLInputElement, "current-password");
    setValue(inputs[1] as HTMLInputElement, "new-password-1");
    setValue(inputs[2] as HTMLInputElement, "new-password-1");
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

describe("PasswordSection のパスワード変更（防御監査 AUT-FULL-09）", () => {
  beforeEach(() => {
    h.updateUser.mockReset();
    h.signOut.mockReset();
    h.signOut.mockResolvedValue({ error: null });
  });

  it("変更が成功したら他のセッションを失効させる", async () => {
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

  it("変更が失敗したら失効させず、エラー表示になる", async () => {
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

  it("失効に失敗しても変更の成功表示は出る", async () => {
    h.updateUser.mockResolvedValue({ error: null });
    h.signOut.mockResolvedValue({ error: { message: "network" } });
    const view = await renderAndFill();
    try {
      await view.submit();
      expect(h.signOut).toHaveBeenCalledTimes(1);
      expect(view.div.textContent).toContain("パスワードを変更しました。");
    } finally {
      await view.unmount();
    }
  });
});
