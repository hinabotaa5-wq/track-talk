import { L } from "@/lib/i18n";
import { ArrowUpRight, BadgeCheck, Globe } from "lucide-react";

// コーチ詳細の SNS・ホームページ欄の1件分。URL と Instagram の @ハンドルはピル型のリンクボタンにする。
// ピルの中身はブランドグリフ＋プラットフォーム名（判定できないホストはドメイン名）＋外部リンク記号（ArrowUpRight）。
// @ハンドル等の短いラベルは可視テキストに出さず、aria-label／title（プラットフォーム名＋短いラベル。重複時は1回）で伝える。
// プロジェクトの lucide-react にはブランドアイコンが無いため、判定できる8プラットフォーム（Instagram／YouTube／
// X／TikTok／Facebook／LINE／note／Threads）はブランド色のグリフをインライン SVG で描く（#951、Threads は #1167 補足）。判定できない URL は汎用の
// Globe。アイコンはどれも size-5（20px）、ピルは min-h-9（36px）。
// 運営者決定（#1509）で、特集ページの SNS 行が目立ちすぎないよう 44px から 36px に小さくした（公式記録ピルも同じ大きさ）。
// リンクにできない入力はチップ型のテキストで出す。
const platformPatterns: [RegExp, string][] = [
  [/^(www\.|m\.)?instagram\.com$/, "Instagram"],
  [/^(www\.)?x\.com$/, "X"],
  [/^(www\.)?twitter\.com$/, "X"],
  [/^(www\.|m\.)?youtube\.com$/, "YouTube"],
  [/^youtu\.be$/, "YouTube"],
  [/^(www\.)?tiktok\.com$/, "TikTok"],
  [/^(www\.)?facebook\.com$/, "Facebook"],
  [/^line\.me$/, "LINE"],
  [/^(www\.)?note\.com$/, "note"],
  // Threads（#1167 補足）。threads.net は旧ドメイン（登録 URL が旧形の場合があるため両方を受ける）。
  [/^(www\.)?threads\.com$/, "Threads"],
  [/^(www\.)?threads\.net$/, "Threads"],
];

type SnsLabel = { platform: string; short: string; href: string };

const handlePattern = /^@[A-Za-z0-9_](?:[A-Za-z0-9._]{0,28}[A-Za-z0-9_])?$/;

// Instagram の @ハンドルとして解釈できれば結果を返す（形式が合い、".." を含まないこと）。
function handleLabel(handle: string): SnsLabel | null {
  if (!handlePattern.test(handle) || handle.includes("..")) return null;
  return {
    platform: "Instagram",
    short: handle,
    href: `https://www.instagram.com/${handle.slice(1)}/`,
  };
}

// URL として解釈でき、http/https で userinfo が無ければ、プラットフォーム判定して結果を返す。
function urlLabel(value: string): SnsLabel | null {
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    return null;
  }
  if ((url.protocol !== "http:" && url.protocol !== "https:") || url.username || url.password) return null;
  const host = url.hostname.toLowerCase().replace(/\.$/, "");
  const bare = host.replace(/^www\./, "");
  const platform = platformPatterns.find(([pattern]) => pattern.test(host))?.[1] ?? bare;
  const parts = url.pathname.split("/").filter(Boolean);
  // プロフィールのような1階層のパスはハンドルとして出す（@ を付けていなくても付ける）。
  const short = parts.length === 1 ? `@${parts[0].replace(/^@/, "")}` : bare;
  return { platform, short, href: url.href };
}

// 値全体が @ハンドルか URL ならそのまま解釈する。どちらでもないときだけ、
// 「Instagram https://…」「Instagram @handle」のような接頭辞つきの値を解釈する（#1387）。
//   追加解釈1：最初に現れる http(s):// の非空白文字列（末尾の句読点・閉じ括弧は除く）を同じ URL 検証にかける。
//              通らなければそれ以上探さず null。
//   追加解釈2：URL が無く、@ で始まるトークンがちょうど1つで、それが接頭辞の後ろ（2番目以降の最後のトークン）に
//              あるなら、同じハンドル検証にかける。先頭や途中の @ トークン（「@a b」など）は従来どおり null。
export function snsLabel(value: string): SnsLabel | null {
  const trimmed = value.trim();
  const whole = handleLabel(trimmed) ?? urlLabel(trimmed);
  if (whole) return whole;

  const embeddedUrl = trimmed.match(/https?:\/\/\S+/i)?.[0];
  if (embeddedUrl !== undefined) {
    return urlLabel(embeddedUrl.replace(/[。、）」』】.,;:!?]+$/, ""));
  }

  const tokens = trimmed.split(/\s+/);
  const handles = tokens.filter((token) => token.startsWith("@"));
  const last = tokens[tokens.length - 1];
  if (handles.length !== 1 || tokens.length < 2 || !last.startsWith("@")) return null;
  return handleLabel(last);
}

const chipClass =
  "inline-flex max-w-full items-center gap-1.5 rounded-full border border-white/20 bg-white/10 px-3 py-1 break-all";

// ブランドグリフ。色は各プラットフォームのブランド色で固定する（#951 §2）。どれも viewBox 24x24、aria-hidden。
const glyphClass = "size-5";
const INK = "#0F172A";
const WHITE = "#FFFFFF";

// ほぼ黒（#0F172A）のグリフはダークの背景に沈むため、ダークのときだけ白にする（#951 運営者指示 2026-11-19）。
// ダークは「端末がダークで data-theme="light" で固定していない」か「data-theme="dark" で固定」のとき
// （globals.css と同じ条件）。fill 属性より CSS の fill が優先されるので、ライトは属性の #0F172A のまま。
// Tailwind がクラス名を拾えるよう、完全な文字列で書く。
const inkToWhiteInDark =
  "[:root[data-theme=dark]_&]:fill-[#FFFFFF] [@media(prefers-color-scheme:dark)]:[:root:not([data-theme=light])_&]:fill-[#FFFFFF]";
const whiteToInkInDark =
  "[:root[data-theme=dark]_&]:fill-[#0F172A] [@media(prefers-color-scheme:dark)]:[:root:not([data-theme=light])_&]:fill-[#0F172A]";

// Instagram の線画グリフ。形は instagram-link.tsx と同じ値（rect／path／line、viewBox・stroke 各値）で、
// 線の色だけブランド色 #E1306C にしている。
function InstagramGlyph() {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="#E1306C"
      strokeWidth="2"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      data-sns-icon="Instagram"
      className={glyphClass}
    >
      <rect width="20" height="20" x="2" y="2" rx="5" ry="5" />
      <path d="M16 11.37A4 4 0 1 1 12.63 8 4 4 0 0 1 16 11.37z" />
      <line x1="17.5" x2="17.51" y1="6.5" y2="6.5" />
    </svg>
  );
}

// YouTube：赤い角丸長方形＋中央の白い再生三角。
function YouTubeGlyph() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true" data-sns-icon="YouTube" className={glyphClass}>
      <rect x="1" y="4.5" width="22" height="15" rx="4" ry="4" fill="#FF0000" />
      <path d="M9.75 8.6v6.8L15.6 12z" fill={WHITE} />
    </svg>
  );
}

// X：太い交差の字形。
function XGlyph() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true" data-sns-icon="X" className={glyphClass}>
      <path
        fill={INK}
        className={inkToWhiteInDark}
        d="M18.9 1.15h3.68l-8.04 9.19L24 22.85h-7.41l-5.8-7.59-6.63 7.59H.47l8.6-9.83L0 1.15h7.59l5.24 6.93zM17.61 20.64h2.04L6.49 3.24H4.3z"
      />
    </svg>
  );
}

// TikTok：音符形のブランドグリフ。
function TikTokGlyph() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true" data-sns-icon="TikTok" className={glyphClass}>
      <path
        fill={INK}
        className={inkToWhiteInDark}
        d="M12.53.02C13.84 0 15.14.01 16.44 0c.08 1.53.63 3.09 1.75 4.17 1.12 1.11 2.7 1.62 4.24 1.79v4.03c-1.44-.05-2.89-.35-4.2-.97-.57-.26-1.1-.59-1.62-.93-.01 2.92.01 5.84-.02 8.75-.08 1.4-.54 2.79-1.35 3.94-1.31 1.92-3.58 3.17-5.91 3.21-1.43.08-2.86-.31-4.08-1.03-2.02-1.19-3.44-3.37-3.65-5.71-.02-.5-.03-1-.01-1.49.18-1.9 1.12-3.72 2.58-4.96 1.66-1.44 3.98-2.13 6.15-1.72.02 1.48-.04 2.96-.04 4.44-.99-.32-2.15-.23-3.02.37-.63.41-1.11 1.04-1.36 1.75-.21.51-.15 1.07-.14 1.61.24 1.64 1.82 3.02 3.5 2.87 1.12-.01 2.19-.66 2.77-1.61.19-.33.4-.67.41-1.06.1-1.79.06-3.57.07-5.36.01-4.03-.01-8.05.02-12.07z"
      />
    </svg>
  );
}

// Facebook：「f」の字形。
function FacebookGlyph() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true" data-sns-icon="Facebook" className={glyphClass}>
      <path
        fill="#1877F2"
        d="M13.6 23.5v-9.6h3.25l.5-3.8H13.6V7.7c0-1.1.31-1.85 1.88-1.85h2V2.45c-.35-.05-1.54-.15-2.92-.15-2.9 0-4.88 1.77-4.88 5.02v2.8H6.4v3.8h3.28v9.6z"
      />
    </svg>
  );
}

// LINE：緑の吹き出しに、白抜きの「LINE」の字形（<text> でなくパスで描く）。
function LineGlyph() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true" data-sns-icon="LINE" className={glyphClass}>
      <path
        fill="#06C755"
        d="M12 1.8C6.2 1.8 1.5 5.65 1.5 10.4c0 4.25 3.72 7.8 8.75 8.48.34.07.8.22.92.51.1.26.07.67.03.94l-.15.9c-.04.27-.21 1.04.91.57 1.12-.47 6.04-3.56 8.24-6.09C21.72 14.05 22.5 12.3 22.5 10.4 22.5 5.65 17.8 1.8 12 1.8z"
      />
      <path
        fill={WHITE}
        d="M4.6 7.4h1.25v4.55H8.3v1.15H4.6zM9 7.4h1.25v5.7H9zM11.35 7.4h1.15l2.4 3.6V7.4h1.2v5.7h-1.15l-2.4-3.6v3.6h-1.2zM17.05 7.4h3.5v1.1H18.3v1.2h2.15v1.1H18.3V12h2.25v1.1h-3.5z"
      />
    </svg>
  );
}

// note：黒い角丸正方形に白抜きの「n」の字形。ダークでは白い正方形に黒い「n」へ反転する。
function NoteGlyph() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true" data-sns-icon="note" className={glyphClass}>
      <rect x="2" y="2" width="20" height="20" rx="4.5" ry="4.5" fill={INK} className={inkToWhiteInDark} />
      <path fill={WHITE} className={whiteToInkInDark} d="M7 17V7.25h5.6A4 4 0 0 1 16.6 11.25V17h-2.5v-5.6c0-.95-.6-1.65-1.6-1.65H9.5V17z" />
    </svg>
  );
}

// Threads：@ を渦巻き状に描いた字形を単純化したもの（#1167 補足）。外側の開いた輪・内側の輪・右の縦棒と
// 外側の輪へつながる払いを1本のパス（nonzero、内側の輪の穴だけ逆回り）で描く。ダークでは X／TikTok／note と同じく白にする。
function ThreadsGlyph() {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true" data-sns-icon="Threads" className={glyphClass}>
      <path
        fill={INK}
        className={inkToWhiteInDark}
        d="M20.66 17A10 10 0 1 1 21.4 8.58L19.52 9.26A8 8 0 1 0 18.93 16zM16.2 12A4.2 4.2 0 1 1 7.8 12A4.2 4.2 0 1 1 16.2 12zM14.4 12A2.4 2.4 0 1 0 9.6 12A2.4 2.4 0 1 0 14.4 12zM14.4 9.6H16.2V15.2Q16.6 16.9 18.93 16L20.66 17Q15 20.2 14.4 15.2z"
      />
    </svg>
  );
}

const brandGlyphs: Record<string, () => React.JSX.Element> = {
  Instagram: InstagramGlyph,
  YouTube: YouTubeGlyph,
  X: XGlyph,
  TikTok: TikTokGlyph,
  Facebook: FacebookGlyph,
  LINE: LineGlyph,
  note: NoteGlyph,
  Threads: ThreadsGlyph,
};

export function CoachSnsEntry({ value }: { value: string }) {
  const label = snsLabel(value);
  if (!label) {
    return <span className={`${chipClass} text-slate-100`}>{value}</span>;
  }
  const accessibleName =
    label.platform === label.short ? label.platform : `${label.platform} ${label.short}`;
  const BrandGlyph = Object.hasOwn(brandGlyphs, label.platform) ? brandGlyphs[label.platform] : null;
  return (
    <a
      href={label.href}
      target="_blank"
      rel="noopener noreferrer"
      aria-label={accessibleName}
      title={accessibleName}
      className="inline-flex min-h-9 max-w-full items-center gap-1.5 rounded-full border border-white/20 bg-white/10 py-1.5 pl-1.5 pr-2.5 text-[13px] font-medium text-slate-100 transition hover:bg-white/20 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-400 active:scale-95"
    >
      {BrandGlyph ? <BrandGlyph /> : <Globe className="size-5" aria-hidden="true" />}
      <span className="break-all">{label.platform}</span>
      <ArrowUpRight className="size-3.5 shrink-0" aria-hidden="true" />
    </a>
  );
}

// 証拠リンク（本体 #1413）。運営だけが設定する公式記録（World Athletics など）へのリンク。特集ページの SNS 行の先頭に出す。
// 見た目は CoachSnsEntry のピルに揃えるが、コーチの SNS とは別物だと分かるよう、ドメイン名ではなく「公式記録」と出す。
export function CoachProofEntry({ href }: { href: string }) {
  let safe: string | null = null;
  let host = "";
  try {
    const url = new URL(href);
    // 「公式記録」として出すので https のみ。リンク先ホストは title と読み上げ名で示す（監査 C-03）。
    if (url.protocol === "https:" && url.hostname && !url.username && !url.password) {
      safe = url.href;
      host = url.hostname;
    }
  } catch {
    safe = null;
  }
  if (!safe) return null;
  return (
    <a
      href={safe}
      target="_blank"
      rel="noopener noreferrer"
      title={L("公式記録（{v0}）", { v0: host })}
      aria-label={L("公式記録（{v0}）", { v0: host })}
      data-testid="coach-proof-link"
      className="inline-flex min-h-9 max-w-full items-center gap-1.5 rounded-full border border-amber-300/40 bg-amber-400/10 py-1.5 pl-1.5 pr-2.5 text-[13px] font-medium text-slate-100 transition hover:bg-amber-400/20 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-400 active:scale-95"
    >
      <BadgeCheck className="size-5 text-amber-300" aria-hidden="true" />
      <span className="break-all">{L("公式記録")}</span>
      <ArrowUpRight className="size-3.5 shrink-0" aria-hidden="true" />
    </a>
  );
}
