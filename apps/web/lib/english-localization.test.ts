// @vitest-environment jsdom
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { afterEach, beforeAll, describe, expect, it } from "vitest";
import { localizedApiMessage } from "./api";
import { coachDisplayFieldText } from "./coach-display";
import {
  competitionLocation,
  competitionName,
  domesticMajorName,
  domesticMajorNameEn,
  domesticMajorVenue,
} from "./competition-display";
import { formatEarningsYen } from "./format";
import { installEnglish, setActiveLocale } from "./i18n";
import { en } from "./i18n-en";
import { guidelinesHref, privacyHref, termsHref } from "./legal-links";
import { applyEnglishMetadata, siteDescriptionEn } from "./metadata-en";
import { systemMessageText } from "./system-message";

beforeAll(() => installEnglish(en));
afterEach(() => setActiveLocale("ja"));

describe("R-01 規約リンクの切り替え", () => {
  it("英語表示は米国向け文書、日本語表示は日本向け文書", () => {
    expect(termsHref("en")).toBe("/legal/us-terms");
    expect(privacyHref("en")).toBe("/legal/us-privacy");
    expect(guidelinesHref("en")).toBeNull();
    expect(termsHref("ja")).toBe("/terms");
    expect(privacyHref("ja")).toBe("/privacy");
    expect(guidelinesHref("ja")).toBe("/guidelines");
  });
});

describe("R-07 大会名の英語表示", () => {
  it("国内主要大会の slug が API 側と一致する", () => {
    const go = readFileSync(
      join(process.cwd(), "..", "api", "internal", "competitions", "domestic_majors.go"),
      "utf8",
    );
    const slugs = [...go.matchAll(/Slug:\s*"([a-z0-9-]+)"/g)].map((m) => m[1]);
    expect(slugs.length).toBeGreaterThan(0);
    for (const slug of slugs) {
      expect(domesticMajorNameEn[slug], slug).toBeTruthy();
    }
  });

  it("英語表示では日本語の大会名・会場を出さない", () => {
    setActiveLocale("en");
    expect(domesticMajorName({ slug: "tokyo-marathon", name: "東京マラソン2027" })).toBe("Tokyo Marathon");
    expect(domesticMajorName({ slug: "unknown", name: "未知の大会" })).toBe("Major domestic meet in Japan");
    expect(domesticMajorVenue({ venue: "国立競技場" })).toBe("");
    expect(competitionName({ name: "世界陸上", name_en: "" })).toBe("International competition");
    expect(competitionName({ name: "世界陸上", name_en: "World Athletics Championships" })).toBe(
      "World Athletics Championships",
    );
    expect(competitionLocation({ location: "東京", location_en: "" })).toBe("");
    expect(competitionLocation({ location: "東京", location_en: "Tokyo, Japan" })).toBe("Tokyo, Japan");
  });
});

describe("R-10 API エラーのパターン置換", () => {
  it("数字入りの文も英語になる", () => {
    setActiveLocale("en");
    expect(localizedApiMessage("チケットの有効期限まであと3日以内です", 400)).not.toMatch(/[぀-ヿ㐀-鿿]/);
    expect(
      localizedApiMessage(
        "失効後の返金を行いました。うち1200円は Stripe では返せないため、振込などで返してから完了を記録してください",
        400,
      ),
    ).toContain("1200");
    expect(localizedApiMessage("未知の日本語エラー", 500)).not.toMatch(/[぀-ヿ㐀-鿿]/);
  });
});

describe("R-13 システムメッセージ", () => {
  it("固定文は英語表示で英語、日本語表示では原文", () => {
    setActiveLocale("en");
    const text = systemMessageText("コーチが不在を辞退しました。", "absence_declined");
    expect(text).toBeTruthy();
    expect(text).not.toMatch(/[぀-ヿ㐀-鿿]/);
    setActiveLocale("ja");
    expect(systemMessageText("コーチが不在を辞退しました。", "absence_declined")).toBe(
      "コーチが不在を辞退しました。",
    );
  });

  it("未知のシステム文は英語の一般文になり、通常メッセージは対象外", () => {
    setActiveLocale("en");
    const text = systemMessageText("何か起きました。", "support_status");
    expect(text).toBeTruthy();
    expect(text).not.toMatch(/[぀-ヿ㐀-鿿]/);
    expect(systemMessageText("こんにちは", null)).toBeNull();
  });
});

describe("R-05 メタ情報の英語化", () => {
  it("description 系と og:locale を英語に差し替える", () => {
    document.head.innerHTML = `
      <meta name="description" content="日本語の説明">
      <meta property="og:description" content="日本語の説明">
      <meta property="og:title" content="TrackTalk">
      <meta property="og:locale" content="ja_JP">`;
    document.title = "TrackTalk";
    applyEnglishMetadata(document, (t) => t);
    expect(document.querySelector('meta[name="description"]')?.getAttribute("content")).toBe(siteDescriptionEn);
    expect(document.querySelector('meta[property="og:locale"]')?.getAttribute("content")).toBe("en_US");
  });
});

describe("R-15/R-16 コーチ表示", () => {
  it("訳が無い日本語項目は英語表示で出さない", () => {
    setActiveLocale("en");
    expect(coachDisplayFieldText("実績です", null)).toBeNull();
    expect(coachDisplayFieldText("実績です", "Achievements")).toBe("Achievements");
    setActiveLocale("ja");
    expect(coachDisplayFieldText("実績です", null)).toBe("実績です");
  });

  it("Wise コーチの報酬は英語表示でドル概算と円を併記する", () => {
    setActiveLocale("en");
    const text = formatEarningsYen(16000, true);
    expect(text).toContain("$100.00");
    expect(text).toContain("16,000");
    expect(formatEarningsYen(16000, false)).not.toContain("$");
  });
});
