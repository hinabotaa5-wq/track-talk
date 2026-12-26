/** @vitest-environment jsdom */
import { createElement } from "react";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { documentConsentVersions } from "@/lib/document-consent";
import { overseasConsentVersion } from "@/lib/overseas-consent";
import { takePostOnboardingNext } from "@/lib/post-onboarding-next";

const router = vi.hoisted(() => ({ push: vi.fn(), replace: vi.fn() }));
const signUp = vi.hoisted(() => vi.fn());
const setSession = vi.hoisted(() => vi.fn());
const signupWithPassword = vi.hoisted(() => vi.fn());
const clearChallenge = vi.hoisted(() => vi.fn());
const checkPwnedPassword = vi.hoisted(() => vi.fn());
vi.mock("next/navigation", () => ({
  useRouter: () => router,
}));
vi.mock("@/lib/supabase", () => ({
  createClient: () => ({ auth: { signUp, setSession } }),
}));
vi.mock("@/lib/password-auth-api", async (original) => ({
  ...await original<typeof import("@/lib/password-auth-api")>(),
  prepareSignupChallenge: async () => ({ challenge: "test-challenge", clear: clearChallenge }),
  signupWithPassword,
}));
// HIBP の実通信をしない。既定は通過、必要なテストだけ漏洩ありにする。
vi.mock("@/lib/pwned-password", () => ({
  pwnedPasswordMessage: "このパスワードは漏洩情報に含まれているため使えません。別のパスワードを設定してください。",
  pwnedCheckUnavailableMessage: "パスワードの安全性を確認できませんでした。しばらくしてからもう一度試してください。",
  checkPwnedPassword,
}));

import RegisterPage from "./page";

async function renderPage(country: string | null = "JP") {
  const div = document.createElement("div");
  document.body.appendChild(div);
  let root: Root;
  await act(async () => {
    root = createRoot(div);
    root.render(createElement(RegisterPage));
  });
  if (country !== null) {
    await act(async () => {
      const select = div.querySelector("select")!;
      select.value = country;
      select.dispatchEvent(new Event("change", { bubbles: true }));
    });
  }
  return {
    div,
    async unmount() {
      await act(async () => {
        root.unmount();
      });
      div.remove();
    },
  };
}

function buttons(div: HTMLElement) {
  return Array.from(div.querySelectorAll("button"));
}

async function submitRegistration(div: HTMLElement) {
  await act(async () => {
    for (const [type, value] of [["email", "runner@example.com"], ["password", "password1234"]]) {
      const input = div.querySelector(`input[type="${type}"]`)!;
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, value);
      input.dispatchEvent(new Event("input", { bubbles: true }));
    }
    // 規約などと国外提供は別のチェック（#2316 1H-04）。両方入れる。
    for (const checkbox of Array.from(div.querySelectorAll<HTMLInputElement>('input[type="checkbox"]'))) {
      if (!checkbox.checked) checkbox.click();
    }
  });
  await act(async () => {
    div.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
  });
}

describe("RegisterPage", () => {
  afterEach(() => {
    history.replaceState(null, "", "/");
    localStorage.clear();
  });

  beforeEach(() => {
    checkPwnedPassword.mockResolvedValue("clean");
    signupWithPassword.mockReset();
    router.push.mockClear();
    router.replace.mockClear();
  });

  it("表示言語の選択は出さない（運営者決定 2026-11-13）", async () => {
    const view = await renderPage(null);
    try {
      expect(view.div.querySelectorAll("select")).toHaveLength(1);
      expect(view.div.querySelectorAll("select")[0].previousElementSibling?.textContent).toBe("居住国");
      expect(view.div.textContent).not.toContain("表示言語");
    } finally {
      await view.unmount();
    }
  });

  it("同意するまで登録・Google登録を押せない", async () => {
    const view = await renderPage();
    try {
      const checkbox = view.div.querySelector('input[type="checkbox"]');
      expect(checkbox).not.toBeNull();
      const links = Array.from(view.div.querySelectorAll("a")).map((a) => a.getAttribute("href"));
      expect(links).toContain("/terms?document=ja&from=register");
      expect(links).toContain("/guidelines?from=register");
      expect(links).toContain("/privacy?document=ja&from=register");
      // 国外提供同意の説明と第7条への参照リンクが登録画面にある。
      expect(links).toContain("/privacy?document=ja&from=register#article-7");

      const before = buttons(view.div);
      const submit = before.find((b) => b.textContent === "登録");
      const google = before.find((b) => b.textContent?.includes("Googleで登録"));
      expect(submit?.disabled).toBe(true);
      expect(google?.disabled).toBe(true);

      // 規約などのチェックだけでは押せない。国外提供のチェックも要る（#2316 1H-04）。
      const checks = Array.from(view.div.querySelectorAll<HTMLInputElement>('input[type="checkbox"]'));
      expect(checks).toHaveLength(2);
      await act(async () => {
        checks[0].click();
      });
      expect(buttons(view.div).find((b) => b.textContent === "登録")?.disabled).toBe(true);
      await act(async () => {
        checks[1].click();
      });

      const after = buttons(view.div);
      expect(after.find((b) => b.textContent === "登録")?.disabled).toBe(false);
      expect(after.find((b) => b.textContent?.includes("Googleで登録"))?.disabled).toBe(false);
    } finally {
      await view.unmount();
    }
  });

  it("無効な次の画面を登録画面のマウント時に保持しない", async () => {
    history.replaceState(null, "", `/register?next=${encodeURIComponent("https://example.com")}`);
    const view = await renderPage();
    try {
      expect(localStorage.getItem("post-onboarding-next:v1")).toBeNull();
    } finally {
      await view.unmount();
    }
  });

  it("確認メールを送ったら、同意の版を残したまま送信済みの画面へ移す。アドレスは URL に載せない", async () => {
    const next = "/coaching/new?coach=example&pay=ticket";
    history.replaceState(null, "", `/register?next=${encodeURIComponent(next)}`);
    signupWithPassword.mockResolvedValue({ status: "accepted" });
    const view = await renderPage();
    try {
      expect(JSON.parse(localStorage.getItem("post-onboarding-next:v1")!)).toMatchObject({ path: next });
      const setValue = (el: HTMLInputElement, value: string) => {
        Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(el, value);
        el.dispatchEvent(new Event("input", { bubbles: true }));
      };
      await act(async () => {
        setValue(view.div.querySelector('input[type="email"]') as HTMLInputElement, "runner@example.com");
        setValue(view.div.querySelector('input[type="password"]') as HTMLInputElement, "password1234");
        // 前のテストで付けたチェックは画面を離れても残るので、外れているときだけ付ける。
        // 規約などと国外提供は別のチェック（#2316 1H-04）。両方入れる。
        for (const checkbox of Array.from(view.div.querySelectorAll<HTMLInputElement>('input[type="checkbox"]'))) {
          if (!checkbox.checked) checkbox.click();
        }
      });
      await act(async () => {
        view.div.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
      });

      await vi.waitFor(() => expect(router.push).toHaveBeenCalled());
      expect(signupWithPassword).toHaveBeenCalledTimes(1);
      expect(signUp).not.toHaveBeenCalled();
      expect(signupWithPassword.mock.calls[0][0].country).toBe("JP");
      expect(signupWithPassword.mock.calls[0][0].data).toEqual({
        // 版は定数から導く（本体 #1977）。版上げで書き写しを直す必要はない。
        overseas_consent_version: overseasConsentVersion,
        locale: "en",
        document_consent_versions: documentConsentVersions,
      });
      expect(router.push).toHaveBeenCalledWith("/register/sent");
      expect(sessionStorage.getItem("tracktalk-signup-sent-email")).toBe("runner@example.com");
      expect(takePostOnboardingNext()).toBe(next);
    } finally {
      await view.unmount();
    }
  });

  it.each([
    { result: { status: "accepted", access_token: "test-access", refresh_token: "test-refresh" }, session: true },
    // 既存アドレスでも API の応答は新規と同じ形で、画面も分けずに送信済みの画面へ進める。
    { result: { status: "accepted" }, session: false },
  ])("登録 API の結果に応じてセッション保存または送信済みの画面へ進める", async ({ result, session }) => {
    signupWithPassword.mockResolvedValue(result);
    setSession.mockReset().mockResolvedValue({ error: null });
    const view = await renderPage();
    try {
      await submitRegistration(view.div);
      await vi.waitFor(() => expect(signupWithPassword).toHaveBeenCalledTimes(1));
      expect(view.div.textContent).not.toContain("すでに登録されています");
      if (!session) {
        expect(setSession).not.toHaveBeenCalled();
        await vi.waitFor(() => expect(router.push).toHaveBeenCalledWith("/register/sent"));
      } else {
        expect(setSession).toHaveBeenCalledWith({ access_token: "test-access", refresh_token: "test-refresh" });
        expect(router.replace).toHaveBeenCalledWith("/me/profile?onboarding=1");
      }
      if (session) expect(router.push).not.toHaveBeenCalled();
      expect(signUp).not.toHaveBeenCalled();
    } finally {
      await view.unmount();
    }
  });

  it("API が漏洩済みと判定したら既存の案内を表示する", async () => {
    const { ApiRequestError } = await import("@/lib/api");
    signupWithPassword.mockRejectedValue(new ApiRequestError(422, { error: { code: "password_pwned", message: "unused" } }));
    const view = await renderPage();
    try {
      await submitRegistration(view.div);
      await vi.waitFor(() => expect(view.div.textContent).toContain("漏洩情報に含まれている"));
      expect(router.push).not.toHaveBeenCalled();
      expect(signUp).not.toHaveBeenCalled();
    } finally {
      await view.unmount();
    }
  });

  it("漏洩済みパスワードでは登録せず案内を出す", async () => {
    checkPwnedPassword.mockResolvedValue("pwned");
    const view = await renderPage();
    try {
      const setValue = (el: HTMLInputElement, value: string) => {
        Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(el, value);
        el.dispatchEvent(new Event("input", { bubbles: true }));
      };
      await act(async () => {
        setValue(view.div.querySelector('input[type="email"]') as HTMLInputElement, "leaked@example.com");
        setValue(view.div.querySelector('input[type="password"]') as HTMLInputElement, "password");
        // 規約などと国外提供は別のチェック（#2316 1H-04）。両方入れる。
        for (const checkbox of Array.from(view.div.querySelectorAll<HTMLInputElement>('input[type="checkbox"]'))) {
          if (!checkbox.checked) checkbox.click();
        }
      });
      await act(async () => {
        view.div.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
      });

      await vi.waitFor(() => expect(view.div.textContent).toContain("漏洩情報"));
      expect(signupWithPassword).not.toHaveBeenCalled();
      expect(signUp).not.toHaveBeenCalled();
      expect(router.push).not.toHaveBeenCalled();
    } finally {
      await view.unmount();
    }
  });
});

// フィールドエラーの表示（本体 #870）。同意チェック・captcha の条件と送信処理は変えない。
describe("RegisterPage のフィールドエラー表示", () => {
  beforeEach(() => {
    // 上の describe の beforeEach はここには効かない。漏洩テストの true が残らないよう戻す。
    checkPwnedPassword.mockResolvedValue("clean");
    signupWithPassword.mockReset();
  });
  function setValue(div: HTMLElement, type: string, value: string) {
    const el = div.querySelector(`input[type="${type}"]`) as HTMLInputElement;
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  }

  function fieldError(div: HTMLElement, text: string) {
    return Array.from(div.querySelectorAll("p")).find((p) => p.textContent === text);
  }

  it("不正なメール形式で送信すると「メールアドレスを確認してください」が表示される", async () => {
    const view = await renderPage();
    try {
      await act(async () => {
        setValue(view.div, "email", "not-an-email");
        setValue(view.div, "password", "password1234");
        // 規約などと国外提供は別のチェック（#2316 1H-04）。両方入れる。
        for (const checkbox of Array.from(view.div.querySelectorAll<HTMLInputElement>('input[type="checkbox"]'))) {
          if (!checkbox.checked) checkbox.click();
        }
      });
      await act(async () => {
        view.div.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
      });

      await vi.waitFor(() => expect(fieldError(view.div, "メールアドレスを確認してください")).not.toBeUndefined());
      const error = fieldError(view.div, "メールアドレスを確認してください")!;
      expect(error.className).toContain("text-sm");
      expect(error.className).toContain("text-red-400");
      expect(signupWithPassword).not.toHaveBeenCalled();
      expect(signUp).not.toHaveBeenCalled();
    } finally {
      await view.unmount();
    }
  });

  it("パスワード8文字未満で送信すると「8文字以上にしてください」が表示される", async () => {
    const view = await renderPage();
    try {
      await act(async () => {
        setValue(view.div, "email", "runner@example.com");
        setValue(view.div, "password", "short12");
        // 規約などと国外提供は別のチェック（#2316 1H-04）。両方入れる。
        for (const checkbox of Array.from(view.div.querySelectorAll<HTMLInputElement>('input[type="checkbox"]'))) {
          if (!checkbox.checked) checkbox.click();
        }
      });
      await act(async () => {
        view.div.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
      });

      await vi.waitFor(() => expect(fieldError(view.div, "8文字以上にしてください")).not.toBeUndefined());
      expect(signupWithPassword).not.toHaveBeenCalled();
      expect(signUp).not.toHaveBeenCalled();
    } finally {
      await view.unmount();
    }
  });

  it("正常な入力ではフィールドエラーが表示されず送信に進む", async () => {
    signupWithPassword.mockResolvedValue({ status: "accepted" });
    const view = await renderPage();
    try {
      await act(async () => {
        setValue(view.div, "email", "runner@example.com");
        setValue(view.div, "password", "password1234");
        // 規約などと国外提供は別のチェック（#2316 1H-04）。両方入れる。
        for (const checkbox of Array.from(view.div.querySelectorAll<HTMLInputElement>('input[type="checkbox"]'))) {
          if (!checkbox.checked) checkbox.click();
        }
      });
      await act(async () => {
        view.div.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
      });

      await vi.waitFor(() => expect(signupWithPassword).toHaveBeenCalled());
      expect(view.div.textContent).not.toContain("メールアドレスを確認してください");
      expect(view.div.textContent).not.toContain("パスワードを入力してください");
      expect(view.div.textContent).not.toContain("8文字以上にしてください");
    } finally {
      await view.unmount();
    }
  });
});
