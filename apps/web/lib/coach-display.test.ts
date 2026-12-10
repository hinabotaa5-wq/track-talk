import { afterEach, expect, it } from "vitest";
import { coachDisplayText, countryFlagEmoji } from "./coach-display";
import { setActiveLocale } from "./i18n";

afterEach(() => setActiveLocale("ja"));

// 項目12〜14の共通ルール: en+訳ありだけ訳文、項目単位フォールバック。
it("enでは訳文、jaでは原文、訳なし・空では原文", () => {
  setActiveLocale("en");
  expect(coachDisplayText("テストコーチ", "Test Coach")).toBe("Test Coach");
  expect(coachDisplayText("テストコーチ", null)).toBe("テストコーチ");
  expect(coachDisplayText("テストコーチ", "")).toBe("テストコーチ");
  expect(coachDisplayText("テストコーチ", undefined)).toBe("テストコーチ");
  setActiveLocale("ja");
  expect(coachDisplayText("テストコーチ", "Test Coach")).toBe("テストコーチ");
  expect(coachDisplayText(null, "Test Coach")).toBeNull();
  setActiveLocale("en");
  expect(coachDisplayText(null, "Test Coach")).toBe("Test Coach");
});

// 本体 #932 B3: 国コードから regional indicator で国旗を作る。不正値は空文字で、例外を投げない。
it("国コードから国旗の絵文字を作る", () => {
  expect(countryFlagEmoji("JP")).toBe("🇯🇵");
  expect(countryFlagEmoji("US")).toBe("🇺🇸");
  expect(countryFlagEmoji("KE")).toBe("🇰🇪");
  for (const bad of ["", "JPN", "J", "jp", "J1", " JP", null, undefined]) {
    expect(countryFlagEmoji(bad)).toBe("");
  }
});

// 本体 #1191: 記録ピルの表示モード。active_coach は記録の代わりに固定文言タグを返す（記録が空でも返す）。
it("coachRecordPillText: active_coach は記録があっても空でもタグ、他は従来の記録表示", async () => {
  const { coachRecordPillText } = await import("./coach-display");
  expect(coachRecordPillText({ best_record: "100m 10.76", best_record_display: "active_coach" })).toBe("現役コーチ");
  expect(coachRecordPillText({ best_record: "", best_record_display: "active_coach" })).toBe("現役コーチ");
  expect(coachRecordPillText({ best_record: null, best_record_display: "active_coach" })).toBe("現役コーチ");
  expect(coachRecordPillText({ best_record: "100m 10.76", best_record_display: "best_record" })).toBe("100m 10.76");
  expect(coachRecordPillText({ best_record: "100m 10.76" })).toBe("100m 10.76");
  expect(coachRecordPillText({ best_record: "", best_record_display: "best_record" })).toBe("");
  expect(coachRecordPillText({ best_record: null })).toBeNull();
});

it("coachRecordPillText: 英語表示ではタグが Active coach になり、記録は従来どおり訳文優先", async () => {
  const { coachRecordPillText } = await import("./coach-display");
  const { installEnglish } = await import("./i18n");
  const { en } = await import("./i18n-en");
  installEnglish(en);
  setActiveLocale("en");
  expect(coachRecordPillText({ best_record: "100m 10.76", best_record_display: "active_coach" })).toBe("Active coach");
  expect(coachRecordPillText({ best_record: "100m 10.76", best_record_en: "100m 10.76 EN" })).toBe("100m 10.76 EN");
});

// 本体 #1386: コーチ名の読み（表示側の対応表）。
it("coachKanaReading: ja では対応表の4名の読みを返す（T1）", async () => {
  const { coachKanaReading } = await import("./coach-display");
  setActiveLocale("ja");
  expect(coachKanaReading("松尾祐輝")).toBe("マツオ ユウキ");
  expect(coachKanaReading("Glenn Smith")).toBe("グレン・スミス");
  expect(coachKanaReading("Cravon Gillespie")).toBe("クレイボン・ギレスピー");
  expect(coachKanaReading("Elliot Jones")).toBe("エリオット・ジョーンズ");
});

it("coachKanaReading: 対応表に無い名前・null・undefined・空文字は null（T2）", async () => {
  const { coachKanaReading } = await import("./coach-display");
  setActiveLocale("ja");
  for (const name of ["テスト太郎", "glenn smith", "Glenn  Smith", "elliot jones", "Elliot  Jones", "", "   ", null, undefined]) {
    expect(coachKanaReading(name)).toBeNull();
  }
});

it("coachKanaReading: en では4名とも null（T3）", async () => {
  const { coachKanaReading } = await import("./coach-display");
  setActiveLocale("en");
  for (const name of ["松尾祐輝", "Glenn Smith", "Cravon Gillespie", "Elliot Jones"]) {
    expect(coachKanaReading(name)).toBeNull();
  }
});

it("coachKanaReading: 前後の空白は取り除いて一致させる（T4）", async () => {
  const { coachKanaReading } = await import("./coach-display");
  setActiveLocale("ja");
  expect(coachKanaReading("  松尾祐輝 ")).toBe("マツオ ユウキ");
  expect(coachKanaReading("\tGlenn Smith\n")).toBe("グレン・スミス");
  expect(coachKanaReading(" Elliot Jones  ")).toBe("エリオット・ジョーンズ");
});
