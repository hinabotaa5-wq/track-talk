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
  majorHostCountry,
} from "./competition-display";
import { formatEarningsYen } from "./format";
import { installEnglish, setActiveLocale } from "./i18n";
import { en } from "./i18n-en";
import { guidelinesHref, privacyHref, privacyHrefForResidence, termsHref, termsHrefForResidence } from "./legal-links";
import { applyEnglishMetadata, siteDescriptionEn } from "./metadata-en";
import { systemMessageText } from "./system-message";

beforeAll(() => installEnglish(en));
afterEach(() => setActiveLocale("ja"));

describe("R-01 規約リンクの切り替え", () => {
  it("英語表示は米国向け文書、日本語表示は日本向け文書", () => {
    expect(termsHref("en")).toBe("/legal/us-terms");
    expect(privacyHref("en")).toBe("/legal/us-privacy");
    // ガイドラインは全文英訳があり英語表示でも参考訳として読める（US 同意対象外）。
    expect(guidelinesHref("en")).toBe("/guidelines");
    expect(termsHref("ja")).toBe("/terms");
    expect(privacyHref("ja")).toBe("/privacy");
    expect(guidelinesHref("ja")).toBe("/guidelines");
  });

  it("居住国が分かれば表示言語ではなく居住地で切り替える", () => {
    // 日本語表示の米国居住者は米国向け英語文書へ。
    expect(termsHrefForResidence("US", "ja")).toBe("/legal/us-terms");
    expect(privacyHrefForResidence("US", "ja")).toBe("/legal/us-privacy");
    // 英語表示の日本居住者は同意対象の日本語文書を明示リンクで読める。
    expect(termsHrefForResidence("JP", "en")).toBe("/terms?document=ja");
    expect(privacyHrefForResidence("JP", "en")).toBe("/privacy?document=ja");
    // 未申告は表示言語基準に落ちる。
    expect(termsHrefForResidence("", "en")).toBe("/legal/us-terms");
    expect(termsHrefForResidence("", "ja")).toBe("/terms");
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
    expect(domesticMajorName({ country: "jp", slug: "tokyo-marathon", name: "東京マラソン2027" })).toBe("Tokyo Marathon");
    expect(domesticMajorName({ country: "jp", slug: "unknown", name: "未知の大会" })).toBe("Major domestic meet in Japan");
    expect(domesticMajorVenue({ country: "jp", venue: "国立競技場" })).toBe("");
    expect(competitionName({ name: "世界陸上", name_en: "" })).toBe("International competition");
    expect(competitionName({ name: "世界陸上", name_en: "World Athletics Championships" })).toBe(
      "World Athletics Championships",
    );
    expect(competitionLocation({ location: "東京", location_en: "" })).toBe("");
    expect(competitionLocation({ location: "東京", location_en: "Tokyo, Japan" })).toBe("Tokyo, Japan");
  });

  it("世界陸上・オリンピックの開催国は英語名で出す（#2099）", () => {
    // 日本語表示は取り込み値のまま。
    expect(majorHostCountry("中国")).toBe("中国");
    expect(majorHostCountry("")).toBe("");
    setActiveLocale("en");
    // これからの開催国（世界陸上2027/2029/2031・五輪2028/2032）と正式名の表記ゆれ。
    expect(majorHostCountry("中国")).toBe("China");
    expect(majorHostCountry("中華人民共和国")).toBe("China");
    expect(majorHostCountry("ケニア")).toBe("Kenya");
    expect(majorHostCountry("ドイツ")).toBe("Germany");
    expect(majorHostCountry("アメリカ合衆国")).toBe("United States");
    expect(majorHostCountry("オーストラリア")).toBe("Australia");
    expect(majorHostCountry("日本")).toBe("Japan");
    // 不明・空は空にして、呼び出し側が行ごと出さない。英語名はそのまま。
    expect(majorHostCountry("未知の国")).toBe("");
    expect(majorHostCountry("")).toBe("");
    expect(majorHostCountry("  ")).toBe("");
    expect(majorHostCountry("China")).toBe("China");
  });
});

describe("R-10 API エラーのパターン置換", () => {
  it("数字入りの文も英語になる", () => {
    setActiveLocale("en");
    expect(localizedApiMessage("チケットでの申込みは終了しました。カードでお支払いください", 400)).toBe("Ticket payments have ended. Please pay by card.");
    expect(
      localizedApiMessage(
        "失効後の返金を行いました。うち1200円は Stripe では返せないため、振込などで返してから完了を記録してください",
        400,
      ),
    ).toContain("1200");
    expect(localizedApiMessage("未知の日本語エラー", 500)).not.toMatch(/[぀-ヿ㐀-鿿]/);
  });

  it("購入資格・題名連結・月上限の文も理由が伝わる英語になる（レーンB）", () => {
    setActiveLocale("en");
    expect(localizedApiMessage("米国居住の方は、現在まだお申し込みいただけません", 422)).toBe(
      "Requests from U.S. residents are not available yet.",
    );
    expect(localizedApiMessage("お申し込みの前に、居住国を申告してください", 422)).not.toMatch(/[぀-ヿ㐀-鿿]/);
    expect(localizedApiMessage("現在お申し込みいただけません", 422)).not.toMatch(/[぀-ヿ㐀-鿿]/);
    expect(localizedApiMessage("「Start phase」を入力してください", 422)).toBe('Enter "Start phase".');
    expect(localizedApiMessage("「Start phase」は300文字以内で入力してください", 422)).toBe(
      'Enter "Start phase" in up to 300 characters.',
    );
    const monthly = localizedApiMessage(
      "今月の上限（30,000円）を超えます。今月はあと5,000円です。指名・添削のお支払いを合算します",
      422,
    );
    expect(monthly).toContain("30,000");
    expect(monthly).toContain("5,000");
    expect(monthly).not.toMatch(/[぀-ヿ㐀-鿿]/);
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

  it("GB コーチの報酬は英ポンド概算で出す（D-9）", () => {
    setActiveLocale("en");
    const text = formatEarningsYen(21000, true, "GB");
    expect(text).toContain("£100.00");
    expect(text).toContain("21,000");
    expect(text).not.toContain("$");
  });
});
