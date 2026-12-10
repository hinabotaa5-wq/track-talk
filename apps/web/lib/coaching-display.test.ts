import { afterEach, describe, expect, it } from "vitest";
import { athleteText, coachMenu, coachText, coachTexts, detectOriginalLang, translationBlockNotices, translationNoticeText } from "./coaching-display";
import { setActiveLocale } from "./i18n";
import type { PlanMenu } from "./types";

// 海外コーチとのやり取りの訳の出し方（本体 #916、テスト細目 B1〜B4 の判定部分）。
afterEach(() => setActiveLocale("ja"));

describe("athleteText（選手側の文）", () => {
  it("表示言語が en で英訳があれば、英訳を主に原文を併記する", () => {
    expect(athleteText("出だしで腰が落ちます", "My hips drop", { mine: false, locale: "en" })).toEqual({ text: "My hips drop", original: "出だしで腰が落ちます", originalLang: "ja", state: "ready" });
  });
  it("表示言語が ja、英訳が無い・空、自分の文なら原文だけ", () => {
    expect(athleteText("原文", "EN", { mine: false, locale: "ja" })).toEqual({ text: "原文", original: null, originalLang: undefined, state: "not_applicable" });
    expect(athleteText("原文", null, { mine: false, locale: "en" }).state).toBe("not_applicable");
    expect(athleteText("原文", "  ", { mine: false, locale: "en" }).original).toBeNull();
    expect(athleteText("原文", "EN", { mine: true, locale: "en" }).state).toBe("not_applicable");
  });
  it("locale を渡さなければ、いまの表示言語を使う", () => {
    setActiveLocale("en");
    expect(athleteText("原文", "EN", { mine: false }).text).toBe("EN");
  });
});

describe("coachText（コーチの文）", () => {
  it("表示言語が ja で和訳があれば、和訳を主に原文を併記する", () => {
    expect(coachText("Keep your hips high", "腰を高く保ちましょう", { mine: false, locale: "ja" })).toEqual({ text: "腰を高く保ちましょう", original: "Keep your hips high", originalLang: "en", state: "ready" });
  });
  it("表示言語が en、和訳が無い、自分の文なら原文だけ", () => {
    expect(coachText("Original", "訳", { mine: false, locale: "en" }).state).toBe("not_applicable");
    expect(coachText("Original", undefined, { mine: false, locale: "ja" }).original).toBeNull();
    expect(coachText("Original", "訳", { mine: true, locale: "ja" }).state).toBe("not_applicable");
  });
  it("直す点は要素ごとに判定し、数が合わない訳は使わない", () => {
    expect(coachTexts(["a", "b"], ["訳a", ""], { mine: false, locale: "ja" }).map((d) => d.text)).toEqual(["訳a", "b"]);
    expect(coachTexts(["a", "b"], ["訳a"], { mine: false, locale: "ja" }).map((d) => d.text)).toEqual(["a", "b"]);
  });
});

describe("coachMenu（コーチのメニュー）", () => {
  const menu: PlanMenu = { title: "Week 1", period: "12/1-12/7", days: [{ day: "Mon", content: "Strides x5" }, { day: "Wed", content: "Rest" }] };
  const ja: PlanMenu = { title: "1週目", period: "", days: [{ day: "月", content: "流し5本" }, { day: "水", content: "休み" }] };
  it("和訳を主に、構造（日ごとの並び）は原文どおりにし、原文のメニューを併記する。空の訳の項目は原文", () => {
    const shown = coachMenu(menu, ja, { mine: false, locale: "ja" });
    expect(shown.menu).toEqual({ title: "1週目", period: "12/1-12/7", days: [{ day: "月", content: "流し5本" }, { day: "水", content: "休み" }] });
    expect(shown.original).toBe(menu);
  });
  it("日の数が合わない・訳が無い・表示言語が en・自分のメニューなら原文だけ", () => {
    expect(coachMenu(menu, { ...ja, days: ja.days.slice(0, 1) }, { mine: false, locale: "ja" }).original).toBeNull();
    expect(coachMenu(menu, null, { mine: false, locale: "ja" }).original).toBeNull();
    expect(coachMenu(menu, ja, { mine: false, locale: "en" }).state).toBe("not_applicable");
    expect(coachMenu(menu, ja, { mine: true, locale: "ja" }).state).toBe("not_applicable");
  });
});

// 本体 #1567: 表示状態・自動翻訳ラベル・原文の言語判定。
describe("表示状態とラベル", () => {
  it("pending／failed では訳があっても原文を主に出し、状態を返す", () => {
    expect(coachText("Run strides", "訳", { mine: false, locale: "ja", state: "pending" })).toMatchObject({ text: "Run strides", original: null, state: "pending" });
    expect(coachText("Run strides", null, { mine: false, locale: "ja", state: "failed" }).state).toBe("failed");
    expect(coachText("Run strides", "訳", { mine: false, locale: "ja", state: "not_applicable" }).text).toBe("Run strides");
  });
  it("表示言語と訳の言語が合わない場合は原文主表示・対象外", () => {
    // 英語表示の保護者が日本語訳しか無い回答を見る場合。
    const shown = coachText("Run strides", "流しをしましょう", { mine: false, locale: "en", state: "not_applicable" });
    expect(shown.text).toBe("Run strides");
    expect(shown.state).toBe("not_applicable");
    expect(translationBlockNotices([shown.state], "en")).toEqual([]);
  });
  it("ラベル・準備中・失敗の文言は指定どおりで、ブロックごとに1回だけ", () => {
    expect(translationNoticeText("ready", "ja")).toBe("自動翻訳です。気になるときは原文も確認してください。");
    expect(translationNoticeText("ready", "en")).toBe("Machine-translated. Check the original if anything is unclear.");
    expect(translationNoticeText("pending", "ja")).toBe("翻訳を準備中です。");
    expect(translationNoticeText("pending", "en")).toBe("Translation is being prepared.");
    expect(translationNoticeText("failed", "ja")).toBe("この部分は自動翻訳できませんでした。");
    expect(translationNoticeText("failed", "en")).toBe("This part could not be machine-translated.");
    expect(translationNoticeText("not_applicable", "ja")).toBeNull();
    expect(translationBlockNotices(["ready", "ready", "pending", "failed", "not_applicable"], "ja")).toEqual([
      "自動翻訳です。気になるときは原文も確認してください。",
      "翻訳を準備中です。",
      "この部分は自動翻訳できませんでした。",
    ]);
  });
  it("原文の言語判定はかな→ja、英字主体→en、判定不可は undefined", () => {
    expect(detectOriginalLang("流しを5本やりました")).toBe("ja");
    expect(detectOriginalLang("Do 5 strides")).toBe("en");
    expect(detectOriginalLang("100m 11.20")).toBeUndefined();
    expect(detectOriginalLang("接地")).toBeUndefined();
  });
  it("メニューは一部成功でも成功分を表示し、状態を返す", () => {
    const menu: PlanMenu = { title: "Week 2", days: [{ day: "Thu", content: "Tempo" }, { day: "Fri", content: "Rest" }] };
    const partial: PlanMenu = { title: "2週目", days: [{ day: "Thu", content: "テンポ走" }, { day: "金", content: "休み" }] };
    const shown = coachMenu(menu, partial, { mine: false, locale: "ja", state: "failed" });
    expect(shown.menu.title).toBe("2週目");
    expect(shown.menu.days[0].day).toBe("Thu");
    expect(shown.menu.days[1].day).toBe("金");
    expect(shown.state).toBe("failed");
    expect(shown.original).toBe(menu);
  });
});

describe("改善点の部分成功", () => {
  it("集計が failed でも訳がある要素は表示する", () => {
    const shown = coachTexts(["Fix A", "Fix B"], ["訳A", ""], { mine: false, locale: "ja", state: "failed" });
    expect(shown.map((d) => [d.text, d.state])).toEqual([["訳A", "ready"], ["Fix B", "failed"]]);
  });
});
