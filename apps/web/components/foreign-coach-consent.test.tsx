import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, it } from "vitest";

import { ForeignCoachConsent } from "./foreign-coach-consent";
import { foreignCoachConsentBody, foreignCoachConsentVersion, isForeignCoach } from "@/lib/foreign-coach-consent";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";

// 海外コーチへの特定同意（本体 #1557、短縮は #1829）の表示。
describe("ForeignCoachConsent", () => {
  const base = { coachName: "Coach Example", kind: "standard" as const, checked: false, onChange: () => {} };

  afterEach(() => setActiveLocale("ja"));

  it("US のコーチ（スタンダード）では所在国・実項目・3年保存・制度調査への導線を出し、旧列挙と Anthropic の1文は出さない", () => {
    const html = renderToStaticMarkup(<ForeignCoachConsent {...base} countryCode="US" />);
    expect(html).toContain("Coach Exampleさんは米国に住んでいます。申込みにあたり、動画・種目・質問文・PB・目標タイム・風速・意識していること・動画の中でどの選手かを、このコーチへ渡します。");
    expect(html).toContain("提供の記録は最後の提供から3年間（退会後も）保存し、提供が行われなかった同意の記録は3年で削除します。");
    expect(html).toContain("ppc.go.jp/enforcement/infoprovision/laws/offshore_report_america");
    expect(html).toContain("上記を確認し、このコーチへのデータ提供に同意します");
    expect(html).toContain('type="checkbox"');
    for (const absent of ["グループのテーマ", "レーススタイル", "レースタイム", "練習の目的", "体のコンディション", "Anthropic", "同等水準"]) {
      expect(html).not.toContain(absent);
    }
  });

  it("GB のコーチでは同等水準の文を出し、米国の導線は出さない", () => {
    const html = renderToStaticMarkup(<ForeignCoachConsent {...base} countryCode="GB" />);
    expect(html).toContain("英国");
    expect(html).toContain("英国は、日本の個人情報保護法と同等水準の保護がある国として定められています。");
    expect(html).not.toContain("ppc.go.jp");
  });

  it("プレミアムでは項目列挙にグループのテーマと目的が加わる", () => {
    const html = renderToStaticMarkup(<ForeignCoachConsent {...base} kind="premium" countryCode="GB" />);
    expect(html).toContain("動画・種目・グループのテーマと意識・目的・PB・目標タイム・レースタイム・風速・動画の中でどの選手か");
    for (const absent of ["練習の目的", "体のコンディション", "Anthropic"]) {
      expect(html).not.toContain(absent);
    }
  });

  it("英語表示でも同じ項目・同じ条件で表示される", () => {
    installEnglish(en);
    setActiveLocale("en");
    const html = renderToStaticMarkup(<ForeignCoachConsent {...base} countryCode="GB" />);
    expect(html).toContain("Coach Example lives in the United Kingdom.");
    expect(html).toContain("your video, event, question, personal best, goal time, wind speed, what you are focusing on, and which athlete you are in the video");
    expect(html).toContain("equivalent to Japan");
    expect(html).not.toContain("Anthropic");
    expect(html).not.toContain("body condition");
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
    expect(foreignCoachConsentVersion).toBe("foreign-coach-2026-12d");
    expect(foreignCoachConsentBody(true, true)).toEqual({
      foreign_coach_consent: true,
      foreign_coach_consent_version: "foreign-coach-2026-12d",
    });
    expect(foreignCoachConsentBody(false, true)).toEqual({});
    expect(isForeignCoach("US")).toBe(true);
    expect(isForeignCoach("JP")).toBe(false);
    expect(isForeignCoach(null)).toBe(false);
  });
});
