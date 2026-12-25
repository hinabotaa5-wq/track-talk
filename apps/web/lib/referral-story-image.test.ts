// 紹介コードのストーリー画像（本体 #2541、C案）。Canvas はモックし、描く文字列と書き出し形式を確かめる。
import { describe, expect, it, vi } from "vitest";
import { createReferralStoryImage, drawReferralStory, fitCodeLayout, MENTION_AREA, storyTexts, type StoryContext } from "./referral-story-image";

type Call = { text: string; x: number; y: number; font: string; fillStyle: string };

function recorder(charWidth = (font: string) => Number(/(\d+)px/.exec(font)?.[1] ?? 0) * 0.6) {
  const calls: Call[] = [];
  const rects: number[][] = [];
  const ctx = {
    fillStyle: "", font: "", textAlign: "start", textBaseline: "alphabetic",
    fillRect: vi.fn((...args: number[]) => { rects.push(args); }),
    beginPath: vi.fn(), moveTo: vi.fn(), lineTo: vi.fn(), closePath: vi.fn(), fill: vi.fn(),
    strokeStyle: "", lineWidth: 1, setLineDash: vi.fn(), arcTo: vi.fn(), stroke: vi.fn(),
    fillText: vi.fn(function (this: StoryContext, text: string, x: number, y: number) { calls.push({ text, x, y, font: ctx.font, fillStyle: String(ctx.fillStyle) }); }),
    measureText: vi.fn((text: string) => ({ width: [...text].length * charWidth(ctx.font) }) as TextMetrics),
  };
  return { ctx: ctx as unknown as StoryContext, calls, rects };
}

function fakeCanvas(ctx: StoryContext | null, blob: Blob | null = new Blob(["png"], { type: "image/png" })) {
  return {
    width: 0, height: 0,
    getContext: vi.fn(() => ctx),
    toBlob: vi.fn<(callback: BlobCallback, type?: string) => void>((callback) => callback(blob)),
  };
}

const JA = ["#PR", "TrackTalk", "トップアスリートに", "フォームを見てもらえる", "初回20%OFF", "紹介コード", "申込み時に入力してね", "アクセスはこちらから"];
const EN = ["#ad", "TrackTalk", "Get your sprint form", "reviewed by elite sprinters", "20% off your first review", "Referral code", "Enter it when you book", "Visit us here"];

describe("createReferralStoryImage", () => {
  it.each([
    { locale: "ja" as const, texts: JA },
    { locale: "en" as const, texts: EN },
  ])("1080×1920 の PNG を作り、$locale の文面と本人の紹介コードだけを描く", async ({ locale, texts }) => {
    const { ctx, calls } = recorder();
    const canvas = fakeCanvas(ctx);
    const blob = await createReferralStoryImage("K7M3QX", locale, () => canvas as never);
    expect(blob.type).toBe("image/png");
    expect(canvas.width).toBe(1080);
    expect(canvas.height).toBe(1920);
    expect(canvas.toBlob.mock.calls[0][1]).toBe("image/png");
    const drawn = calls.map((c) => c.text);
    // 紹介コードは1文字ずつ描く。
    expect(drawn.filter((t) => [...t].length === 1).join("")).toBe("K7M3QX");
    expect(drawn.filter((t) => [...t].length > 1)).toEqual([texts[1], texts[0], texts[2], texts[3], texts[5], texts[4], texts[6], texts[7]]);
    const joined = drawn.join(" ");
    for (const banned of ["http", "netlify", "@tracktalk", "tracktalk.office"]) expect(joined).not.toContain(banned);
  });

  it("上下250pxには文字を置かず、右下のメンション用の空欄にも文字を置かない。案内は空欄の真上", async () => {
    const { ctx, calls } = recorder();
    await createReferralStoryImage("K7M3QX", "ja", () => fakeCanvas(ctx) as never);
    for (const c of calls) {
      expect(c.y).toBeGreaterThan(250);
      expect(c.y).toBeLessThan(1920 - 250);
      expect(c.y < MENTION_AREA.top || c.x < MENTION_AREA.left || c.x > MENTION_AREA.right).toBe(true);
    }
    const label = calls.find((c) => c.text === "アクセスはこちらから")!;
    expect(label.x).toBe((MENTION_AREA.left + MENTION_AREA.right) / 2);
    expect(label.y).toBeLessThan(MENTION_AREA.top);
    expect(label.y).toBeGreaterThan(MENTION_AREA.top - 60);
  });

  it("紹介コードは画像の中で最も大きい文字", async () => {
    const { ctx, calls } = recorder();
    await createReferralStoryImage("K7M3QX", "ja", () => fakeCanvas(ctx) as never);
    const size = (font: string) => Number(/(\d+)px/.exec(font)![1]);
    const codeSize = size(calls.find((c) => c.text === "K")!.font);
    for (const c of calls.filter((c) => [...c.text].length > 1)) expect(size(c.font)).toBeLessThan(codeSize);
  });

  it("Canvas の 2D が使えない・書き出せないときは失敗にする", async () => {
    await expect(createReferralStoryImage("K7M3QX", "ja", () => fakeCanvas(null) as never)).rejects.toThrow();
    const { ctx } = recorder();
    await expect(createReferralStoryImage("K7M3QX", "ja", () => fakeCanvas(ctx, null) as never)).rejects.toThrow();
  });
});

describe("fitCodeLayout", () => {
  it("長い紹介コードは横幅920pxに収まるまで文字を小さくする", () => {
    const { ctx } = recorder();
    const short = fitCodeLayout(ctx, "K7M3QX");
    const long = fitCodeLayout(ctx, "ABCDEFGHIJKL");
    expect(long.size).toBeLessThan(short.size);
    const total = long.widths.reduce((a, b) => a + b, 0) + long.spacing * (long.widths.length - 1);
    expect(total).toBeLessThanOrEqual(920);
  });
});

describe("drawReferralStory", () => {
  it("メンション用の空欄を点線の枠で囲む", () => {
    const { ctx } = recorder();
    drawReferralStory(ctx, storyTexts("ja", "K7M3QX"));
    const c = ctx as unknown as { setLineDash: ReturnType<typeof vi.fn>; arcTo: ReturnType<typeof vi.fn>; stroke: ReturnType<typeof vi.fn> };
    expect(c.setLineDash.mock.calls[0][0].length).toBeGreaterThan(0);
    expect(c.stroke).toHaveBeenCalledTimes(1);
    const xs = c.arcTo.mock.calls.flatMap((args: number[]) => [args[0], args[2]]);
    const ys = c.arcTo.mock.calls.flatMap((args: number[]) => [args[1], args[3]]);
    expect(Math.min(...xs)).toBe(MENTION_AREA.left);
    expect(Math.max(...xs)).toBe(MENTION_AREA.right);
    expect(Math.min(...ys)).toBe(MENTION_AREA.top);
    expect(Math.max(...ys)).toBe(MENTION_AREA.bottom);
    // 枠は下250px（ストーリーの返信欄）にかからない。
    expect(MENTION_AREA.bottom).toBeLessThanOrEqual(1920 - 250);
  });

  it("地を白で塗る", () => {
    const { ctx, rects } = recorder();
    drawReferralStory(ctx, storyTexts("ja", "K7M3QX"));
    expect(rects[0]).toEqual([0, 0, 1080, 1920]);
  });
});
