import { afterEach, describe, expect, it, vi } from "vitest";
import { trackEvent, trackSuccessfulMutation, umamiBeforeSendName, umamiBeforeSendScript } from "./analytics";

afterEach(() => vi.unstubAllGlobals());

type BeforeSend = (type: string, payload: Record<string, unknown>) => Record<string, unknown> | false;

function load(): BeforeSend {
  const win: Record<string, unknown> = {};
  new Function("window", umamiBeforeSendScript)(win);
  return win[umamiBeforeSendName] as BeforeSend;
}

describe("umamiBeforeSend", () => {
  it("drops coaching and blocked referrers and keeps others (#2069)", () => {
    const send = load();
    for (const referrer of [
      "https://track-talk.netlify.app/coaching/requests/0b0e7c4e-1111-4222-8333-444455556666",
      "/en/coaching/requests/x", "/en", "https://track-talk.netlify.app/en/?utm_source=ad",
      "/coach/requests/y",
      "/coaches/z",
      "/admin/users",
      "/injury/groups/knee",
      "/EN/Coaching/requests/x",
      "//coaching/requests/x",
      "/coaching%2Frequests%2Fx",
    ]) {
      const out = send("event", { url: "/memo", referrer }) as Record<string, unknown>;
      expect(out.url).toBe("/memo");
      expect("referrer" in out).toBe(false);
    }
    expect(send("event", { url: "/memo", referrer: "https://track-talk.netlify.app/posts/1?q=secret" })).toEqual({
      url: "/memo", referrer: "https://track-talk.netlify.app/posts/1",
    });
  });

  it("normalizes case, repeated slashes and encoded slashes in the url (#2069)", () => {
    const send = load();
    for (const url of ["/EN/coaching", "/en//coaching", "/en/coaching%2Frequests", "//Admin/users", "/INJURY"]) {
      expect(send("event", { url })).toBe(false);
    }
    expect(send("event", { url: "/coaching?tt_src=dm" })).toBe(false);
    expect(send("event", { url: "/COACHING?utm_source=ig" })).toBe(false);
    expect(send("event", { url: "/coaching?utm_source=ig&x=1&tt_src=share" })).toEqual({ website: undefined, hostname: undefined, url: "/coaching?utm_source=ig" });
  });

  const token = "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG";

  it("hides the guardian token in the url and referrer", () => {
    const send = load();
    expect(send("event", { url: `/guardian/${token}`, referrer: `https://track-talk.netlify.app/guardian/${token}/personal/1` })).toEqual({
      url: "/guardian/:token",
      referrer: "https://track-talk.netlify.app/guardian/:token/personal/1",
    });
    expect((send("event", { url: `/guardian/${token}?x=1` }) as Record<string, unknown>).url).toBe("/guardian/:token");
  });

  it("keeps other pages as they are", () => {
    const send = load();
    expect((send("event", { url: "/guardian/paid" }) as Record<string, unknown>).url).toBe("/guardian/paid");
    expect((send("event", { url: "/posts/123" }) as Record<string, unknown>).url).toBe("/posts/123");
  });

  it("cancels analytics on coaching screens", () => {
    const send = load();
    for (const url of ["/coaching", "/coaching/apply", "https://track-talk.netlify.app/coaches/abc", "/coach/requests", "/admin/coaching/1", "/reviews/1"]) {
      expect(send("event", { url })).toBe(false);
    }
    expect(send("event", { url: "/memo" })).toEqual({ url: "/memo", referrer: undefined });
  });

  it("cancels analytics on the English coaching screen and its subpaths", () => {
    const send = load();
    for (const url of [
      "/en/coaching",
      "/en/coaching/",
      "/en/coaching/apply",
      "/en/coaching?utm_campaign=x",
      "/en/coaching/apply?utm_campaign=x",
      "https://track-talk.netlify.app/en/coaching",
      "https://track-talk.netlify.app/en/coaching?utm_source=instagram&utm_medium=cpc&utm_campaign=x",
    ]) {
      expect(send("event", { url })).toBe(false);
    }
    expect(send("event", { url: "/en/coaching?utm_campaign=x", name: "search_submitted" })).toBe(false);
    expect(send("event", { url: "/en/coaching?utm_campaign=x", name: "push_guide_shown" })).toBe(false);
    for (const url of ["/en", "/en/", "/en?utm_source=ig", "https://track-talk.netlify.app/en/"]) {
      expect(send("event", { url })).toBe(false);
      expect(send("event", { url, name: "push_guide_shown" })).toBe(false);
    }
  });

  it("strips identifiers and device details from push guide events", () => {
    expect(load()("event", {
      name: "push_guide_shown", website: "site", hostname: "track-talk.netlify.app",
      url: "/me/push?private=value", id: "user", screen: "390x844", language: "ja",
      referrer: "/private", data: { account: "user" },
    })).toEqual({
      name: "push_guide_shown", website: "site", hostname: "track-talk.netlify.app", url: "/me/push",
    });
  });

  it("records only UTM parameters on the /coaching pageview as a minimal payload", () => {
    const send = load();
    const base = { website: "site", hostname: "track-talk.netlify.app" };
    expect(send("event", {
      ...base,
      url: "/coaching?utm_source=instagram&utm_medium=cpc&utm_campaign=tracktalk_20261219_20&utm_term=x&utm_content=y",
      title: "t", screen: "390x844", language: "ja", id: "user", data: { a: 1 }, referrer: "/private",
    })).toEqual({
      ...base,
      url: "/coaching?utm_source=instagram&utm_medium=cpc&utm_campaign=tracktalk_20261219_20",
    });
    expect(send("event", { ...base, url: "https://track-talk.netlify.app/coaching?utm_campaign=x" })).toEqual({
      ...base, url: "/coaching?utm_campaign=x",
    });
    expect(send("event", { ...base, url: "/coaching/?utm_campaign=x" })).toEqual({
      ...base, url: "/coaching?utm_campaign=x",
    });
  });

  it("drops non-UTM query and fragment values on /coaching", () => {
    expect(load()("event", {
      website: "site", hostname: "h",
      url: "/coaching?q=private&code=secret&utm_campaign=x#token",
    })).toEqual({ website: "site", hostname: "h", url: "/coaching?utm_campaign=x" });
  });

  it("rejects invalid UTM values and cancels when none remain", () => {
    const send = load();
    for (const url of [
      "/coaching?utm_campaign=has space",
      "/coaching?utm_campaign=%E6%97%A5%E6%9C%AC",
      "/coaching?utm_campaign=a+b",
      `/coaching?utm_campaign=${"a".repeat(101)}`,
      "/coaching?utm_campaign=",
      "/coaching?utm_campaign=%E0%A4%A",
    ]) {
      expect(send("event", { url })).toBe(false);
    }
    expect(send("event", {
      website: "site", hostname: "h",
      url: "/coaching?utm_campaign=%E0%A4%A&utm_source=instagram",
    })).toEqual({ website: "site", hostname: "h", url: "/coaching?utm_source=instagram" });
  });

  it("keeps only the first of duplicated UTM parameters", () => {
    expect(load()("event", {
      website: "site", hostname: "h",
      url: "/coaching?utm_campaign=a&utm_campaign=b",
    })).toEqual({ website: "site", hostname: "h", url: "/coaching?utm_campaign=a" });
  });

  it("keeps cancelling coaching subpaths and named events even with UTM", () => {
    const send = load();
    for (const url of [
      "/coaching",
      "/coaching/apply?utm_campaign=x",
      "/coaches/abc?utm_campaign=x",
      "/coach?utm_campaign=x",
      "/admin/coaching?utm_campaign=x",
      "/reviews/1?utm_campaign=x",
    ]) {
      expect(send("event", { url })).toBe(false);
    }
    expect(send("event", { url: "/coaching?utm_campaign=x", name: "search_submitted" })).toBe(false);
    expect(send("event", { url: "/coaching?utm_campaign=x", name: "push_guide_shown" })).toBe(false);
  });

  it("does not send the page title", () => {
    const sent = load()("event", { url: "/posts/1", title: "利用者が書いた投稿タイトル" }) as Record<string, unknown>;
    expect(sent.url).toBe("/posts/1");
    expect("title" in sent).toBe(false);
  });

  it("cancels analytics on admin and injury screens", () => {
    const send = load();
    for (const url of ["/admin", "/admin/users", "https://track-talk.netlify.app/admin/reports?x=1", "/en/admin", "/injury", "/injury/knee"]) {
      expect(send("event", { url, title: "t" })).toBe(false);
    }
    expect(send("event", { url: "/administrator" })).not.toBe(false);
  });

  // 同意・選手の画面も送らない（穴調査 6-9、本体 #2059）。マイページはプッシュ案内の計測に使うため、
  // 保護者の画面はトークンを伏せて送る形のまま残す。
  it("cancels analytics on consent and player screens", () => {
    const send = load();
    for (const url of ["/consent", "/en/consent", "/player", "/player/x"]) {
      expect(send("event", { url, title: "t" })).toBe(false);
    }
    expect(send("event", { url: "/players" })).not.toBe(false);
  });

  it("removes search terms and authentication query/hash values", () => {
    expect(load()("event", {
      url: "/?q=private+search#secret",
      referrer: "https://track-talk.netlify.app/auth/callback?code=secret#access_token=secret",
    })).toEqual({ url: "/", referrer: "https://track-talk.netlify.app/auth/callback" });
  });
});

describe("operation analytics", () => {
  function tracker(hostname = "track-talk.netlify.app") {
    const track = vi.fn();
    vi.stubGlobal("window", { location: { hostname, pathname: "/" }, umami: { track } });
    return track;
  }

  it.each([
    ["/v1/posts", "POST", "post_created"],
    ["/v1/injury/groups/knee/posts", "POST", "post_created"],
    ["/v1/posts/123/likes", "POST", "post_liked"],
    ["/v1/me/race-records", "POST", "race_record_created"],
    ["/v1/me/race-records/123", "PATCH", "race_record_updated"],
  ])("counts %s %s without sending payloads or identifiers", (path, method, event) => {
    const track = tracker();
    trackSuccessfulMutation(path, method);
    expect(track).toHaveBeenCalledExactlyOnceWith(event);
  });

  it.each([
    ["/v1/posts", "GET"], ["/v1/posts/123", "PATCH"],
    ["/v1/posts/123/likes", "DELETE"], ["/v1/me/race-records/123", "DELETE"],
    ["/v1/guardian/secret/messages", "POST"], ["/v1/uploads/image", "POST"],
  ])("does not count unrelated calls or reversals: %s %s", (path, method) => {
    const track = tracker();
    trackSuccessfulMutation(path, method);
    expect(track).not.toHaveBeenCalled();
  });

  it("does not send local development or preview events", () => {
    const track = tracker("localhost");
    trackEvent("search_submitted");
    expect(track).not.toHaveBeenCalled();
  });

  it("tracks the verified Netlify production hostname", () => {
    const track = tracker("track-talk.netlify.app");
    trackEvent("search_submitted");
    expect(track).toHaveBeenCalledExactlyOnceWith("search_submitted");
  });

  it("does not track events on coaching screens", () => {
    const track = vi.fn();
    vi.stubGlobal("window", { location: { hostname: "track-talk.netlify.app", pathname: "/coaching/apply" }, umami: { track } });
    trackEvent("search_submitted");
    expect(track).not.toHaveBeenCalled();
  });

  it("does not track events on the English coaching screen", () => {
    const track = vi.fn();
    vi.stubGlobal("window", { location: { hostname: "track-talk.netlify.app", pathname: "/en/coaching" }, umami: { track } });
    trackEvent("search_submitted");
    expect(track).not.toHaveBeenCalled();
  });

  it("works without a browser or a loaded tracker", () => {
    expect(() => trackEvent("search_submitted")).not.toThrow();
    vi.stubGlobal("window", { location: { hostname: "track-talk.netlify.app", pathname: "/" } });
    expect(() => trackEvent("search_submitted")).not.toThrow();
  });

  it("does not propagate synchronous or asynchronous tracker failures", async () => {
    const track = tracker();
    track.mockImplementationOnce(() => { throw new Error("blocked"); });
    expect(() => trackEvent("search_submitted")).not.toThrow();
    track.mockRejectedValueOnce(new Error("offline"));
    trackEvent("search_submitted");
    await Promise.resolve();
  });
});
