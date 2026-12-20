/** @vitest-environment jsdom */
import { beforeEach, describe, expect, it } from "vitest";
import {
  clearCoachAnswerDraft,
  coachAnswerDraftKey,
  loadCoachAnswerDraft,
  saveCoachAnswerDraft,
  type PremiumAnswerDraft,
  type StandardAnswerDraft,
} from "./coach-answer-draft";

const standard: StandardAnswerDraft = {
  good: "良い点",
  fix1: "改善点",
  drill: "",
  hitokoto: "",
  offerBodies: [],
  photos: [{ id: "p1", url: "https://example.test/p1.jpg", group_position: null, expired: false }],
};

beforeEach(() => {
  localStorage.clear();
});

describe("coach answer draft", () => {
  it("保存して復元でき、破棄すると残らない", () => {
    saveCoachAnswerDraft("r1", "standard", standard, 1000);
    expect(loadCoachAnswerDraft<StandardAnswerDraft>("r1", "standard", 2000)).toEqual(standard);
    clearCoachAnswerDraft("r1", "standard");
    expect(loadCoachAnswerDraft("r1", "standard", 2000)).toBeNull();
    expect(localStorage.getItem(coachAnswerDraftKey("r1", "standard"))).toBeNull();
  });

  it("7日を過ぎた下書きは復元せず消す", () => {
    saveCoachAnswerDraft("r1", "standard", standard, 0);
    const after7days = 7 * 24 * 60 * 60 * 1000 + 1;
    expect(loadCoachAnswerDraft("r1", "standard", after7days)).toBeNull();
    expect(localStorage.getItem(coachAnswerDraftKey("r1", "standard"))).toBeNull();
  });

  it("48時間を過ぎた注釈写真の参照は落とし、本文は残す（未添付写真の掃除と揃える）", () => {
    saveCoachAnswerDraft("r1", "standard", standard, 0);
    const after48h = 48 * 60 * 60 * 1000 + 1;
    const loaded = loadCoachAnswerDraft<StandardAnswerDraft>("r1", "standard", after48h);
    expect(loaded?.good).toBe("良い点");
    expect(loaded?.photos).toEqual([]);
  });

  it("本文だけ編集しても写真の保存時刻は延びない", () => {
    saveCoachAnswerDraft("r1", "standard", standard, 0);
    saveCoachAnswerDraft("r1", "standard", { ...standard, good: "書き直し" }, 47 * 60 * 60 * 1000);
    const loaded = loadCoachAnswerDraft<StandardAnswerDraft>("r1", "standard", 48 * 60 * 60 * 1000 + 1);
    expect(loaded?.good).toBe("書き直し");
    expect(loaded?.photos).toEqual([]);
  });

  it("プレミアムはグループごとに保存し、種類が違う下書きは読まない", () => {
    const premium: PremiumAnswerDraft = {
      sections: { 1: "レース" },
      summary: "まとめ",
      photos: { 1: [{ id: "p2", url: null, group_position: 1, expired: false }] },
    };
    saveCoachAnswerDraft("r1", "premium", premium, 1000);
    expect(loadCoachAnswerDraft<PremiumAnswerDraft>("r1", "premium", 2000)).toEqual(premium);
    expect(loadCoachAnswerDraft("r1", "standard", 2000)).toBeNull();
    clearCoachAnswerDraft("r1");
    expect(loadCoachAnswerDraft("r1", "premium", 2000)).toBeNull();
  });

  it("壊れた保存値は復元しない", () => {
    localStorage.setItem(coachAnswerDraftKey("r1", "standard"), "{broken");
    expect(loadCoachAnswerDraft("r1", "standard")).toBeNull();
    expect(localStorage.getItem(coachAnswerDraftKey("r1", "standard"))).toBeNull();
  });
});
