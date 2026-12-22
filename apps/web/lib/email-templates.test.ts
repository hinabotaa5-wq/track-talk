import fs from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";

// 認証メール（Supabase テンプレート）の留め金（英語化残件レーンB）。
// 英語段落の変数が単一波括弧 { .Email } のままだと Supabase で展開されず、
// そのまま表示されてしまう。プリヘッダーも日英併記であることを確かめる。
const emailsDir = path.resolve(__dirname, "../emails");
const files = fs.readdirSync(emailsDir).filter((f) => f.endsWith(".html"));

describe("認証メールテンプレート", () => {
  it("変数はすべて二重波括弧で書かれている", () => {
    expect(files.length).toBeGreaterThan(0);
    for (const file of files) {
      const html = fs.readFileSync(path.join(emailsDir, file), "utf8");
      // 二重波括弧を取り除いたあとに単一波括弧の変数が残っていないこと。
      const withoutDouble = html.replace(/\{\{\s*\.\w+\s*\}\}/g, "");
      expect(withoutDouble, file).not.toMatch(/\{\s*\.\w+\s*\}/);
      expect(html, file).toMatch(/\{\{\s*\.\w+\s*\}\}/);
    }
  });

  it("本人確認コード（reauthentication）のテンプレートがある", () => {
    const html = fs.readFileSync(path.join(emailsDir, "reauthentication.html"), "utf8");
    expect(html).toContain("{{ .Token }}");
    expect(html).toContain("本人確認コード");
    expect(html).toContain("Your verification code");
    expect(html).toContain("有効期限");
  });

  it("リンク系テンプレートは同じブラウザで開く注意と期限を書いている", () => {
    for (const file of ["confirm-signup.html", "change-email.html", "reset-password.html"]) {
      const html = fs.readFileSync(path.join(emailsDir, file), "utf8");
      expect(html, file).toContain("同じブラウザで開いてください");
      expect(html, file).toContain("有効期限があります");
      expect(html, file).toContain("same browser");
    }
  });

  it("プリヘッダーが日英併記になっている", () => {
    for (const file of files) {
      const html = fs.readFileSync(path.join(emailsDir, file), "utf8");
      const preheader = /<div style="display:none;[^"]*">(.*?)<\/div>/.exec(html)?.[1] ?? "";
      expect(preheader, file).toMatch(/[぀-ヿ㐀-鿿]/);
      expect(preheader, file).toMatch(/[A-Za-z]{4,}/);
    }
  });
});
