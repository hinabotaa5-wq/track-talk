// @vitest-environment jsdom
// metadata 対応表（lib/metadata-en.ts）と実ページの照合（英語化残件）。
// ページ側の説明文を変えたら対応表も変えること。対応表に無い日本語の説明文は
// 英語表示でサイト説明に化けてしまうため、ここで落とす。
// 動的な説明文（投稿本文・都道府県名入り）は対象外で、applyEnglishMetadata が
// 日本語を含むものだけを差し替える。
import fs from "node:fs";
import path from "node:path";
import ts from "typescript";
import { describe, expect, it } from "vitest";
import { applyEnglishMetadata, metadataDescriptionEn, siteDescriptionEn } from "./metadata-en";

const root = path.resolve(__dirname, "..");
const japanese = /[぀-ヿ㐀-鿿]/;

function metadataFiles(): string[] {
  const out: string[] = ["lib/site.ts"];
  const walk = (dir: string) => {
    for (const entry of fs.readdirSync(path.join(root, dir), { withFileTypes: true })) {
      const rel = path.posix.join(dir, entry.name);
      if (entry.isDirectory()) walk(rel);
      else if (entry.name === "page.tsx" || entry.name === "layout.tsx") out.push(rel);
    }
  };
  walk("app");
  return out;
}

// description: "..." / description: cond ? "..." : "..." と、
// const description = "..." のような説明文の定数から文字列リテラルを集める。
function descriptionLiterals(file: string): string[] {
  const source = fs.readFileSync(path.join(root, file), "utf8");
  const sf = ts.createSourceFile(file, source, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX);
  const out: string[] = [];
  const collect = (node: ts.Node) => {
    if (ts.isStringLiteral(node)) out.push(node.text);
    else if (ts.isConditionalExpression(node)) {
      collect(node.whenTrue);
      collect(node.whenFalse);
    }
  };
  const visit = (node: ts.Node) => {
    if (ts.isPropertyAssignment(node) && node.name.getText(sf) === "description") collect(node.initializer);
    if (
      ts.isVariableDeclaration(node) &&
      /description$/i.test(node.name.getText(sf)) &&
      node.initializer
    ) {
      collect(node.initializer);
    }
    ts.forEachChild(node, visit);
  };
  visit(sf);
  return out;
}

const pageDescriptions = new Map<string, string>();
for (const file of metadataFiles()) {
  for (const text of descriptionLiterals(file)) {
    if (japanese.test(text) && !pageDescriptions.has(text)) pageDescriptions.set(text, file);
  }
}

describe("metadata 対応表と実ページの照合", () => {
  it("実ページの日本語の説明文に、すべて英語がある", () => {
    const missing = [...pageDescriptions]
      .filter(([text]) => metadataDescriptionEn[text] === undefined)
      .map(([text, file]) => `${file} ${text}`);
    expect(missing).toEqual([]);
  });

  it("対応表に、実ページに無い説明文が残っていない", () => {
    const stale = Object.keys(metadataDescriptionEn).filter((text) => !pageDescriptions.has(text));
    expect(stale).toEqual([]);
  });

  it("英語の説明文に日本語が混ざっていない", () => {
    const mixed = Object.entries(metadataDescriptionEn)
      .filter(([, value]) => japanese.test(value))
      .map(([key]) => key);
    expect(mixed).toEqual([]);
  });
});

describe("applyEnglishMetadata", () => {
  it("twitter:title も英語にし、もともと英語の説明文は上書きしない", () => {
    document.head.innerHTML = `
      <meta name="description" content="TrackTalk is a Japanese service for adult sprinters.">
      <meta property="og:description" content="TrackTalk のプライバシーポリシー">
      <meta name="twitter:description" content="TrackTalk のプライバシーポリシー">
      <meta property="og:title" content="プライバシーポリシー｜TrackTalk">
      <meta name="twitter:title" content="プライバシーポリシー｜TrackTalk">
      <meta property="og:locale" content="ja_JP">`;
    applyEnglishMetadata(document, (t) => t.replace("プライバシーポリシー", "Privacy Policy"));
    expect(document.querySelector('meta[name="description"]')?.getAttribute("content")).toBe(
      "TrackTalk is a Japanese service for adult sprinters.",
    );
    expect(document.querySelector('meta[property="og:description"]')?.getAttribute("content")).toBe(
      "TrackTalk Privacy Policy",
    );
    expect(document.querySelector('meta[name="twitter:title"]')?.getAttribute("content")).toBe(
      "Privacy Policy｜TrackTalk",
    );
    expect(document.querySelector('meta[property="og:locale"]')?.getAttribute("content")).toBe("en_US");
  });

  it("対応表に無い日本語の説明文はサイト説明の英語版に寄せる", () => {
    document.head.innerHTML = `<meta name="description" content="対応表に無い日本語の説明">`;
    applyEnglishMetadata(document, (t) => t);
    expect(document.querySelector('meta[name="description"]')?.getAttribute("content")).toBe(siteDescriptionEn);
  });
});
