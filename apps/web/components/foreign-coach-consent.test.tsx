import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { ForeignCoachConsent } from "./foreign-coach-consent";
import { foreignCoachConsentBody, foreignCoachConsentVersion, isForeignCoach } from "@/lib/foreign-coach-consent";

// 海外コーチへの特定同意（本体 #1557）の表示。T19〜T21 に対応する。
describe("ForeignCoachConsent", () => {
  const base = { coachName: "Coach Example", kind: "standard" as const, checked: false, onChange: () => {} };

  it("US のコーチでは所在国・項目・Anthropic 経由・3年保存・制度調査への導線を出す", () => {
    const html = renderToStaticMarkup(<ForeignCoachConsent {...base} countryCode="US" />);
    expect(html).toContain("Coach Example");
    expect(html).toContain("米国");
    expect(html).toContain("体のコンディション");
    expect(html).toContain("Anthropic");
    expect(html).toContain("3年間保存");
    expect(html).toContain("退会したあとも");
    expect(html).toContain("提供が行われなかった同意の記録は、同意から3年で削除します");
    expect(html).toContain("ppc.go.jp/enforcement/infoprovision/laws/offshore_report_america");
    expect(html).toContain('type="checkbox"');
  });

  it("GB のコーチでは同等水準の文を出し、米国の導線は出さない", () => {
    const html = renderToStaticMarkup(<ForeignCoachConsent {...base} countryCode="GB" />);
    expect(html).toContain("英国");
    expect(html).toContain("同等水準");
    expect(html).not.toContain("ppc.go.jp");
  });

  it("国内コーチ・未選択では表示しない", () => {
    expect(renderToStaticMarkup(<ForeignCoachConsent {...base} countryCode="JP" />)).toBe("");
    expect(renderToStaticMarkup(<ForeignCoachConsent {...base} countryCode={null} />)).toBe("");
    expect(renderToStaticMarkup(<ForeignCoachConsent {...base} countryCode={undefined} />)).toBe("");
  });

  it("パーソナル指導の提供項目は種目から始まり、選手の識別名を含まない", () => {
    const html = renderToStaticMarkup(<ForeignCoachConsent {...base} kind="contract" countryCode="US" />);
    expect(html).toContain("種目、目標、いまの記録、申込みのメッセージ、18歳未満かどうか、やりとりの文章と動画、大会名・日程・会場などの申込み項目");
  });

  it("同意 body は版と真偽を送り、海外判定は JP 以外", () => {
    expect(foreignCoachConsentVersion).toBe("foreign-coach-2026-12c");
    expect(foreignCoachConsentBody(true, true)).toEqual({
      foreign_coach_consent: true,
      foreign_coach_consent_version: "foreign-coach-2026-12c",
    });
    expect(foreignCoachConsentBody(false, true)).toEqual({});
    expect(isForeignCoach("US")).toBe(true);
    expect(isForeignCoach("JP")).toBe(false);
    expect(isForeignCoach(null)).toBe(false);
  });
});
