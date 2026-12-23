import { afterEach, describe, expect, it, vi } from "vitest";
import { apiFetch, ApiRequestError, apiErrorText } from "./api";
import { installEnglish, setActiveLocale } from "./i18n";
import { en } from "./i18n-en";

afterEach(() => vi.unstubAllGlobals());

describe("successful operation tracking", () => {
  it.each([201, 204])("counts a successful response (%s) once", async (status) => {
    const track = vi.fn();
    vi.stubGlobal("window", { location: { hostname: "track-talk.netlify.app" }, umami: { track } });
    vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(status === 204 ? null : '{"id":"123"}', { status })));
    await apiFetch("/v1/posts", { method: "POST", body: '{"body":"private"}', token: "secret" });
    expect(track).toHaveBeenCalledExactlyOnceWith("post_created");
  });

  it("does not count failed HTTP responses or network failures", async () => {
    const track = vi.fn();
    vi.stubGlobal("window", { location: { hostname: "track-talk.netlify.app" }, umami: { track } });
    const fetch = vi.fn().mockResolvedValueOnce(new Response("{}", { status: 422 })).mockRejectedValueOnce(new Error("offline"));
    vi.stubGlobal("fetch", fetch);
    await expect(apiFetch("/v1/posts", { method: "POST" })).rejects.toBeInstanceOf(ApiRequestError);
    await expect(apiFetch("/v1/posts", { method: "POST" })).rejects.toBeInstanceOf(ApiRequestError);
    expect(track).not.toHaveBeenCalled();
  });
});

describe("cache", () => {
  it("ふだんは取り置かず、revalidate を渡したときだけ取り置きを使う", async () => {
    const fetch = vi.fn().mockImplementation(async () => new Response("{}", { status: 200 }));
    vi.stubGlobal("fetch", fetch);
    await apiFetch("/v1/domestic-majors");
    await apiFetch("/v1/domestic-majors", { next: { revalidate: 600 } });
    expect(fetch.mock.calls[0][1].cache).toBe("no-store");
    expect(fetch.mock.calls[1][1].cache).toBeUndefined();
    expect(fetch.mock.calls[1][1].next).toEqual({ revalidate: 600 });
  });
});

describe("apiErrorText", () => {
  it("項目ごとの指摘があれば最初の1つを出す", () => {
    const err = new ApiRequestError(422, {
      error: { code: "validation", message: "入力を確かめてください", fields: { title: "タイトルを入れてね", body: "本文を入れてね" } },
    });
    expect(apiErrorText(err, "保存できませんでした")).toBe("タイトルを入れてね");
  });

  it("項目の指摘がなければ API のメッセージを出す", () => {
    expect(apiErrorText(new ApiRequestError(403, { error: { code: "forbidden", message: "できません" } }), "x")).toBe("できません");
    expect(apiErrorText(new ApiRequestError(422, { error: { code: "validation", message: "だめ", fields: {} } }), "x")).toBe("だめ");
  });

  it("API 以外のエラーは fallback を出す", () => {
    expect(apiErrorText(new Error("network"), "保存できませんでした")).toBe("保存できませんでした");
    expect(apiErrorText("oops", "保存できませんでした")).toBe("保存できませんでした");
  });
});

describe("API のエラー文の表示言語（本体 #530）", () => {
  afterEach(() => setActiveLocale("ja"));

  it("日本語の表示では API の文をそのまま出す", () => {
    const err = new ApiRequestError(422, { error: { code: "validation_error", message: "入力内容を確認してください", fields: { body: "本文は1〜200文字で入力してください" } } });
    expect(err.message).toBe("入力内容を確認してください");
    expect(apiErrorText(err, "")).toBe("本文は1〜200文字で入力してください");
  });

  it("レート制限の文は日英とも待機案内つきで出す（本体 #2100）", () => {
    const message = "リクエストが多すぎます。しばらく待ってからもう一度お試しください";
    expect(new ApiRequestError(429, { error: { code: "rate_limited", message } }).message).toBe(message);
    installEnglish(en);
    setActiveLocale("en");
    expect(new ApiRequestError(429, { error: { code: "rate_limited", message } }).message)
      .toBe("Too many requests. Please wait a moment and try again.");
  });

  it("英語の表示では辞書の英語にし、辞書に無い文は日本語を混ぜずに一般的な英語にする", () => {
    installEnglish(en);
    setActiveLocale("en");
    expect(new ApiRequestError(404, { error: { code: "not_found", message: "見つかりませんでした" } }).message).toBe("Not found");
    expect(apiErrorText(new ApiRequestError(409, { error: { code: "us_exposure_user_limit", message: "お支払いが済んでいないお申込みがあります。そちらを完了するか、しばらくたってからお試しください" } }), "")).toBe("You have unpaid requests. Complete payment for one of them or try again later.");
    // 居住地の申告から24時間の USD 決済待ち（本体 #1988）。
    expect(apiErrorText(new ApiRequestError(409, { error: { code: "residence_recently_changed", message: "お住まいの地域を変更した直後のため、24時間後からお申し込みいただけます" } }), "")).toBe("You can place an order 24 hours after changing your place of residence.");
    // 支払い画面が開いたままの USD 注文がある退会（本体 #1989）。
    expect(apiErrorText(new ApiRequestError(409, { error: { code: "open_usd_checkout", message: "お支払い画面を開いたままのお申し込みがあります。お支払い画面の有効期限（最大約30分）が過ぎてから、もう一度お試しください" } }), "")).toBe("You have an order with its payment page still open. Please try again after the payment page expires (up to about 30 minutes).");
    // 異議の申立て・保全ホールドの対応中の退会（本体 #2344）。
    expect(apiErrorText(new ApiRequestError(409, { error: { code: "dispute_in_progress", message: "お支払いへの異議の申立てなど、運営が記録を保全して対応しているあいだは退会できません。対応が終わってから退会するか、お問い合わせからご連絡ください" } }), "")).toBe("You can't delete your account while we're preserving records to handle a dispute about a payment or a similar matter. Delete it after that's resolved, or contact us.");
    const unknown = new ApiRequestError(422, { error: { code: "x", message: "辞書に無いエラーの文です", fields: { a: "辞書に無い項目の指摘です" } } });
    expect(unknown.message).toBe("This can't be done. Please check your input and try again.");
    expect(apiErrorText(unknown, "")).toBe("This can't be done. Please check your input and try again.");
  });
});
