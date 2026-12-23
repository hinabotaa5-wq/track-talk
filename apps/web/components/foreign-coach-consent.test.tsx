import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, it } from "vitest";

import { ForeignCoachConsent } from "./foreign-coach-consent";
import { foreignCoachConsentBody, foreignCoachConsentVersion, foreignConsentRequired, isForeignCoach } from "@/lib/foreign-coach-consent";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";

// 海外コーチへの特定同意（本体 #1557、短縮は #1872）の表示。
describe("ForeignCoachConsent", () => {
  const base = { coachName: "Coach Example", kind: "standard" as const, checked: false, onChange: () => {} };

  afterEach(() => setActiveLocale("ja"));

  it("US のコーチ（スタンダード）では所在国・圧縮した項目・制度調査への導線を出し、記録保存の段落は出さない", () => {
    const html = renderToStaticMarkup(<ForeignCoachConsent {...base} countryCode="US" />);
    expect(html).toContain("Coach Exampleさんは米国に住んでいます。申込み内容（動画・種目・質問文・PBなど）をこのコーチへ渡します。");
    expect(html).toContain("米国の制度は");
    expect(html).toContain("個人情報保護委員会の調査");
    expect(html).toContain('href="/privacy?document=ja#article-7"');
    expect(html).toContain("プライバシーポリシー第7条");
    expect(html).not.toContain("提供の記録は最後の提供から3年間");
    expect(html).toContain("ppc.go.jp/enforcement/infoprovision/laws/offshore_report_america");
    expect(html).toContain("上記を確認し、このコーチへのデータ提供に同意します");
    expect(html).toContain('type="checkbox"');
    for (const absent of ["グループのテーマ", "レーススタイル", "レースタイム", "練習の目的", "体のコンディション", "Anthropic", "同等水準"]) {
      expect(html).not.toContain(absent);
    }
  });

  it("米国居住の方が米国のコーチに申し込むときも同意欄を出し、日本の運営者から渡すと書く（#2316 X-01）", () => {
    const us = renderToStaticMarkup(<ForeignCoachConsent {...base} countryCode="US" residenceCountry="US" />);
    expect(us).toContain("上記を確認し、このコーチへのデータ提供に同意します");
    expect(us).toContain("日本国外のコーチへのデータの提供について");
    expect(us).toContain("日本の運営者から日本国外に住むこのコーチへ渡します");
    expect(us).not.toContain("海外のコーチへのデータの提供について");
    const gb = renderToStaticMarkup(<ForeignCoachConsent {...base} countryCode="GB" residenceCountry="US" />);
    expect(gb).toContain("上記を確認し、このコーチへのデータ提供に同意します");
    expect(gb).toContain("同等水準");
    const jp = renderToStaticMarkup(<ForeignCoachConsent {...base} countryCode="US" residenceCountry="JP" />);
    expect(jp).toContain("海外のコーチへのデータの提供について");
    expect(jp).not.toContain("日本の運営者から");
  });

  it("foreignConsentRequired は居住国を問わず国外コーチなら true", () => {
    expect(foreignConsentRequired("US", "US")).toBe(true);
    expect(foreignConsentRequired("US", "JP")).toBe(false);
    expect(foreignConsentRequired("JP", "JP")).toBe(false);
    expect(foreignConsentRequired("JP", "US")).toBe(true);
    expect(foreignConsentRequired("US", "GB")).toBe(true);
    expect(foreignConsentRequired(null, "US")).toBe(true);
    expect(foreignConsentRequired(undefined, null)).toBe(false);
  });

  it("GB のコーチでは同等水準の文を出し、米国の導線は出さない", () => {
    const html = renderToStaticMarkup(<ForeignCoachConsent {...base} countryCode="GB" />);
    expect(html).toContain("英国");
    expect(html).toContain("Coach Exampleさんは英国に住んでいます。申込み内容（動画・種目・質問文・PBなど）をこのコーチへ渡します。英国は日本の個人情報保護法と同等水準の保護がある国として定められています。");
    expect(html).not.toContain("提供の記録は最後の提供から3年間");
    expect(html).not.toContain("ppc.go.jp");
  });

  it("プレミアムでも項目は圧縮表示になる", () => {
    const html = renderToStaticMarkup(<ForeignCoachConsent {...base} kind="premium" countryCode="GB" />);
    expect(html).toContain("申込み内容（動画・種目・質問文・PBなど）");
    for (const absent of ["練習の目的", "体のコンディション", "Anthropic"]) {
      expect(html).not.toContain(absent);
    }
  });

  it("英語表示でも同じ項目・同じ条件で表示される", () => {
    installEnglish(en);
    setActiveLocale("en");
    const html = renderToStaticMarkup(<ForeignCoachConsent {...base} countryCode="GB" />);
    expect(html).toContain("Coach Example lives in the United Kingdom.");
    expect(html).toContain("Your application details (video, event, question, personal best, etc.) will be shared with this coach.");
    expect(html).toContain("equivalent to Japan");
    expect(html).not.toContain("Anthropic");
    expect(html).not.toContain("body condition");
  });

  it("国内コーチ・未選択では表示しない", () => {
    expect(renderToStaticMarkup(<ForeignCoachConsent {...base} countryCode="JP" />)).toBe("");
    expect(renderToStaticMarkup(<ForeignCoachConsent {...base} countryCode={null} />)).toBe("");
    expect(renderToStaticMarkup(<ForeignCoachConsent {...base} countryCode={undefined} />)).toBe("");
  });

  it("パーソナル指導の提供項目は圧縮表示になる", () => {
    const html = renderToStaticMarkup(<ForeignCoachConsent {...base} kind="contract" countryCode="US" />);
    expect(html).toContain("申込み内容（種目・目標・メッセージ・動画など）");
  });

  it("同意 body は版と真偽を送り、海外判定は JP 以外", () => {
    expect(foreignCoachConsentVersion).toBe("foreign-coach-2026-12f");
    expect(foreignCoachConsentBody(true, true)).toEqual({
      foreign_coach_consent: true,
      foreign_coach_consent_version: "foreign-coach-2026-12f",
    });
    expect(foreignCoachConsentBody(false, true)).toEqual({});
    expect(isForeignCoach("US")).toBe(true);
    expect(isForeignCoach("JP")).toBe(false);
    expect(isForeignCoach(null)).toBe(false);
  });
});
