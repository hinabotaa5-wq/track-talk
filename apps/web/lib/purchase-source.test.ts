/** @vitest-environment jsdom */
import { afterEach, expect, it, vi } from "vitest";
import { purchaseSourceHeaders, rememberPurchaseSource } from "./purchase-source";

function visit(query: string) {
  rememberPurchaseSource(new URLSearchParams(query));
  return purchaseSourceHeaders();
}

afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
  sessionStorage.clear();
});

it("keeps the first source for 24 hours without extending it on other visits", () => {
  vi.useFakeTimers();
  expect(visit("referral_code=ad&utm_source=dm")).toEqual({});
  const ad = { "X-TrackTalk-Source": "ad" };
  expect(visit("tt_src=ad&referral_code=share")).toEqual(ad);
  vi.advanceTimersByTime(86400000 - 1);
  expect(visit("tt_src=dm")).toEqual(ad);
  vi.advanceTimersByTime(1);
  expect(purchaseSourceHeaders()).toEqual({});
  expect(visit("tt_src=dm")).toEqual({ "X-TrackTalk-Source": "dm" });
  sessionStorage.clear();
  expect(visit("tt_src=share")).toEqual({ "X-TrackTalk-Source": "share" });
});

it.each(["", "AD", "ad+x", "user123", "ad&tt_src=dm", "x".repeat(5000)])("rejects invalid values", value => {
  expect(visit("tt_src=" + value)).toEqual({});
  expect(sessionStorage.length).toBe(0);
});

it("ignores corrupt or unavailable storage", () => {
  sessionStorage.setItem("tracktalk.purchase-source", JSON.stringify({ code: "private", at: Date.now() }));
  expect(purchaseSourceHeaders()).toEqual({});
  sessionStorage.setItem("tracktalk.purchase-source", "broken");
  expect(visit("tt_src=ad")).toEqual({ "X-TrackTalk-Source": "ad" });
  vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => { throw new Error(); });
  vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error(); });
  expect(visit("tt_src=ad")).toEqual({});
});
