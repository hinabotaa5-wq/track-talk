import { afterEach, describe, expect, it } from "vitest";
import { athleteText, coachMenu, coachText, coachTexts, detectOriginalLang, eventListLabel, translationBlockNotices, translationNoticeText } from "./coaching-display";
import { installEnglish, setActiveLocale, translateStoredText } from "./i18n";
import { en } from "./i18n-en";
import type { PlanMenu } from "./types";

// 言語の異なるコーチとのやり取りの訳の出し方（本体 #916・#1912、テスト細目 B1〜B4 の判定部分）。
afterEach(() => setActiveLocale("ja"));

describe("athleteText（選手側の文）", () => {
  it("表示言語が en で英訳があれば、英訳を主に原文を併記する", () => {
    expect(athleteText("出だしで腰が落ちます", "My hips drop", null, { mine: false, locale: "en" })).toEqual({ text: "My hips drop", original: "出だしで腰が落ちます", originalLang: "ja", state: "ready" });
  });
  it("表示言語が ja、英訳が無い・空、自分の文なら原文だけ", () => {
    expect(athleteText("原文", "EN", null, { mine: false, locale: "ja" })).toEqual({ text: "原文", original: null, originalLang: undefined, state: "not_applicable" });
    expect(athleteText("原文", null, null, { mine: false, locale: "en" }).state).toBe("not_applicable");
    expect(athleteText("原文", "  ", null, { mine: false, locale: "en" }).original).toBeNull();
    expect(athleteText("原文", "EN", null, { mine: true, locale: "en" }).state).toBe("not_applicable");
  });
  it("locale を渡さなければ、いまの表示言語を使う", () => {
    setActiveLocale("en");
    expect(athleteText("原文", "EN", null, { mine: false }).text).toBe("EN");
  });
});

describe("coachText（コーチの文）", () => {
  it("表示言語が ja で和訳があれば、和訳を主に原文を併記する", () => {
    expect(coachText("Keep your hips high", "腰を高く保ちましょう", null, { mine: false, locale: "ja" })).toEqual({ text: "腰を高く保ちましょう", original: "Keep your hips high", originalLang: "en", state: "ready" });
  });
  it("表示言語が en、和訳が無い、自分の文なら原文だけ", () => {
    expect(coachText("Original", "訳", null, { mine: false, locale: "en" }).state).toBe("not_applicable");
    expect(coachText("Original", undefined, null, { mine: false, locale: "ja" }).original).toBeNull();
    expect(coachText("Original", "訳", null, { mine: true, locale: "ja" }).state).toBe("not_applicable");
  });
  it("直す点は要素ごとに判定し、数が合わない訳は使わない", () => {
    expect(coachTexts(["a", "b"], ["訳a", ""], null, { mine: false, locale: "ja" }).map((d) => d.text)).toEqual(["訳a", "b"]);
    expect(coachTexts(["a", "b"], ["訳a"], null, { mine: false, locale: "ja" }).map((d) => d.text)).toEqual(["a", "b"]);
  });
});

describe("coachMenu（コーチのメニュー）", () => {
  const menu: PlanMenu = { title: "Week 1", period: "12/1-12/7", days: [{ day: "Mon", content: "Strides x5" }, { day: "Wed", content: "Rest" }] };
  const ja: PlanMenu = { title: "1週目", period: "", days: [{ day: "月", content: "流し5本" }, { day: "水", content: "休み" }] };
  it("和訳を主に、構造（日ごとの並び）は原文どおりにし、原文のメニューを併記する。空の訳の項目は原文", () => {
    const shown = coachMenu(menu, ja, null, { mine: false, locale: "ja" });
    expect(shown.menu).toEqual({ title: "1週目", period: "12/1-12/7", days: [{ day: "月", content: "流し5本" }, { day: "水", content: "休み" }] });
    expect(shown.original).toBe(menu);
  });
  it("日の数が合わない・訳が無い・表示言語が en・自分のメニューなら原文だけ", () => {
    expect(coachMenu(menu, { ...ja, days: ja.days.slice(0, 1) }, null, { mine: false, locale: "ja" }).original).toBeNull();
    expect(coachMenu(menu, null, null, { mine: false, locale: "ja" }).original).toBeNull();
    expect(coachMenu(menu, ja, null, { mine: false, locale: "en" }).state).toBe("not_applicable");
    expect(coachMenu(menu, ja, null, { mine: true, locale: "ja" }).state).toBe("not_applicable");
  });
});

// 本体 #1567: 表示状態・自動翻訳ラベル・原文の言語判定。
describe("表示状態とラベル", () => {
  it("pending／failed では訳があっても原文を主に出し、状態を返す", () => {
    expect(coachText("Run strides", "訳", null, { mine: false, locale: "ja", state: "pending" })).toMatchObject({ text: "Run strides", original: null, state: "pending" });
    expect(coachText("Run strides", null, null, { mine: false, locale: "ja", state: "failed" }).state).toBe("failed");
    expect(coachText("Run strides", "訳", null, { mine: false, locale: "ja", state: "not_applicable" }).text).toBe("Run strides");
  });
  it("表示言語と訳の言語が合わない場合は原文主表示・対象外", () => {
    // 英語表示の保護者が日本語訳しか無い回答を見る場合。
    const shown = coachText("Run strides", "流しをしましょう", null, { mine: false, locale: "en", state: "not_applicable" });
    expect(shown.text).toBe("Run strides");
    expect(shown.state).toBe("not_applicable");
    expect(translationBlockNotices([shown.state], "en")).toEqual([]);
  });
  it("ラベル・準備中・失敗の文言は指定どおりで、ブロックごとに1回だけ", () => {
    expect(translationNoticeText("ready", "ja")).toBe("自動翻訳です。気になるときは原文も確認してください。");
    expect(translationNoticeText("ready", "en")).toBe("Machine-translated. Check the original if anything is unclear.");
    expect(translationNoticeText("pending", "ja")).toBe("翻訳を準備中です。表示中の文は原文です。");
    expect(translationNoticeText("pending", "en")).toBe("Translation is being prepared. The text shown is the original.");
    expect(translationNoticeText("failed", "ja")).toBe("この部分は自動翻訳できませんでした。");
    expect(translationNoticeText("failed", "en")).toBe("This part could not be machine-translated.");
    expect(translationNoticeText("not_applicable", "ja")).toBeNull();
    expect(translationBlockNotices(["ready", "ready", "pending", "failed", "not_applicable"], "ja")).toEqual([
      "自動翻訳です。気になるときは原文も確認してください。",
      "翻訳を準備中です。表示中の文は原文です。",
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
    const shown = coachMenu(menu, partial, null, { mine: false, locale: "ja", state: "failed" });
    expect(shown.menu.title).toBe("2週目");
    expect(shown.menu.days[0].day).toBe("Thu");
    expect(shown.menu.days[1].day).toBe("金");
    expect(shown.state).toBe("failed");
    expect(shown.original).toBe(menu);
  });
});

describe("改善点の部分成功", () => {
  it("集計が failed でも訳がある要素は表示する", () => {
    const shown = coachTexts(["Fix A", "Fix B"], ["訳A", ""], null, { mine: false, locale: "ja", state: "failed" });
    expect(shown.map((d) => [d.text, d.state])).toEqual([["訳A", "ready"], ["Fix B", "failed"]]);
  });
});

// 本体 #1912: 日本コーチ×英語ユーザーの逆向き。選手側の文は ja 表示で和訳、コーチの文は en 表示で英訳を主に出す。
describe("逆向き（コーチ ja × 選手側 en）", () => {
  it("選手側の文は表示言語 ja で和訳を主に原文を併記し、en 表示では英訳が無ければ原文だけ", () => {
    expect(athleteText("My hips drop", null, "腰が落ちます", { mine: false, locale: "ja", altState: "ready" }))
      .toEqual({ text: "腰が落ちます", original: "My hips drop", originalLang: "en", state: "ready" });
    expect(athleteText("My hips drop", null, "腰が落ちます", { mine: false, locale: "en", altState: "ready" }).state).toBe("not_applicable");
    expect(athleteText("My hips drop", null, "腰が落ちます", { mine: true, locale: "ja", altState: "ready" }).state).toBe("not_applicable");
    expect(athleteText("My hips drop", null, null, { mine: false, locale: "ja", altState: "pending" }).state).toBe("pending");
  });
  it("コーチの文は表示言語 en で英訳を主に原文を併記し、ja 表示では和訳が無ければ原文だけ", () => {
    expect(coachText("腰を高く保ちましょう", null, "Keep your hips high", { mine: false, locale: "en", altState: "ready" }))
      .toEqual({ text: "Keep your hips high", original: "腰を高く保ちましょう", originalLang: "ja", state: "ready" });
    expect(coachText("腰を高く保ちましょう", null, "Keep your hips high", { mine: false, locale: "ja", altState: "ready" }).state).toBe("not_applicable");
    expect(coachText("腰を高く保ちましょう", null, "Keep your hips high", { mine: true, locale: "en", altState: "ready" }).state).toBe("not_applicable");
    expect(coachText("腰を高く保ちましょう", null, null, { mine: false, locale: "en", altState: "failed" }).state).toBe("failed");
  });
  it("直す点の英訳は要素ごとに判定する", () => {
    expect(coachTexts(["直す点a", "直す点b"], null, ["Fix A", ""], { mine: false, locale: "en", altState: "failed" }).map((d) => [d.text, d.state]))
      .toEqual([["Fix A", "ready"], ["直す点b", "failed"]]);
  });
  it("メニューは en 表示で menu_en を主にし、原文を併記する", () => {
    const menu: PlanMenu = { title: "1週目", days: [{ day: "月", content: "流し5本" }] };
    const en: PlanMenu = { title: "Week 1", days: [{ day: "Mon", content: "Strides x5" }] };
    const shown = coachMenu(menu, null, en, { mine: false, locale: "en", state: "ready" });
    expect(shown.menu).toEqual(en);
    expect(shown.original).toBe(menu);
    expect(coachMenu(menu, null, en, { mine: false, locale: "ja", state: "ready" }).original).toBeNull();
    expect(coachMenu(menu, null, en, { mine: true, locale: "en", state: "ready" }).state).toBe("not_applicable");
  });
});

// 本体 #2096: 機械翻訳が無くても、保存済みの定型文は英語表示で辞書の英訳を出す。
describe("定型文の辞書フォールバック（#2096）", () => {
  it("グループ名・チップ文・固定見出しが英語表示で英訳になる", () => {
    installEnglish(en);
    for (const [ja, expected] of [
      ["後半", "Second half"],
      ["スタート", "Start"],
      ["トレーニング", "Training"],
      ["レース", "Race"],
      ["私だけが映っています", "I'm the only one in the video"],
      ["コーチなら明日から何をするか", "What I would do starting tomorrow if I were you"],
    ] as const) {
      expect(athleteText(ja, null, null, { mine: false, locale: "en" })).toEqual({ text: expected, original: null, state: "not_applicable" });
      expect(coachText(ja, null, null, { mine: false, locale: "en" }).text).toBe(expected);
    }
    // グループ名の番号付き（後半2）は番号を保つ。
    expect(athleteText("後半2", null, null, { mine: false, locale: "en" }).text).toBe("Second half2");
    // 生成中・失敗でも定型文は辞書で出して、翻訳ラベルを付けない。
    expect(athleteText("後半", null, null, { mine: false, locale: "en", state: "pending" })).toEqual({ text: "Second half", original: null, state: "not_applicable" });
  });
  it("日本語表示・自由文は従来どおり原文のまま、機械翻訳があればそちらを優先する", () => {
    installEnglish(en);
    expect(athleteText("後半", null, null, { mine: false, locale: "ja" }).text).toBe("後半");
    expect(translateStoredText("後半", "ja")).toBe("後半");
    expect(athleteText("3レーン、青いユニフォーム", null, null, { mine: false, locale: "en" }).text).toBe("3レーン、青いユニフォーム");
    expect(athleteText("後半", "Late race", null, { mine: false, locale: "en", state: "ready" }))
      .toEqual({ text: "Late race", original: "後半", originalLang: undefined, state: "ready" });
  });
});

// レーンF: 種目は1つなら英語で単数形、複数なら複数形。日本語は同じ形。
describe("eventListLabel（種目の単数・複数）", () => {
  it("英語は Event / Events、日本語はどちらも種目", () => {
    installEnglish(en);
    setActiveLocale("en");
    expect(eventListLabel(["100m"])).toBe("Event: 100m");
    expect(eventListLabel(["100m", "200m"])).toBe("Events: 100m, 200m");
    setActiveLocale("ja");
    expect(eventListLabel(["100m"])).toBe("種目: 100m");
    expect(eventListLabel(["100m", "200m"])).toBe("種目: 100m、200m");
  });
});
