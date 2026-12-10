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
    expect(html).toContain("ppc.go.jp/enforcement/infoprovision/laws/offshore_report_america");
    expect(html).toContain('type="checkbox"');
    expect(html).not.toContain("ニックネーム");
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

  it("パーソナル指導ではニックネームを項目に含める", () => {
    const html = renderToStaticMarkup(<ForeignCoachConsent {...base} kind="contract" countryCode="US" />);
    expect(html).toContain("ニックネーム");
  });

  it("同意 body は版と真偽を送り、海外判定は JP 以外", () => {
    expect(foreignCoachConsentVersion).toBe("foreign-coach-2026-12");
    expect(foreignCoachConsentBody(true, true)).toEqual({
      foreign_coach_consent: true,
      foreign_coach_consent_version: "foreign-coach-2026-12",
    });
    expect(foreignCoachConsentBody(false, true)).toEqual({});
    expect(isForeignCoach("US")).toBe(true);
    expect(isForeignCoach("JP")).toBe(false);
    expect(isForeignCoach(null)).toBe(false);
  });
});
