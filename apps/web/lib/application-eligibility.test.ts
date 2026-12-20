import { expect, it } from "vitest";
import {
  applicationBlockMessage,
  applicationBlockReason,
  coachUnavailableMessage,
  pickCoachUnavailableReason,
} from "./application-eligibility";

// 本体 #2090：未成年×海外コーチと13歳未満は、保護者許可チェックの前に理由を出して止める。
it("未成年（の可能性がある人）×海外コーチは申込み不可、国内コーチは可", () => {
  const minor = { purchase_notice_required: true, under_13_not_allowed: false };
  expect(applicationBlockReason(minor, "GB")).toBe("minor_foreign_coach");
  expect(applicationBlockReason(minor, "US")).toBe("minor_foreign_coach");
  expect(applicationBlockReason(minor, "JP")).toBeNull();
  expect(applicationBlockReason(minor, undefined)).toBeNull();
  expect(applicationBlockMessage("minor_foreign_coach")).toContain("18歳以上であることが確認できる方のみ");
});

it("成人は海外コーチにも申し込める", () => {
  const adult = { purchase_notice_required: false, under_13_not_allowed: false };
  expect(applicationBlockReason(adult, "GB")).toBeNull();
  expect(applicationBlockReason(null, "GB")).toBeNull();
  expect(applicationBlockReason(undefined, "US")).toBeNull();
});

it("13歳未満は国内・海外を問わず不可で、理由は13歳未満を優先する", () => {
  const under13 = { purchase_notice_required: true, under_13_not_allowed: true };
  expect(applicationBlockReason(under13, "JP")).toBe("under_13");
  expect(applicationBlockReason(under13, "GB")).toBe("under_13");
  expect(applicationBlockReason(under13, undefined)).toBe("under_13");
  expect(applicationBlockMessage("under_13")).toBe("13歳未満の方は登録・申込みできません。");
});

// 本体 #2090：指定コーチが選べない理由を出し分ける（自己申込みを「受け付けていません」にしない）。
it("コーチ不可理由ごとに正しい文言を出す", () => {
  expect(coachUnavailableMessage("self", "premium")).toBe("ご自身のコーチアカウントには申し込めません");
  expect(coachUnavailableMessage("self", "standard")).toBe("ご自身のコーチアカウントには申し込めません");
  expect(coachUnavailableMessage("premium_not_offered", "premium")).toBe("このコーチはプレミアムプランを設定していません");
  expect(coachUnavailableMessage("standard_not_offered", "standard")).toBe("このコーチはスタンダードプランを設定していません");
  expect(coachUnavailableMessage("event_not_offered", "premium")).toBe("このコーチは選んだ種目を受け付けていません");
  expect(coachUnavailableMessage("not_accepting", "premium")).toBe("このコーチは現在、プレミアムを受け付けていません");
  expect(coachUnavailableMessage(null, "standard")).toBe("このコーチは現在、スタンダードを受け付けていません");
});

it("複数種目分の理由は自己申込み・プラン未設定を優先する", () => {
  expect(pickCoachUnavailableReason(["event_not_offered", "self", "not_accepting"])).toBe("self");
  expect(pickCoachUnavailableReason(["event_not_offered", "premium_not_offered"])).toBe("premium_not_offered");
  expect(pickCoachUnavailableReason(["event_not_offered", "not_accepting"])).toBe("not_accepting");
  expect(pickCoachUnavailableReason([null, undefined, ""])).toBeNull();
});
