import { createHash } from "node:crypto";
import { describe, expect, it } from "vitest";
import { umamiBeforeSendScript } from "./analytics";
import { contentSecurityPolicy, inlineScriptHashes } from "./csp";
import { headCleanupScript } from "./head-cleanup";
import { localeStartupScript } from "./i18n";
import { lastTabStartupScript } from "./last-tab";
import { pendingLinkStartupScript } from "./pending-link-startup";
import { registerFlowStartupScript } from "./register-flow-startup";
import { themeStartupScript } from "./theme";

function scriptSrc(policy: string): string {
  const directive = policy
    .split(";")
    .map((part) => part.trim())
    .find((part) => part.startsWith("script-src "));
  if (!directive) throw new Error("script-src がありません");
  return directive;
}

describe("contentSecurityPolicy", () => {
  it("nonce なし（公開ページ向け）は現行どおり 'unsafe-inline' を含む", () => {
    const script = scriptSrc(contentSecurityPolicy());
    expect(script).toContain("'unsafe-inline'");
    expect(script).not.toContain("'nonce-");
    expect(script).not.toContain("'sha256-");
  });

  it("nonce あり（ログイン必須エリア向け）は 'unsafe-inline' を含まず、nonce と hash で許可する", () => {
    const script = scriptSrc(contentSecurityPolicy("test-nonce"));
    expect(script).toContain("'nonce-test-nonce'");
    expect(script).not.toContain("'unsafe-inline'");
    for (const hash of inlineScriptHashes()) expect(script).toContain(hash);
  });

  it("hash はレイアウトの固定スクリプト7本の sha256 と一致する", () => {
    const expected = [
      headCleanupScript,
      themeStartupScript,
      pendingLinkStartupScript,
      localeStartupScript,
      registerFlowStartupScript,
      umamiBeforeSendScript,
      lastTabStartupScript,
    ].map((s) => `'sha256-${createHash("sha256").update(s).digest("base64")}'`);
    expect(inlineScriptHashes()).toEqual(expected);
  });

  it("nonce の有無で script-src 以外のディレクティブは変わらない", () => {
    const strip = (policy: string) =>
      policy
        .split(";")
        .map((part) => part.trim())
        .filter((part) => !part.startsWith("script-src "))
        .join("; ");
    expect(strip(contentSecurityPolicy("test-nonce"))).toBe(strip(contentSecurityPolicy()));
  });

  it("analytics: false（管理画面・コーチ画面向け、#2189）は Umami を script-src・connect-src に入れず、ほかは変えない", () => {
    for (const nonce of ["test-nonce", undefined]) {
      const on = contentSecurityPolicy(nonce);
      const off = contentSecurityPolicy(nonce, { analytics: false });
      expect(on).toContain("https://cloud.umami.is");
      expect(on).toContain("https://gateway.umami.is");
      expect(off).not.toContain("umami");
      expect(off).toBe(on.replace(/ https:\/\/(?:cloud|gateway)\.umami\.is/g, ""));
    }
  });
});
