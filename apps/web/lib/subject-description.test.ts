import { describe, expect, it } from "vitest";
import { inheritedSubjectDescription, meaningfulLength, subjectDescriptionError } from "./subject-description";
import { premiumConfirmRows } from "./premium-confirm";

// 本体 #1175：必須欄「動画の中でどの選手か」の検証（補足2：意味のある文字が1字以上）と、プレミアムの引き継ぎ（補足1）。
describe("subjectDescriptionError", () => {
  it.each(["", "   ", "！！！", " 、。・!?- ", "\u3000"])("未入力・空白・記号だけ（%j）は required", (value) => {
    expect(subjectDescriptionError(value)).toBe("required");
  });
  it.each(["私だけ", "真ん中", "3", "！3！", "3レーン、青いユニフォーム"])("文字か数字が1字でもあれば通る（%j）", (value) => {
    expect(subjectDescriptionError(value)).toBeNull();
  });
  it("連絡先らしき文字列は contact", () => {
    expect(subjectDescriptionError("instagram.com/abc")).toBe("contact");
  });
  it("数え方はサーバーの meaningfulRunes と同じ（文字と数字だけを数える）", () => {
    expect(meaningfulLength("3レーン、青！")).toBe(5);
  });
});

describe("inheritedSubjectDescription", () => {
  it("並び順で最後の入力済みの値を返し、無ければ空", () => {
    expect(inheritedSubjectDescription([])).toBe("");
    expect(inheritedSubjectDescription([{ subject_description: "" }, { subject_description: "  " }])).toBe("");
    expect(inheritedSubjectDescription([{ subject_description: "3レーン" }, { subject_description: "4レーン" }])).toBe("4レーン");
    expect(inheritedSubjectDescription([{ subject_description: "3レーン" }, { subject_description: "" }])).toBe("3レーン");
  });
});

describe("premiumConfirmRows", () => {
  // 本体 #2089：同名グループを区別できるよう、行ラベルにグループ番号を添える。
  it("動画ごとに「グループ{g} {テーマ名} 動画{n}」の行を出す", () => {
    const rows = premiumConfirmRows({
      priceYen: 8000, eventLabel: "100m", pb: "", goalTime: "",
      groups: [{ title: "レース全体", count: 1, subjects: ["3レーン"] }, { title: "練習", count: 2, subjects: ["画面の手前", " 私だけが映っています "] }],
    });
    const at = rows.findIndex((r) => r.label === "グループごとの動画");
    expect(rows.slice(at + 1, at + 4)).toEqual([
      { label: "グループ1 レース全体 動画1", value: "3レーン" },
      { label: "グループ2 練習 動画1", value: "画面の手前" },
      { label: "グループ2 練習 動画2", value: "私だけが映っています" },
    ]);
    expect(rows[at + 4].label).toBe("回答期限");
  });

  it("ファイル名があれば、動画ごとの行に添える（穴調査 13-9、本体 #2059）", () => {
    const rows = premiumConfirmRows({
      priceYen: 8000, eventLabel: "100m", pb: "", goalTime: "",
      groups: [{ title: "レース", count: 1, subjects: [" 3レーン "], fileNames: ["race-final.mp4"] }],
    });
    expect(rows.find((r) => r.label === "グループ1 レース 動画1")?.value).toBe("3レーン（ファイル：race-final.mp4）");
  });

  // 本体 #1201 T6：PB 行のラベルは「自己ベスト」（「PB（自己ベスト）」表記はやめた）。
  it("自己ベストの行は「自己ベスト」のラベルで、種目の直後に出す", () => {
    const rows = premiumConfirmRows({ priceYen: 8000, eventLabel: "100m", pb: " 11秒20 ", goalTime: "", groups: [{ title: "レース全体", count: 1, subjects: ["3レーン"] }] });
    const labels = rows.map((r) => r.label);
    expect(labels.slice(labels.indexOf("種目"), labels.indexOf("種目") + 2)).toEqual(["種目", "自己ベスト"]);
    expect(rows.find((r) => r.label === "自己ベスト")?.value).toBe("11秒20");
    expect(labels).not.toContain("PB（自己ベスト）");
  });
});
