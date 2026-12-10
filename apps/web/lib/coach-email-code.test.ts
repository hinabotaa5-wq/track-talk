import { describe, expect, it } from "vitest";
import { coachEmailGateState, isCoachEmailCode, normalizeCoachEmailCode } from "./coach-email-code";

// T25：コーチのログイン確認コード（本体 #1505）の判定。
describe("coachEmailGateState", () => {
  it("確認が要るときだけ、コードの入力画面を出す", () => {
    expect(coachEmailGateState({ pathname: "/", verificationRequired: true })).toBe("verify");
    expect(coachEmailGateState({ pathname: "/coach", verificationRequired: true })).toBe("verify");
    expect(coachEmailGateState({ pathname: "/me/security", verificationRequired: true })).toBe("verify");
    expect(coachEmailGateState({ pathname: "/coach", verificationRequired: false })).toBe("none");
  });

  it("プロフィールがまだ無い間は決めつけない", () => {
    expect(coachEmailGateState({ pathname: "/coach", verificationRequired: undefined })).toBe("none");
    expect(coachEmailGateState({ pathname: "/coach", verificationRequired: null })).toBe("none");
  });

  it("ログイン・登録・規約・お問い合わせの画面は止めない", () => {
    for (const pathname of ["/login", "/register", "/auth/callback", "/terms", "/privacy", "/contact", "/guidelines"]) {
      expect(coachEmailGateState({ pathname, verificationRequired: true })).toBe("none");
    }
  });
});

describe("normalizeCoachEmailCode", () => {
  it("全角・空白・ハイフンを整える", () => {
    expect(normalizeCoachEmailCode(" １２３-４５６ ")).toBe("123456");
    expect(isCoachEmailCode("１２３ ４５６")).toBe(true);
    expect(isCoachEmailCode("12345")).toBe(false);
    expect(isCoachEmailCode("1234567")).toBe(false);
    expect(isCoachEmailCode("12a456")).toBe(false);
  });
});
