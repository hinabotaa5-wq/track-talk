// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { L, loadEnglish, setActiveLocale } from "@/lib/i18n";
import { LocaleProvider, useLocale } from "./locale-provider";

// 表示言語の決め方（運営者決定 2026-11-13）：ブラウザ言語の自動判定だけ。
// 端末保存・プロフィール locale・過去の手動選択は使わない（残っていても無視する）。

let pathname = "/";
vi.mock("next/navigation", () => ({ usePathname: () => pathname }));

function Probe() {
  const locale = useLocale();
  return <p data-testid="probe">{`${locale}:${L("フィード")}`}</p>;
}

function setBrowserLanguage(language: unknown, languages: readonly string[] = []) {
  Object.defineProperty(window.navigator, "language", { value: language, configurable: true });
  Object.defineProperty(window.navigator, "languages", { value: languages, configurable: true });
}

async function switchBrowserLanguage(language: string) {
  await act(async () => {
    setBrowserLanguage(language);
    window.dispatchEvent(new Event("languagechange"));
    await loadEnglish();
    await new Promise((resolve) => setTimeout(resolve, 0));
  });
}

let root: Root;
let container: HTMLDivElement;
const realLanguage = Object.getOwnPropertyDescriptor(window.navigator, "language");
const realLanguages = Object.getOwnPropertyDescriptor(window.navigator, "languages");
const probe = () => container.querySelector("[data-testid=probe]")?.textContent;

async function render(children: React.ReactNode) {
  await act(async () => root.render(<LocaleProvider>{children}</LocaleProvider>));
  // 英語の辞書は後から読み込むので、読み終わるまで待つ。
  await act(async () => {
    await loadEnglish();
    await new Promise((resolve) => setTimeout(resolve, 0));
  });
}

beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  localStorage.clear();
  setBrowserLanguage("ja-JP");
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  localStorage.clear();
  if (realLanguage) Object.defineProperty(window.navigator, "language", realLanguage);
  if (realLanguages) Object.defineProperty(window.navigator, "languages", realLanguages);
  setActiveLocale("ja");
  document.documentElement.lang = "";
  pathname = "/";
});

describe("LocaleProvider（ブラウザ言語の自動判定）", () => {
  it("日本語ブラウザは日本語で出す", async () => {
    await render(<Probe />);
    expect(probe()).toBe("ja:フィード");
    expect(document.documentElement.lang).toBe("ja");
  });

  it("#2421：/en 配下は日本語ブラウザでも英語で出し、html の lang も en にする", async () => {
    for (const path of ["/en", "/en/coaching", "/en/coach/requests/abc"]) {
      pathname = path;
      await render(<Probe />);
      expect(probe()).toBe("en:Feed");
      expect(document.documentElement.lang).toBe("en");
    }
  });

  it("#2421：/en で始まっても別の経路（/english 等）や /coaching は従来どおりブラウザ言語で決める", async () => {
    for (const path of ["/coaching", "/english", "/enroll"]) {
      pathname = path;
      await render(<Probe />);
      expect(probe()).toBe("ja:フィード");
      expect(document.documentElement.lang).toBe("ja");
    }
  });

  it("en-US ブラウザはプロンプトなしで最初から英語で出す", async () => {
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);
    try {
      setBrowserLanguage("en-US");
      await render(<Probe />);
      expect(probe()).toBe("en:Feed");
      expect(document.documentElement.lang).toBe("en");
      expect(fetchMock).not.toHaveBeenCalledWith("/geo-country", expect.anything());
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("#2423：管理画面（/admin 配下）は英語ブラウザでも日本語で出し、html の lang も ja にする", async () => {
    setBrowserLanguage("en-US");
    for (const path of ["/admin", "/admin/coaching/health-review", "/admin/tax-calendar"]) {
      pathname = path;
      document.title = "アプリ管理｜TrackTalk";
      await render(<Probe />);
      expect(document.title).toBe("アプリ管理｜TrackTalk");
      expect(probe()).toBe("ja:フィード");
      expect(document.documentElement.lang).toBe("ja");
    }
  });

  it("#2423：コーチ画面・マイページ・/administrator のような別の経路は従来どおり英語ブラウザで英語", async () => {
    setBrowserLanguage("en-US");
    for (const path of ["/coach", "/coach/history", "/me", "/administrator"]) {
      pathname = path;
      await render(<Probe />);
      expect(probe()).toBe("en:Feed");
      expect(document.documentElement.lang).toBe("en");
    }
  });

  it("en-GB など en で始まる値も英語、その他（fr-FR 等）は日本語", async () => {
    setBrowserLanguage("en-GB");
    await render(<Probe />);
    expect(probe()).toBe("en:Feed");

    await switchBrowserLanguage("fr-FR");
    await render(<Probe />);
    expect(probe()).toBe("ja:フィード");
  });

  it("端末に旧来の保存があっても無視する", async () => {
    localStorage.setItem("tracktalk-locale", "en");
    localStorage.setItem("tracktalk:locale-prompted", "1");
    localStorage.setItem("tracktalk:locale-explicit", "1");
    await render(<Probe />);
    expect(probe()).toBe("ja:フィード");
  });

  it("ブラウザ言語を変えれば次回表示から追従する", async () => {
    await render(<Probe />);
    expect(probe()).toBe("ja:フィード");
    await switchBrowserLanguage("en-US");
    await render(<Probe />);
    expect(probe()).toBe("en:Feed");
  });
});
