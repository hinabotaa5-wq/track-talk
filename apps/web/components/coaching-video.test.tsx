/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { CoachingVideo, expiredVideoLink } from "./coaching-video";

it("only marks an expired token after a playback error and accepts a reissued URL", async () => {
  const src = "https://example.test/demo/video/authenticated/video.mp4?__cld_token__=exp=100~acl=example~hmac=test";
  expect(expiredVideoLink(src, 99999)).toBe(false);
  expect(expiredVideoLink(src, 100000)).toBe(true);
  expect(expiredVideoLink("https://example.test/s--example--/video.mp4")).toBe(false);
  const host = document.createElement("div");
  const root = createRoot(host);
  installEnglish(en);
  try {
    for (const locale of ["ja", "en"] as const) {
      setActiveLocale(locale);
      await act(() => root.render(<CoachingVideo key={locale} src={src} />));
      await act(() => { host.querySelector("video")!.dispatchEvent(new Event("error")); });
      expect(host.querySelector("[role=alert]")?.textContent).toContain(locale === "en" ? "expired" : "有効期限");
      expect(host.querySelector("button")?.type).toBe("button");
      const fresh = src.replace("exp=100", "exp=4102444800");
      await act(() => root.render(<CoachingVideo key={locale} src={fresh} />));
      expect(host.querySelector("video")?.src).toBe(fresh);
    }
  } finally {
    await act(() => root.unmount());
    setActiveLocale("ja");
  }
});
