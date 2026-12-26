import { describe, expect, it } from "vitest";
import { registerFlowHref } from "./register-flow";

const origin = "https://track-talk.netlify.app";

describe("registerFlowHref（#2551 修正6）", () => {
  it("新規登録画面の内部リンクへ from=register を引き継ぐ", () => {
    expect(registerFlowHref("/register", "", "/login", origin)).toBe("/login?from=register");
    expect(registerFlowHref("/register", "", "/terms?document=ja", origin)).toBe("/terms?document=ja&from=register");
  });
  it("遷移先ページ内のリンクにも引き継ぐ", () => {
    expect(registerFlowHref("/terms", "?document=ja&from=register", "/guide", origin)).toBe("/guide?from=register");
    expect(registerFlowHref("/terms", "?from=register", "/privacy?document=ja", origin)).toBe("/privacy?document=ja&from=register");
    expect(registerFlowHref("/privacy", "?from=register", "/contact#coach", origin)).toBe("/contact?from=register#coach");
  });
  it("新規登録の流れでないときは引き継がない", () => {
    expect(registerFlowHref("/terms", "?document=ja", "/guide", origin)).toBeNull();
    expect(registerFlowHref("/coaching", "", "/terms", origin)).toBeNull();
  });
  it("外部サイト・mailto・タブ本体・同じページのアンカーは対象外", () => {
    expect(registerFlowHref("/register", "", "https://www.ppc.go.jp/example/", origin)).toBeNull();
    expect(registerFlowHref("/terms", "?from=register", "mailto:support@example.com", origin)).toBeNull();
    expect(registerFlowHref("/terms", "?from=register", "/coaching", origin)).toBeNull();
    expect(registerFlowHref("/terms", "?from=register", "/memo", origin)).toBeNull();
    expect(registerFlowHref("/privacy", "?document=ja&from=register", "/privacy?document=ja&from=register#article-7", origin)).toBeNull();
    expect(registerFlowHref("/terms", "?from=register", "/guidelines?from=register", origin)).toBeNull();
  });
});
