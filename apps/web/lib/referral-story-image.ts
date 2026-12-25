import type { Locale } from "./i18n";

// 紹介コードをInstagramストーリーに載せるための画像（本体 #2541、C案）。
// ブラウザ内の Canvas で描き、サーバーへは送らない。
// 配置・色・大きさは運営者が採用した C-ja.png・C-en.png（1080×1920）を写したもの。
// 上下250pxはストーリーのUI（アカウント名・返信欄）と重なるので、文字は置かず装飾のストライプだけにする。
// 右下（x 560〜1030、y 1500〜1630。横長の長方形で、下250px（返信欄）にかからない）は投稿者がメンションスタンプ（@tracktalk.office）を置く空欄。中に文字は入れず、分かりやすいよう点線の枠だけを描く。
// 空欄の上に「アクセスはこちらから」を出す（12/26 運営者指示で Issue の中央下の空欄から移した）。
// URL・@tracktalk.office の文字・QRコード・個人情報は入れない。

export const STORY_WIDTH = 1080;
export const STORY_HEIGHT = 1920;
export const STORY_FILE_NAME = "tracktalk-story.png";
export const STORY_MIME = "image/png";
// メンションスタンプを置く右下の空欄。
export const MENTION_AREA = { left: 560, right: 1030, top: 1500, bottom: 1630 } as const;

const WHITE = "#FFFFFF";
const SKY = "#5CC8FA";
const NAVY = "#001233";
const YELLOW = "#FFCC00";

const SANS = 'Arial, "Helvetica Neue", "Hiragino Sans", "Hiragino Kaku Gothic ProN", "Noto Sans JP", "Yu Gothic", Meiryo, sans-serif';
// 紹介コードは 0 と O、1 と I の見分けがつく等幅の書体で描く。
const MONO = '"SF Mono", Menlo, Consolas, "DejaVu Sans Mono", "Roboto Mono", "Liberation Mono", monospace';

export type StoryTexts = {
  tag: string;
  brand: string;
  headline: readonly [string, string];
  offer: string;
  codeLabel: string;
  code: string;
  instruction: string;
  accessLabel: string;
};

// 画像の文面。Issue で決めた文面だけを使い、足さない・変えない。
export function storyTexts(locale: Locale, code: string): StoryTexts {
  if (locale === "en") {
    return {
      tag: "#ad",
      brand: "TrackTalk",
      headline: ["Get your sprint form", "reviewed by elite sprinters"],
      offer: "20% off your first review",
      codeLabel: "Referral code",
      code,
      instruction: "Enter it when you book",
      accessLabel: "Visit us here",
    };
  }
  return {
    tag: "#PR",
    brand: "TrackTalk",
    headline: ["トップアスリートに", "フォームを見てもらえる"], // i18n-data
    offer: "初回20%OFF", // i18n-data
    codeLabel: "紹介コード", // i18n-data
    code,
    instruction: "申込み時に入力してね", // i18n-data
    accessLabel: "アクセスはこちらから", // i18n-data
  };
}

type Point = readonly [number, number];

// 描画に使う Canvas 2D の機能だけ（試験でモックしやすくする）。
export type StoryContext = Pick<
  CanvasRenderingContext2D,
  | "fillStyle" | "font" | "textAlign" | "textBaseline" | "fillRect" | "beginPath" | "moveTo" | "lineTo" | "closePath" | "fill" | "fillText" | "measureText"
  | "strokeStyle" | "lineWidth" | "setLineDash" | "arcTo" | "stroke"
>;

function polygon(ctx: StoryContext, color: string, points: readonly Point[]) {
  ctx.fillStyle = color;
  ctx.beginPath();
  points.forEach(([x, y], index) => (index === 0 ? ctx.moveTo(x, y) : ctx.lineTo(x, y)));
  ctx.closePath();
  ctx.fill();
}

// 斜めのストライプ3本（水色・紺・黄色）。左端の帯の4点を与え、135px ずつ右へずらす。
function stripes(ctx: StoryContext, first: readonly Point[]) {
  [SKY, NAVY, YELLOW].forEach((color, index) => {
    polygon(ctx, color, first.map(([x, y]) => [x + index * 135, y] as const));
  });
}

function text(ctx: StoryContext, value: string, x: number, y: number, size: number, color: string, align: CanvasTextAlign) {
  ctx.font = `bold ${size}px ${SANS}`;
  ctx.fillStyle = color;
  ctx.textAlign = align;
  ctx.fillText(value, x, y);
}

// 紹介コードは字間を広げて1文字ずつ描く（Canvas の letterSpacing に頼らない）。
// 横幅 CODE_MAX_WIDTH に収まらなければ、収まるまで文字を小さくする。
const CODE_MAX_WIDTH = 920;
const CODE_SIZE = 205;
const CODE_SPACING_RATIO = 0.17;

export function fitCodeLayout(ctx: StoryContext, code: string): { size: number; spacing: number; widths: number[] } {
  const chars = [...code];
  for (let size = CODE_SIZE; ; size -= 5) {
    ctx.font = `bold ${size}px ${MONO}`;
    const widths = chars.map((c) => ctx.measureText(c).width);
    const spacing = Math.round(size * CODE_SPACING_RATIO);
    const total = widths.reduce((sum, w) => sum + w, 0) + spacing * Math.max(chars.length - 1, 0);
    if (total <= CODE_MAX_WIDTH || size <= 40) return { size, spacing, widths };
  }
}

// 文字を小さくしても帯の中で上下中央（大文字の中心 y 約983）に来るよう、ベースラインを文字の大きさから決める。
const CODE_CENTER_Y = 983;

function drawCode(ctx: StoryContext, code: string) {
  const { size, spacing, widths } = fitCodeLayout(ctx, code);
  const baseline = Math.round(CODE_CENTER_Y + size * 0.36);
  const total = widths.reduce((sum, w) => sum + w, 0) + spacing * Math.max(widths.length - 1, 0);
  ctx.fillStyle = WHITE;
  ctx.textAlign = "left";
  let x = (STORY_WIDTH - total) / 2;
  [...code].forEach((c, index) => {
    ctx.fillText(c, x, baseline);
    x += widths[index] + spacing;
  });
}

export function drawReferralStory(ctx: StoryContext, texts: StoryTexts): void {
  ctx.textBaseline = "alphabetic";
  ctx.fillStyle = WHITE;
  ctx.fillRect(0, 0, STORY_WIDTH, STORY_HEIGHT);

  // 右上のストライプは上端から約180px、左下は下端から約215px（全体を60px上げた分、右上は短くした）。
  stripes(ctx, [[568, 0], [643, 0], [533, 182], [478, 150]]);
  stripes(ctx, [[203, 1704], [257, 1736], [148, 1920], [73, 1920]]);

  // ロゴと広告表示（#PR／#ad は同じ行の右寄せ。小さく・薄く・隅に隠さない）。
  text(ctx, texts.brand, 80, 325, 96, NAVY, "left");
  text(ctx, texts.tag, 988, 306, 48, NAVY, "right");

  // 見出し2行。
  text(ctx, texts.headline[0], 88, 482, 62, NAVY, "left");
  text(ctx, texts.headline[1], 88, 558, 62, NAVY, "left");

  // 中央の右上がりの帯：上に黄色の細帯、下に白の隙間を挟んで水色の細線。
  polygon(ctx, YELLOW, [[0, 707], [STORY_WIDTH, 600], [STORY_WIDTH, 637], [0, 743]]);
  polygon(ctx, NAVY, [[0, 743], [STORY_WIDTH, 637], [STORY_WIDTH, 1092], [0, 1200]]);
  polygon(ctx, SKY, [[0, 1216], [STORY_WIDTH, 1108], [STORY_WIDTH, 1124], [0, 1232]]);

  text(ctx, texts.codeLabel, STORY_WIDTH / 2, 837, 46, SKY, "center");
  drawCode(ctx, texts.code);

  text(ctx, texts.offer, STORY_WIDTH / 2, 1296, 62, NAVY, "center");
  text(ctx, texts.instruction, STORY_WIDTH / 2, 1390, 44, NAVY, "center");

  // メンション用の空欄（MENTION_AREA）：上に案内、周りに点線の角丸枠。中には何も描かない。
  text(ctx, texts.accessLabel, (MENTION_AREA.left + MENTION_AREA.right) / 2, MENTION_AREA.top - 24, 40, NAVY, "center");
  dashedBox(ctx, MENTION_AREA);
}

function dashedBox(ctx: StoryContext, area: typeof MENTION_AREA) {
  const { left, right, top, bottom } = area;
  const r = 20;
  ctx.strokeStyle = NAVY;
  ctx.lineWidth = 6;
  ctx.setLineDash([22, 16]);
  ctx.beginPath();
  ctx.moveTo(left + r, top);
  ctx.arcTo(right, top, right, bottom, r);
  ctx.arcTo(right, bottom, left, bottom, r);
  ctx.arcTo(left, bottom, left, top, r);
  ctx.arcTo(left, top, right, top, r);
  ctx.closePath();
  ctx.stroke();
  ctx.setLineDash([]);
}

type StoryCanvas = Pick<HTMLCanvasElement, "width" | "height" | "toBlob"> & {
  getContext(contextId: "2d"): StoryContext | null;
};

const defaultCanvas = (): StoryCanvas => document.createElement("canvas") as unknown as StoryCanvas;

// 紹介コード入りの PNG を作る。Canvas が使えないときや書き出せないときは失敗にする。
export async function createReferralStoryImage(code: string, locale: Locale, makeCanvas: () => StoryCanvas = defaultCanvas): Promise<Blob> {
  const canvas = makeCanvas();
  canvas.width = STORY_WIDTH;
  canvas.height = STORY_HEIGHT;
  const ctx = canvas.getContext("2d");
  if (!ctx) throw new Error("canvas 2d context unavailable");
  drawReferralStory(ctx, storyTexts(locale, code));
  return await new Promise<Blob>((resolve, reject) => {
    canvas.toBlob((blob) => (blob ? resolve(blob) : reject(new Error("canvas toBlob failed"))), STORY_MIME);
  });
}
