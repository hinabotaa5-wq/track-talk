import { describe, expect, it } from "vitest";
import { formatUsdCents, usBillingAddressComplete } from "./us-tax-quote";
import { usTaxQuoteErrorMessage } from "./us-copy";
import { setActiveLocale } from "./i18n";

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

  it("販売停止州・未確定州では購入できないことが分かる文言になる", () => {
    setActiveLocale("ja");
    for (const code of ["sales_tax_state_suspended", "sales_tax_state_undetermined"]) {
      expect(usTaxQuoteErrorMessage(code)).toContain("購入できません");
    }
    expect(usTaxQuoteErrorMessage("sales_tax_rate_unavailable")).toContain("税額を計算できない");
  });
});
