// @vitest-environment jsdom
import { afterEach, describe, expect, it } from "vitest";
import {
  isJapaneseOnlyPath,
  isEnglishPath,
  localeStartupScript,
  detectBrowserLocale,
  installEnglish,
  L,
  mainTabLabel,
  setActiveLocale,
  t,
} from "./i18n";
import { en } from "./i18n-en";

const realLanguage = Object.getOwnPropertyDescriptor(window.navigator, "language");
const realLanguages = Object.getOwnPropertyDescriptor(window.navigator, "languages");

afterEach(() => {
  setActiveLocale("ja");
  localStorage.clear();
  if (realLanguage) Object.defineProperty(window.navigator, "language", realLanguage);
  if (realLanguages) Object.defineProperty(window.navigator, "languages", realLanguages);
});

function setBrowserLanguage(language: unknown, languages?: unknown) {
  Object.defineProperty(window.navigator, "language", { value: language, configurable: true });
  if (languages !== undefined) {
    Object.defineProperty(window.navigator, "languages", { value: languages, configurable: true });
  }
}

describe("t", () => {
  it("ja は日本語を返す", () => {
    expect(t("ja", "nav.home")).toBe("フィード");
  });

  it("en は英語を返す", () => {
    expect(t("en", "nav.home")).toBe("Feed");
  });

  it("{name} を置き換える", () => {
    expect(t("ja", "coach.nextPayout", { month: 12, day: 25 })).toBe("次回12月25日");
    expect(t("en", "coach.nextPayout", { month: 12, day: 25 })).toBe("Next 12/25");
  });

  it("生まれた年の説明は、日英とも選択方法を言わず目的と変更不可だけを言う", () => {
    expect(t("ja", "profile.birthYearHint")).toBe(
      "年齢層の把握と、未成年の方への案内に使います。登録後は変更できません。",
    );
    expect(t("en", "profile.birthYearHint")).toBe(
      "We use it to understand our users' age groups and to show notices for minors. You cannot change it after saving.",
    );
  });

  it("足りない変数は {name} のまま残す", () => {
    expect(t("en", "coach.nextPayout", { month: 12 })).toContain("{day}");
  });
});

describe("detectBrowserLocale", () => {
  it("en で始まる値（en, en-US, en-GB 等）だけ英語", () => {
    for (const value of ["en", "en-US", "en-GB", "EN-us"]) {
      setBrowserLanguage(value, []);
      expect(detectBrowserLocale()).toBe("en");
    }
  });

  it("ja・その他の言語・取れないときは日本語", () => {
    for (const value of ["ja", "ja-JP", "fr-FR", "de", "", null, undefined]) {
      setBrowserLanguage(value, []);
      expect(detectBrowserLocale()).toBe("ja");
    }
  });

  it("ja/en 以外が先頭でも次の希望言語を見る（es-US, en-US は英語）", () => {
    setBrowserLanguage("es-US", ["es-US", "en-US"]);
    expect(detectBrowserLocale()).toBe("en");
    setBrowserLanguage("es-US", ["es-US", "ja-JP", "en-US"]);
    expect(detectBrowserLocale()).toBe("ja");
    setBrowserLanguage("ja-JP", ["ja-JP", "en-US"]);
    expect(detectBrowserLocale()).toBe("ja");
    setBrowserLanguage("es-US", ["es-US", "fr-FR"]);
    expect(detectBrowserLocale()).toBe("ja");
  });

  it("language が取れないときは languages[0] を見る", () => {
    setBrowserLanguage("", ["en-US"]);
    expect(detectBrowserLocale()).toBe("en");
    setBrowserLanguage(undefined, ["fr-FR"]);
    expect(detectBrowserLocale()).toBe("ja");
    setBrowserLanguage(undefined, []);
    expect(detectBrowserLocale()).toBe("ja");
  });
});

describe("mainTabLabel", () => {
  it("タブ名を言語で切り替える", () => {
    expect(mainTabLabel("home", "ja")).toBe("フィード");
    expect(mainTabLabel("home", "en")).toBe("Feed");
    expect(mainTabLabel("me", "en")).toBe("My Page");
  });
});

describe("ログイン画面の文言", () => {
  it("日英どちらも空白・キー名にならない", () => {
    expect(t("ja", "login.title")).toBe("ログイン");
    expect(t("en", "login.title")).toBe("Log in");
    expect(t("en", "login.submit")).toBe("Log in");
    expect(t("en", "login.forgot")).toBe("Forgot password");
  });
});



describe("英語の単複（英語化残件）", () => {
  it("1 のときだけ単数形にする", () => {
    installEnglish(en);
    setActiveLocale("en");
    expect(L("{people}人", { people: 1 })).toBe("1 person");
    expect(L("{people}人", { people: 2 })).toBe("2 people");
    expect(L("レビュー {review_count}件", { review_count: 1 })).toBe("1 review");
    expect(L("{days}日", { days: 1 })).toBe("1 day");
    expect(L("{days}日", { days: 30 })).toBe("30 days");
    expect(t("en", "notify.unread", { count: 1 })).toBe("1 unread notification");
    expect(t("en", "notify.unread", { count: 3 })).toBe("3 unread notifications");
  });
});

// 本体 #2423：管理画面はブラウザ言語によらず日本語。起動スクリプトも同じ判定にする。
describe("isJapaneseOnlyPath / localeStartupScript（#2423）", () => {
  afterEach(() => {
    window.history.replaceState(null, "", "/");
    document.documentElement.lang = "";
  });

  it("/admin・/admin/... だけを日本語固定の経路とみなす", () => {
    for (const path of ["/admin", "/admin/", "/admin/ops", "/Admin/ops"]) expect(isJapaneseOnlyPath(path)).toBe(true);
    for (const path of ["/", "/coach", "/me", "/administrator", "", null, undefined]) expect(isJapaneseOnlyPath(path)).toBe(false);
  });

  it("起動スクリプトは英語ブラウザでも /admin 配下なら lang を ja にし、/coach では en にする", () => {
    const language = Object.getOwnPropertyDescriptor(window.navigator, "language");
    Object.defineProperty(window.navigator, "language", { value: "en-US", configurable: true });
    try {
      window.history.replaceState(null, "", "/admin/ops");
      new Function(localeStartupScript)();
      expect(document.documentElement.lang).toBe("ja");
      window.history.replaceState(null, "", "/coach");
      new Function(localeStartupScript)();
      expect(document.documentElement.lang).toBe("en");
    } finally {
      if (language) Object.defineProperty(window.navigator, "language", language);
    }
  });
});

// 本体 #2421：/en 配下は英語版の URL。起動スクリプトも本文も英語に揃える。
describe("isEnglishPath / localeStartupScript（#2421）", () => {
  afterEach(() => {
    window.history.replaceState(null, "", "/");
    document.documentElement.lang = "";
  });

  it("/en・/en/... だけを英語版の経路とみなす", () => {
    for (const path of ["/en", "/en/", "/en/coaching", "/en/coach/requests/x"]) expect(isEnglishPath(path)).toBe(true);
    for (const path of ["/", "/coaching", "/english", "/enroll", "", null, undefined]) expect(isEnglishPath(path)).toBe(false);
  });

  it("起動スクリプトは日本語ブラウザでも /en 配下なら lang を en にし、/coaching では ja のまま", () => {
    const language = Object.getOwnPropertyDescriptor(window.navigator, "language");
    Object.defineProperty(window.navigator, "language", { value: "ja-JP", configurable: true });
    try {
      window.history.replaceState(null, "", "/en/coaching");
      new Function(localeStartupScript)();
      expect(document.documentElement.lang).toBe("en");
      window.history.replaceState(null, "", "/coaching");
      new Function(localeStartupScript)();
      expect(document.documentElement.lang).toBe("ja");
    } finally {
      if (language) Object.defineProperty(window.navigator, "language", language);
    }
  });
});
