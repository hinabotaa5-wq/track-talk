import { describe, expect, it } from "vitest";
import { isEmptyReviewDraft, parseReviewDraft, reviewRequestDraftMaxAgeMs, serializeReviewDraft, type ReviewRequestDraft } from "./review-request-draft";

// 本体 #1182：スタンダード申込フォームの下書き。
const draft: ReviewRequestDraft = { event: "200m", coachID: "c1", question: "後半に失速", subjectDescription: "3レーン、青いユニフォーム", athleteInfo: { pb: "11秒20" }, method: "card", videoName: "run.mp4" };

describe("review request draft", () => {
  it("round-trips and keeps only the fields of the form", () => {
    const raw = serializeReviewDraft(draft, 1000);
    expect(JSON.parse(raw)).toEqual({ saved_at: 1000, event: "200m", coach_id: "c1", question: "後半に失速", subject_description: "3レーン、青いユニフォーム", athlete_info: { pb: "11秒20" }, method: "card", video_name: "run.mp4" });
    expect(parseReviewDraft(raw, 2000)).toEqual(draft);
  });

  it("ignores expired, future, broken and mistyped drafts", () => {
    const raw = serializeReviewDraft(draft, 0);
    expect(parseReviewDraft(raw, reviewRequestDraftMaxAgeMs)).not.toBeNull();
    expect(parseReviewDraft(raw, reviewRequestDraftMaxAgeMs + 1)).toBeNull();
    expect(parseReviewDraft(serializeReviewDraft(draft, 5000), 1000)).toBeNull();
    for (const bad of [null, "", "{", "[]", "null", "1", JSON.stringify({ saved_at: "0", event: "100m" }), JSON.stringify({ saved_at: 0, event: "800m" })]) {
      expect(parseReviewDraft(bad, 10)).toBeNull();
    }
  });

  it("clamps values to the form limits and drops wrong types", () => {
    const raw = JSON.stringify({ saved_at: 0, event: "100m", coach_id: 5, question: "あ".repeat(1500), subject_description: "い".repeat(150), athlete_info: { pb: 1, focus_note: "x".repeat(400), extra: "y" }, method: "paypay", video_name: ["a"] });
    expect(parseReviewDraft(raw, 1)).toEqual({ event: "100m", coachID: "", question: "あ".repeat(1000), subjectDescription: "い".repeat(100), athleteInfo: { focus_note: "x".repeat(300) }, method: "card", videoName: null });
  });

  it("treats a draft without any typed input as empty", () => {
    expect(isEmptyReviewDraft({ event: "400m", coachID: "c1", question: "", subjectDescription: "", athleteInfo: {}, method: "card", videoName: null })).toBe(true);
    expect(isEmptyReviewDraft({ ...draft, question: "", subjectDescription: "", athleteInfo: {}, videoName: null })).toBe(true);
    expect(isEmptyReviewDraft({ ...draft, question: "", athleteInfo: {} })).toBe(false);
    expect(isEmptyReviewDraft(draft)).toBe(false);
  });
});
