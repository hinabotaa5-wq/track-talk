/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";

// サイトキーが無いとウィジェット自体が出ないので、モジュール読み込み前に立てる。
process.env.NEXT_PUBLIC_TURNSTILE_SITE_KEY = "test-site-key";

const renderOptions = vi.hoisted(() => ({ current: null as Record<string, unknown> | null }));

function stubNavigatorLanguage(language: string) {
  Object.defineProperty(window.navigator, "language", { value: language, configurable: true });
  Object.defineProperty(window.navigator, "languages", { value: [language], configurable: true });
}

async function renderCaptcha() {
  vi.resetModules();
  const { useCaptcha } = await import("./auth-captcha");
  function Harness() {
    const captcha = useCaptcha();
    return <>{captcha.widget}</>;
  }
  const container = document.createElement("div");
  document.body.appendChild(container);
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const root = createRoot(container);
  await act(async () => {
    root.render(<Harness />);
  });
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 0));
  });
  return { root, container };
}

afterEach(() => {
  document.body.innerHTML = "";
  delete (window as { turnstile?: unknown }).turnstile;
  renderOptions.current = null;
});

it("passes en to the Turnstile widget in an English browser", async () => {
  stubNavigatorLanguage("en-US");
  (window as { turnstile?: unknown }).turnstile = {
    render: (_el: HTMLElement, options: Record<string, unknown>) => {
      renderOptions.current = options;
      return "widget-1";
    },
    reset: vi.fn(),
    remove: vi.fn(),
  };
  const { root } = await renderCaptcha();
  expect(renderOptions.current?.language).toBe("en");
  // 狭い画面で文字が切れないよう、固定幅ではなくコンテナ幅に追随させる。
  expect(renderOptions.current?.size).toBe("flexible");
  await act(async () => root.unmount());
});

it("passes ja to the Turnstile widget in a Japanese browser", async () => {
  stubNavigatorLanguage("ja-JP");
  (window as { turnstile?: unknown }).turnstile = {
    render: (_el: HTMLElement, options: Record<string, unknown>) => {
      renderOptions.current = options;
      return "widget-1";
    },
    reset: vi.fn(),
    remove: vi.fn(),
  };
  const { root } = await renderCaptcha();
  expect(renderOptions.current?.language).toBe("ja");
  await act(async () => root.unmount());
});

it("shows a message and resets the widget when the verification expires", async () => {
  stubNavigatorLanguage("ja-JP");
  const reset = vi.fn();
  (window as { turnstile?: unknown }).turnstile = {
    render: (_el: HTMLElement, options: Record<string, unknown>) => {
      renderOptions.current = options;
      return "widget-1";
    },
    reset,
    remove: vi.fn(),
  };
  const { root, container } = await renderCaptcha();
  await act(async () => {
    (renderOptions.current?.["expired-callback"] as () => void)();
  });
  expect(container.textContent).toContain("有効期限が切れました");
  expect(container.textContent).toContain("確認が終わるまで送信できません");
  expect(reset).toHaveBeenCalledWith("widget-1");
  await act(async () => root.unmount());
});

it("shows a message and a retry button when the verification fails", async () => {
  stubNavigatorLanguage("ja-JP");
  const reset = vi.fn();
  (window as { turnstile?: unknown }).turnstile = {
    render: (_el: HTMLElement, options: Record<string, unknown>) => {
      renderOptions.current = options;
      return "widget-1";
    },
    reset,
    remove: vi.fn(),
  };
  const { root, container } = await renderCaptcha();
  await act(async () => {
    (renderOptions.current?.["error-callback"] as () => void)();
  });
  expect(container.textContent).toContain("確認」に失敗しました");
  const retry = Array.from(container.querySelectorAll("button")).find((b) => b.textContent === "もう一度確認する");
  expect(retry).toBeDefined();
  await act(async () => {
    retry!.click();
  });
  expect(reset).toHaveBeenCalledWith("widget-1");
  await act(async () => root.unmount());
});
