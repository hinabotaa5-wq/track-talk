import { describe, expect, it } from "vitest";
import { localeFromAcceptLanguage } from "./server-legal-locale";

describe("localeFromAcceptLanguage", () => {
  it("en で始まる希望言語だけ英語、それ以外は日本語", () => {
    expect(localeFromAcceptLanguage("en-US,en;q=0.9")).toBe("en");
    expect(localeFromAcceptLanguage("ja,en-US;q=0.8")).toBe("ja");
    expect(localeFromAcceptLanguage("es-US,ja;q=0.5")).toBe("ja");
    expect(localeFromAcceptLanguage("es-US,en;q=0.5")).toBe("en");
    expect(localeFromAcceptLanguage(null)).toBe("ja");
    expect(localeFromAcceptLanguage("")).toBe("ja");
  });
});

import { shouldShowJapaneseLegalGuidance } from "./server-legal-locale";

describe("shouldShowJapaneseLegalGuidance", () => {
  it("英語の希望言語で日本語文書に来たら案内へ、明示選択と日本語は本文へ", () => {
    expect(shouldShowJapaneseLegalGuidance("/terms", null, "en-US")).toBe(true);
    expect(shouldShowJapaneseLegalGuidance("/privacy", null, "en")).toBe(true);
    expect(shouldShowJapaneseLegalGuidance("/legal/commerce", null, "en-GB")).toBe(true);
    expect(shouldShowJapaneseLegalGuidance("/terms", "ja", "en-US")).toBe(false);
    expect(shouldShowJapaneseLegalGuidance("/terms", null, "ja-JP")).toBe(false);
    expect(shouldShowJapaneseLegalGuidance("/legal/us-terms", null, "en-US")).toBe(false);
    expect(shouldShowJapaneseLegalGuidance("/terms", null, null)).toBe(false);
  });

  it("/legal/platform は本文が404の間は英語案内へ回さない（死にリンク防止）", () => {
    expect(shouldShowJapaneseLegalGuidance("/legal/platform", null, "en-US", false)).toBe(false);
    expect(shouldShowJapaneseLegalGuidance("/legal/platform", null, "en-US", true)).toBe(true);
    expect(shouldShowJapaneseLegalGuidance("/legal/platform", "ja", "en-US", true)).toBe(false);
  });
});
