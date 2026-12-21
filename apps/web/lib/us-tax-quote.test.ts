import { describe, expect, it } from "vitest";
import { formatUsdCents, usBillingAddressComplete, usQuoteDiscountKind } from "./us-tax-quote";
import { usTaxQuoteErrorMessage } from "./us-copy";
import { installEnglish, setActiveLocale } from "./i18n";
import { en } from "./i18n-en";

describe("us-tax-quote", () => {
  it("USD金額をセントから表示する", () => {
    expect(formatUsdCents(5000)).toBe("$50.00");
    expect(formatUsdCents(650)).toBe("$6.50");
    expect(formatUsdCents(0)).toBe("$0.00");
  });

  it("請求先住所は氏名・番地・市区町村・州・ZIPがそろって初めて完全になる", () => {
    const base = { name: "Test User", line1: "100 Main St", city: "City", state: "CA", zip: "90001" };
    expect(usBillingAddressComplete(base)).toBe(true);
    expect(usBillingAddressComplete({ ...base, zip: "90001-1234" })).toBe(true);
    expect(usBillingAddressComplete({ ...base, state: "" })).toBe(false);
    expect(usBillingAddressComplete({ ...base, zip: "9000" })).toBe(false);
    expect(usBillingAddressComplete({ ...base, name: " " })).toBe(false);
  });

  it("州別の販売停止時には購入できないことが分かる文言になる", () => {
    setActiveLocale("ja");
    for (const code of ["sales_tax_state_suspended", "sales_tax_state_undetermined", "sales_tax_registration_required", "state_sale_held"]) {
      expect(usTaxQuoteErrorMessage(code)).toContain("購入できません");
    }
    expect(usTaxQuoteErrorMessage("sales_tax_rate_unavailable")).toContain("税額を計算できない");
  });

  it("健康データ保護による停止と、売上税も含む停止を英語で区別する", () => {
    installEnglish(en);
    setActiveLocale("en");
    try {
      for (const code of ["sales_tax_registration_required", "state_sale_held"]) {
        expect(usTaxQuoteErrorMessage(code)).toContain("You cannot purchase");
      }
      expect(usTaxQuoteErrorMessage("health_data_state_suspended")).toBe(
        "Purchases in this state are paused while we address health data privacy requirements.",
      );
      expect(usTaxQuoteErrorMessage("sales_tax_state_suspended", [
        "sales_tax_state_suspended", "health_data_state_suspended",
      ])).toBe(
        "Purchases in this state are paused while we address sales tax and health data privacy requirements.",
      );
    } finally {
      setActiveLocale("ja");
    }
  });
});

// 本体 #2172：見積りの割引が紹介コード割引かクーポンかは coupon_id の有無で分かる。
describe("usQuoteDiscountKind", () => {
  it("coupon_id なしの割引は紹介コード割引、coupon_id ありはクーポン、割引なし・未確定はクーポン扱い", () => {
    expect(usQuoteDiscountKind({ coupon_cents: 1000 })).toBe("referral");
    expect(usQuoteDiscountKind({ coupon_cents: 1000, coupon_id: "c1" })).toBe("coupon");
    expect(usQuoteDiscountKind({ coupon_cents: 0 })).toBe("coupon");
    expect(usQuoteDiscountKind(null)).toBe("coupon");
  });
});
