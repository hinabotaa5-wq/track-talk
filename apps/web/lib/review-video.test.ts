/** @vitest-environment jsdom */
import { afterEach, describe, expect, it, vi } from "vitest";
import { isSupportedVideoFile, sameVideoFile, videoDuration, videoLimitProblemText, videoLimitProblems } from "./review";

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("videoDuration", () => {
  it("gives up when the browser never reports the metadata", async () => {
    vi.useFakeTimers();
    vi.stubGlobal("URL", Object.assign(URL, { createObjectURL: () => "blob:x", revokeObjectURL: () => {} }));
    HTMLMediaElement.prototype.load = () => {};
    const pending = videoDuration(new File(["x"], "a.mov"));
    await vi.advanceTimersByTimeAsync(10_001);
    await expect(pending).resolves.toBeNull();
  });
});

// 本体 #2089：長さ制限と容量制限を区別し、両方超えたら両方を出す。
describe("videoLimitProblems", () => {
  const small = { size: 1024 };
  const big = { size: 100 * 1024 * 1024 + 1 };
  it("60秒以内・100MB超は容量だけ、60秒超・100MB以内は長さだけ", () => {
    expect(videoLimitProblems(big, 60)).toEqual(["size"]);
    expect(videoLimitProblems(small, 61)).toEqual(["duration"]);
    expect(videoLimitProblemText(["size"])).toBe("100MB以内の動画にしてください");
    expect(videoLimitProblemText(["duration"])).toBe("動画は60秒以内にしてください");
  });
  it("両方超えたら両方、どちらも超えなければ空", () => {
    expect(videoLimitProblems(big, 61)).toEqual(["duration", "size"]);
    expect(videoLimitProblemText(["duration", "size"])).toContain("60秒以内");
    expect(videoLimitProblemText(["duration", "size"])).toContain("100MB以内");
    expect(videoLimitProblems(small, 60)).toEqual([]);
    expect(videoLimitProblems(small, null)).toEqual([]);
  });
});

describe("sameVideoFile", () => {
  it("名前・容量・更新時刻・種別が同じなら同じ動画とみなす", () => {
    const a = new File(["x"], "run.mp4", { type: "video/mp4", lastModified: 100 });
    const b = new File(["x"], "run.mp4", { type: "video/mp4", lastModified: 100 });
    const c = new File(["y"], "run.mp4", { type: "video/mp4", lastModified: 200 });
    expect(sameVideoFile(a, b)).toBe(true);
    expect(sameVideoFile(a, a)).toBe(true);
    expect(sameVideoFile(a, c)).toBe(false);
  });
});

// 本体 #2280：mp4・mov・webm 以外は選んだ時点で弾く（アップロード後の無言拒否にしない）。
describe("isSupportedVideoFile", () => {
  it("mp4・mov・webm は可、avi 等は不可", () => {
    expect(isSupportedVideoFile({ name: "a.mp4", type: "video/mp4" })).toBe(true);
    expect(isSupportedVideoFile({ name: "a.mov", type: "video/quicktime" })).toBe(true);
    expect(isSupportedVideoFile({ name: "a.webm", type: "video/webm" })).toBe(true);
    expect(isSupportedVideoFile({ name: "a.avi", type: "video/x-msvideo" })).toBe(false);
    expect(isSupportedVideoFile({ name: "a.mkv", type: "video/x-matroska" })).toBe(false);
  });
  it("種別が空なら拡張子で判定する", () => {
    expect(isSupportedVideoFile({ name: "IMG_0001.MOV", type: "" })).toBe(true);
    expect(isSupportedVideoFile({ name: "a.avi", type: "" })).toBe(false);
  });
});
