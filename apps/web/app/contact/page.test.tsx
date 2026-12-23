import { describe, expect, it } from "vitest";
import { renderToString } from "react-dom/server";
import { ContactView } from "./page-view";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { supportEmail } from "@/lib/operator";

describe("contact page vulnerability reporting", () => {
  it("shows the vulnerability reporting section with no-reward notice", () => {
    const html = renderToString(<ContactView />);
    expect(html).toContain("脆弱性の報告");
    expect(html).toContain("脆弱性報告");
    expect(html).toContain("報奨金はお支払いしていません");
    expect(html).not.toContain("訴追");
    expect(html).not.toContain("免責");
  });
});

describe("contact page OSS license link (#2317)", () => {
  it("日本語・英語どちらの表示でも OSSライセンス表記へのリンクを出す", () => {
    expect(renderToString(<ContactView />)).toMatch(/<a [^>]*href="\/legal\/oss"[^>]*>OSSライセンス表記<\/a>/);
    installEnglish(en);
    setActiveLocale("en");
    try {
      const html = renderToString(<ContactView />);
      expect(html).toMatch(/<a [^>]*href="\/legal\/oss"[^>]*>Open source licenses<\/a>/);
      expect(html).not.toContain('href="/legal/commerce"');
    } finally {
      setActiveLocale("ja");
    }
  });
});

describe("contact page rights infringement claims", () => {
  it.each(["ja", "en"] as const)("shows the public instructions and existing contacts in %s", (locale) => {
    installEnglish(en);
    setActiveLocale(locale);
    try {
      const html = renderToString(<ContactView />);
      const ja = locale === "ja";
      const heading = ja
        ? "権利侵害・削除・発信者情報開示に関する申出"
        : "Rights infringement claims, removal and disclosure of sender information";
      const sections = [
        ja ? "TrackTalk運営者" : "TrackTalk operator",
        `href="mailto:${supportEmail}"`,
        `>${supportEmail}</a>`,
        'href="/me/contact"',
        ja ? "アカウントを乗っ取られたかもしれないとき" : "If your account may have been taken over",
        ja ? "脆弱性の報告" : "Reporting a security vulnerability",
        `>${heading}</h2>`,
        "<nav",
        ja ? 'href="/terms"' : 'href="/legal/us-terms"',
        ja ? 'href="/privacy"' : 'href="/legal/us-privacy"',
        ...(ja ? ['href="/legal/commerce"'] : []),
        'href="/legal/oss"',
      ];
      let previous = -1;
      for (const part of sections) {
        const position = html.indexOf(part);
        expect(position, part).toBeGreaterThan(previous);
        previous = position;
      }

      const notice = html.slice(html.indexOf(heading), html.indexOf("</section>", html.indexOf(heading)));
      const instructions = ja ? [
        "上のメールアドレス", "アカウントがなくても", "件名を「権利侵害申出」",
        "お名前と返信可能なメールアドレス", "URL、コーチ名、画面名、日時、本文の引用",
        "権利の種類", "侵害と考える理由と事実関係", "希望する措置（削除・非表示・発信者情報開示）",
        "開示を求める情報の範囲", "正当な理由", "損害賠償請求や差止め", "本人確認資料",
        "パスワード・認証コード・カード番号は送らない", "件名に「緊急」と併記", "まず警察（110番）",
      ] : [
        "email the address above", "You do not need an account", "“Rights infringement claim” as the subject line",
        "Your name and an email address", "URL, coach’s name, screen title, date and time, or a quote",
        "Which rights", "Why you believe", "facts of the case", "remove or hide the content, or disclose sender information",
        "what information you need", "legitimate reason", "damages or an injunction", "proof of identity",
        "Do not send passwords, verification codes or card numbers", "add “Urgent” to the subject line",
        "contact local emergency services first",
      ];
      for (const instruction of instructions) expect(notice).toContain(instruction);
      if (!ja) expect(html).not.toMatch(/[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}]/u);
    } finally {
      setActiveLocale("ja");
    }
  });
});

it("日英でログイン不要の児童安全窓口と証拠の注意を示す", () => {
  const ja = renderToString(<ContactView />);
  for (const text of ["児童安全", "110番", "189", "保存・転送しない", "削除せず保管", encodeURIComponent("児童安全")]) expect(ja).toContain(text);
  installEnglish(en);
  setActiveLocale("en");
  try {
    const html = renderToString(<ContactView />);
    for (const text of ["Child%20safety", "emergency services", "child protection", "Do not save or forward", "Keep other evidence", "without an account"]) expect(html).toContain(text);
    expect(html).not.toMatch(/[ぁ-んァ-ン一-龯]/);
  } finally { setActiveLocale("ja"); }
});

it.each(["ja", "en"] as const)("shows coach contacts and verification after account closure in %s", (locale) => {
  installEnglish(en);
  setActiveLocale(locale);
  try {
    const html = renderToString(<ContactView />);
    const coach = html.split('id="coach"')[1].split("</section>")[0];
    expect(coach).toContain(`href="mailto:${supportEmail}">${supportEmail}</a>`);
    expect(coach).toContain('href="/me/contact"');
    const instructions = locale === "ja" ? [
      "取引条件の書面交付", "業務委託に関する相談・申出", "依頼ID", "退会後も請求",
      "登録メールアドレスでのやり取り", "ご本人と確認できた場合に限り", "第三者に渡すことはありません",
    ] : [
      "paper copy of your work order", "question or concern about an engagement", "request ID",
      "after closing your account", "verify your identity", "registered email address", "third parties",
    ];
    for (const text of instructions) expect(coach).toContain(text);
  } finally {
    setActiveLocale("ja");
  }
});

it.each(["ja", "en"] as const)("shows the public response estimate and footer in %s", (locale) => {
  installEnglish(en);
  setActiveLocale(locale);
  try {
    const html = renderToString(<ContactView />);
    const ja = locale === "ja";
    expect(html).toContain(`href="mailto:${supportEmail}"`);
    expect(html).toContain(ja ? "通常は数日以内に返信します" : "We usually reply within a few days.");
    const footer = html.slice(html.lastIndexOf("<nav"));
    expect(footer).toContain(`href="/guide">${ja ? "利用ガイド" : "User guide"}</a>`);
    expect(footer).toContain(`href="${ja ? "" : "/en"}/coaching#coaching-faq">${ja ? "よくある質問" : "Frequently asked questions"}</a>`);
    expect(footer).toContain(ja ? 'href="/terms"' : 'href="/legal/us-terms"');
    expect(footer).toContain(ja ? 'href="/privacy"' : 'href="/legal/us-privacy"');
    expect(footer.includes('href="/legal/commerce"')).toBe(ja);
  } finally {
    setActiveLocale("ja");
  }
});
