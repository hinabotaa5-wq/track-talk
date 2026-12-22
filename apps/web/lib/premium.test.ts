import { afterEach, expect, it } from "vitest";
import { defaultGroupTitle } from "./premium";
import { installEnglish, setActiveLocale } from "./i18n";
import { en } from "./i18n-en";

afterEach(() => setActiveLocale("ja"));

// 本番点検 12/22：英語表示で同じテーマを重ねると「Race1」のように詰まって見えた。
it("同じテーマ名が重なったときの番号は、英語表示だけ間を空ける", () => {
  setActiveLocale("ja");
  expect(defaultGroupTitle("race", ["レース"])).toBe("レース2");
  installEnglish(en);
  setActiveLocale("en");
  expect(defaultGroupTitle("race", ["Race"])).toBe("Race 2");
});
