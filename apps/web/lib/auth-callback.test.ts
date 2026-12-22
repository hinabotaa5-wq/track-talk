import { describe, expect, it } from "vitest";
import {
  callbackErrorMessages,
  callbackErrorRecoveryLinks,
  callbackExchangeError,
  callbackFlow,
  callbackParamsError,
} from "./auth-callback";

describe("callbackFlow", () => {
  it("reads the flow from the callback URL", () => {
    expect(callbackFlow(new URLSearchParams("flow=google"), "/me")).toBe("google");
    expect(callbackFlow(new URLSearchParams("flow=signup"), "/me/profile")).toBe("signup");
    expect(callbackFlow(new URLSearchParams("flow=email-change"), "/me/email")).toBe("email-change");
  });

  it("infers an old email-change link from its destination and rejects unknown flows", () => {
    expect(callbackFlow(new URLSearchParams(""), "/me/email")).toBe("email-change");
    expect(callbackFlow(new URLSearchParams("flow=evil"), "/me")).toBe("unknown");
    expect(callbackFlow(new URLSearchParams(""), "/me")).toBe("unknown");
  });
});

describe("callbackParamsError", () => {
  it("goes on to the exchange when only a code is present", () => {
    expect(callbackParamsError(new URLSearchParams("code=abc"))).toBeNull();
    expect(callbackParamsError(new URLSearchParams("code=abc&flow=signup"), "signup")).toBeNull();
  });

  it("tells an expired email link apart from a Google failure", () => {
    expect(callbackParamsError(new URLSearchParams("error=access_denied&error_code=otp_expired&error_description=Email+link+is+invalid"))).toBe(
      "link-expired",
    );
    expect(callbackParamsError(new URLSearchParams("error=access_denied&error_description=cancelled"))).toBe("google");
    expect(callbackParamsError(new URLSearchParams(""))).toBe("google");
  });

  it("uses the flow to choose the expired-link message and next step", () => {
    const expired = new URLSearchParams("error=access_denied&error_code=otp_expired");
    expect(callbackParamsError(expired, "signup")).toBe("signup-link-expired");
    expect(callbackParamsError(expired, "email-change")).toBe("email-change-failed");
    // コードが無い登録・変更リンクも、Google の失敗とは言わない。
    expect(callbackParamsError(new URLSearchParams("flow=signup"), "signup")).toBe("signup-link-expired");
    expect(callbackParamsError(new URLSearchParams("flow=email-change"), "email-change")).toBe("email-change-failed");
  });

  it("treats cancelling on the Google screen as a cancellation, not a failure", () => {
    expect(callbackParamsError(new URLSearchParams("error=access_denied&flow=google"), "google")).toBe("google-cancelled");
    expect(callbackParamsError(new URLSearchParams("flow=google"), "google")).toBe("google");
  });
});

describe("callbackExchangeError", () => {
  it("matches the flow", () => {
    expect(callbackExchangeError("google")).toBe("google");
    expect(callbackExchangeError("signup")).toBe("signup-other-browser");
    expect(callbackExchangeError("email-change")).toBe("email-change-failed");
    expect(callbackExchangeError("unknown")).toBe("other-browser");
  });
});

describe("callbackErrorMessages", () => {
  it("has a message for every kind and never names an internal service", () => {
    for (const kind of [
      "config",
      "google",
      "google-cancelled",
      "link-expired",
      "signup-link-expired",
      "other-browser",
      "signup-other-browser",
      "email-change-failed",
    ]) {
      expect(callbackErrorMessages[kind], kind).toBeTruthy();
      expect(callbackErrorMessages[kind], kind).not.toContain("Supabase");
    }
  });

  it("offers resend and reset routes for expired links", () => {
    for (const kind of ["link-expired", "signup-link-expired", "other-browser", "signup-other-browser"]) {
      expect(callbackErrorRecoveryLinks(kind).map((link) => link.href)).toEqual(["/register", "/reset-password"]);
    }
    expect(callbackErrorRecoveryLinks("google")).toEqual([]);
    expect(callbackErrorRecoveryLinks(null)).toEqual([]);
  });
});
