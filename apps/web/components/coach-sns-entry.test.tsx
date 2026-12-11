/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it } from "vitest";
import { CoachProofEntry, CoachSnsEntry, snsLabel } from "./coach-sns-entry";

let container: HTMLDivElement;
let root: Root;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); });

async function render(value: string) {
  await act(async () => root.render(<CoachSnsEntry value={value} />));
}

async function renderProof(href: string) {
  await act(async () => root.render(<CoachProofEntry href={href} />));
}

function iconOf(link: Element | null | undefined) {
  const svg = link?.querySelector("svg") ?? null;
  return { svg, cls: svg?.getAttribute("class") ?? "" };
}

// lucide の Globe は円（circle）を中心とする形。ブランドグリフはどれも circle を使わない（#951）。
function isGlobe(svg: Element | null | undefined) {
  return svg?.querySelector("circle") != null && svg?.getAttribute("data-sns-icon") == null;
}

// ピルの可視テキスト（プラットフォーム名）。SVG の中身は除いた <span> のテキスト（#1167）。
function visibleText(link: Element | null | undefined) {
  return link?.querySelector(":scope > span")?.textContent ?? null;
}

// ピル型ボタンの形（#1167 §2-4）。旧仕様の size-11 の円形アイコンボタンではない。
function expectPill(link: Element | null | undefined) {
  expect(link?.className).toContain("rounded-full");
  expect(link?.className).toContain("border");
  expect(link?.className).not.toContain("size-11");
  // #1509：高さ 36px（min-h-9）に小さくした。旧 44px（min-h-11）・text-sm には戻らない。
  expectPillSize(link);
}

// ピルの大きさ（#1509）。SNS ピルと公式記録ピルで共通。
function expectPillSize(link: Element | null | undefined) {
  const cls = link?.className ?? "";
  for (const c of ["min-h-9", "gap-1.5", "py-1.5", "pl-1.5", "pr-2.5", "text-[13px]"]) expect(cls.split(/\s+/)).toContain(c);
  expect(cls).not.toContain("min-h-11");
  expect(cls.split(/\s+/)).not.toContain("text-sm");
}

function arrowsOf(link: Element | null | undefined) {
  return Array.from(link?.querySelectorAll("svg") ?? []).filter((svg) => (svg.getAttribute("class") ?? "").includes("lucide-arrow-up-right"));
}

// Threads のホスト（#1167 補足）。URL 判定は正規表現の部分一致でなく hostname の完全一致で行う（CodeQL 指摘）。
const threadsHosts = ["threads.com", "www.threads.com", "threads.net", "www.threads.net"];

function filled(svg: Element | null, color: string) {
  return Array.from(svg?.querySelectorAll("[fill]") ?? []).some((el) => el.getAttribute("fill")?.toUpperCase() === color);
}

it("Instagram の URL はピル型リンク（グリフ＋Instagram＋↗）で出し、リンク先は元の URL のまま", async () => {
  await render("https://www.instagram.com/testcoach/?utm_source=qr");
  const link = container.querySelector("a");
  expect(link?.getAttribute("href")).toBe("https://www.instagram.com/testcoach/?utm_source=qr");
  expect(link?.getAttribute("target")).toBe("_blank");
  expect(link?.getAttribute("rel")).toBe("noopener noreferrer");
  expect(link?.getAttribute("aria-label")).toBe("Instagram @testcoach");
  expect(link?.getAttribute("title")).toBe("Instagram @testcoach");
  // A1（#1167）：可視テキストはプラットフォーム名だけ（@ハンドルは出さない）、ピル型。
  expect(link?.textContent).toBe("Instagram");
  expect(visibleText(link)).toBe("Instagram");
  expectPill(link);
  const { svg, cls } = iconOf(link);
  expect(svg).not.toBeNull();
  expect(svg?.getAttribute("data-sns-icon")).toBe("Instagram");
  // A1：現行の線画グリフの形のまま、線の色が #E1306C、大きさは size-5（#1509）。
  expect(cls).toContain("size-5");
  expect(cls).not.toContain("size-6");
  expect(cls).not.toContain("size-7");
  expect(svg?.getAttribute("stroke")?.toUpperCase()).toBe("#E1306C");
  expect(svg?.querySelector('rect[rx="5"]')).not.toBeNull();
  expect(svg?.querySelector("path")?.getAttribute("d")).toContain("11.37");
  expect(isGlobe(svg)).toBe(false);
  expect(svg?.querySelector("circle")).toBeNull();
});

it.each([
  ["https://www.youtube.com/@someteam", "YouTube @someteam"],
  ["https://youtu.be/abc123", "YouTube @abc123"],
])("YouTube（%s）は Globe ではなく赤い角丸長方形＋白い三角の YouTube グリフを size-5 で出し、ピルに YouTube と書く", async (url, name) => {
  await render(url);
  const link = container.querySelector("a");
  expect(link?.getAttribute("href")).toBe(url);
  expect(link?.getAttribute("aria-label")).toBe(name);
  expect(link?.getAttribute("title")).toBe(name);
  // A2（#1167）：可視テキストは YouTube、ピル型。
  expect(link?.textContent).toBe("YouTube");
  expect(link?.textContent).not.toContain("youtube.com");
  expectPill(link);
  const { svg, cls } = iconOf(link);
  expect(cls).toContain("size-5");
  expect(isGlobe(svg)).toBe(false);
  expect(svg?.querySelector("circle")).toBeNull();
  // A2：赤 #FF0000 の角丸長方形と、白い再生三角。
  const rect = svg?.querySelector("rect");
  expect(rect?.getAttribute("fill")?.toUpperCase()).toBe("#FF0000");
  expect(Number(rect?.getAttribute("rx"))).toBeGreaterThan(0);
  expect(filled(svg, "#FFFFFF")).toBe(true);
});

const brandCases: [string, string, string, string][] = [
  ["https://x.com/tracktalk", "X", "X @tracktalk", "#0F172A"],
  ["https://twitter.com/tracktalk", "X", "X @tracktalk", "#0F172A"],
  ["https://www.tiktok.com/@tracktalk", "TikTok", "TikTok @tracktalk", "#0F172A"],
  ["https://www.facebook.com/tracktalk", "Facebook", "Facebook @tracktalk", "#1877F2"],
  ["https://line.me/R/ti/p/@tracktalk", "LINE", "LINE line.me", "#06C755"],
  ["https://note.com/tracktalk?x=1", "note", "note @tracktalk", "#0F172A"],
  // T2（#1167 補足）：Threads も同じ形（可視テキスト・ピル形・属性不変・専用グリフ・#0F172A）。
  ["https://www.threads.com/@tracktalk", "Threads", "Threads @tracktalk", "#0F172A"],
];

it.each(brandCases)("%s は %s 専用のブランド色グリフ（Globe でない）を size-5 で出し、ピルにその名前を書き、リンクの属性は変わらない", async (url, platform, name, color) => {
  await render(url);
  const link = container.querySelector("a");
  // C1：href（クエリ込み）・target・rel・aria-label・title は入力どおり。A3（#1167）：可視テキストはプラットフォーム名。
  expect(link?.getAttribute("href")).toBe(new URL(url).href);
  expect(link?.getAttribute("target")).toBe("_blank");
  expect(link?.getAttribute("rel")).toBe("noopener noreferrer");
  expect(link?.getAttribute("aria-label")).toBe(name);
  expect(link?.getAttribute("title")).toBe(name);
  expect(link?.textContent).toBe(platform);
  expect(visibleText(link)).toBe(platform);
  expectPill(link);
  const { svg, cls } = iconOf(link);
  expect(cls).toContain("size-5");
  expect(svg?.getAttribute("data-sns-icon")).toBe(platform);
  expect(isGlobe(svg)).toBe(false);
  expect(svg?.querySelector("circle")).toBeNull();
  // A3：§2 のブランド色を持つ。
  expect(filled(svg, color)).toBe(true);
});

it.each([
  ["https://x.com/a", "X"],
  ["https://www.tiktok.com/@a", "TikTok"],
  ["https://note.com/a", "note"],
  // T4（#1167 補足）：Threads も X／TikTok／note と同じダーク反転。
  ["https://www.threads.com/@a", "Threads"],
])("%s のほぼ黒の部分は、ダーク（端末設定・data-theme 固定の両方）のときだけ白にする", async (url) => {
  await render(url);
  const { svg } = iconOf(container.querySelector("a"));
  const ink = Array.from(svg?.querySelectorAll('[fill="#0F172A"]') ?? []);
  expect(ink.length).toBeGreaterThan(0);
  for (const el of ink) {
    const cls = el.getAttribute("class") ?? "";
    expect(cls).toContain("[:root[data-theme=dark]_&]:fill-[#FFFFFF]");
    expect(cls).toContain("[@media(prefers-color-scheme:dark)]:[:root:not([data-theme=light])_&]:fill-[#FFFFFF]");
  }
  // note の白抜き「n」はダークでは黒にして、白い正方形の上で読めるようにする。
  for (const el of Array.from(svg?.querySelectorAll('[fill="#FFFFFF"]') ?? [])) {
    expect(el.getAttribute("class") ?? "").toContain("[:root[data-theme=dark]_&]:fill-[#0F172A]");
  }
});

it("ブランド色が背景に沈まないもの（Instagram／YouTube／Facebook／LINE）はダークでも色を変えない", async () => {
  for (const url of ["https://www.instagram.com/a", "https://www.youtube.com/@a", "https://www.facebook.com/a", "https://line.me/R/ti/p/@a"]) {
    await render(url);
    const { svg } = iconOf(container.querySelector("a"));
    expect(svg?.outerHTML).not.toContain("data-theme");
  }
});

// T3（#1167 補足）：Threads を加えた8プラットフォームで、グリフがすべて異なる。
it("8プラットフォームのグリフはそれぞれ異なる SVG で、note と LINE は白抜きの字形を持ち、Threads も <text> を使わない", async () => {
  const urls = [
    "https://www.instagram.com/a",
    "https://www.youtube.com/@a",
    "https://x.com/a",
    "https://www.tiktok.com/@a",
    "https://www.facebook.com/a",
    "https://line.me/R/ti/p/@a",
    "https://note.com/a",
    "https://www.threads.com/@a",
  ];
  const markups = new Set<string>();
  for (const url of urls) {
    await render(url);
    const { svg } = iconOf(container.querySelector("a"));
    markups.add(svg?.outerHTML ?? "");
    if (/line\.me|note\.com/.test(url)) {
      expect(filled(svg, "#FFFFFF")).toBe(true);
      // 字形はパスで描く（<text> は使わない）。
      expect(svg?.querySelector("text")).toBeNull();
    }
    if (threadsHosts.includes(new URL(url).hostname)) {
      expect(svg?.getAttribute("data-sns-icon")).toBe("Threads");
      expect(svg?.querySelector("text")).toBeNull();
    }
  }
  expect(markups.size).toBe(urls.length);
});

it("X と YouTube のプラットフォーム判定は変わらない", () => {
  expect(snsLabel("https://x.com/tracktalk")?.platform).toBe("X");
  expect(snsLabel("https://x.com/tracktalk")?.short).toBe("@tracktalk");
  expect(snsLabel("https://www.youtube.com/watch?v=abc")?.platform).toBe("YouTube");
});

it("全プラットフォームの判定（platform／short）は変わらない", () => {
  const cases: [string, string, string][] = [
    ["https://instagram.com/a", "Instagram", "@a"],
    ["https://m.instagram.com/a/", "Instagram", "@a"],
    ["https://twitter.com/a", "X", "@a"],
    ["https://m.youtube.com/@a", "YouTube", "@a"],
    ["https://youtu.be/abc", "YouTube", "@abc"],
    ["https://www.tiktok.com/@a", "TikTok", "@a"],
    ["https://facebook.com/a", "Facebook", "@a"],
    ["https://line.me/R/ti/p/@a", "LINE", "line.me"],
    ["https://www.note.com/a", "note", "@a"],
    // T1（#1167 補足）：Threads（threads.com・旧 threads.net）。投稿 URL はドメインに丸める。
    ["https://www.threads.com/@a", "Threads", "@a"],
    ["https://threads.com/@a", "Threads", "@a"],
    ["https://www.threads.net/@a", "Threads", "@a"],
    ["https://www.threads.com/@a/post/xyz", "Threads", "threads.com"],
  ];
  for (const [url, platform, short] of cases) {
    expect(snsLabel(url)).toEqual({ platform, short, href: new URL(url).href });
  }
});

it("T2（#1167 補足）：Threads のプロフィール URL は Threads グリフと Threads の文字のピルで出す", async () => {
  await render("https://www.threads.com/@testcoach");
  const link = container.querySelector("a");
  expect(link?.getAttribute("href")).toBe("https://www.threads.com/@testcoach");
  expect(link?.getAttribute("target")).toBe("_blank");
  expect(link?.getAttribute("rel")).toBe("noopener noreferrer");
  expect(link?.getAttribute("aria-label")).toBe("Threads @testcoach");
  expect(link?.getAttribute("title")).toBe("Threads @testcoach");
  expect(link?.textContent).toBe("Threads");
  expectPill(link);
  const { svg, cls } = iconOf(link);
  expect(svg?.getAttribute("data-sns-icon")).toBe("Threads");
  expect(cls).toContain("size-5");
  expect(isGlobe(svg)).toBe(false);
  expect(filled(svg, "#0F172A")).toBe(true);
  for (const el of Array.from(svg?.querySelectorAll('[fill="#0F172A"]') ?? [])) {
    expect(el.getAttribute("class") ?? "").toContain("[:root[data-theme=dark]_&]:fill-[#FFFFFF]");
  }
});

it("知らないホストは汎用アイコンとドメイン名のピルで出し、深いパスはドメインに丸める", async () => {
  await render("https://example.com/a/b");
  const link = container.querySelector("a");
  expect(link?.getAttribute("href")).toBe("https://example.com/a/b");
  expect(link?.getAttribute("aria-label")).toBe("example.com");
  expect(link?.getAttribute("title")).toBe("example.com");
  // A4（#1167）：可視テキストはドメイン名（汎用語に置き換えない）、ピル型。
  expect(link?.textContent).toBe("example.com");
  expect(visibleText(link)).toBe("example.com");
  expectPill(link);
  const svg = link?.querySelector("svg");
  expect(svg).not.toBeNull();
  // A4：未知ホストは従来どおり Globe（Instagram グリフになっていないこと）で、大きさは size-5。
  expect(isGlobe(svg)).toBe(true);
  expect(svg?.getAttribute("class")).toContain("size-5");
  // ピルの文字色は text-slate-100（#1167 §2-4 で固定。旧円形ボタンの text-slate-200 から変更）。
  expect(link?.className).toContain("text-slate-100");
  expect(svg?.querySelector('rect[rx="5"]')).toBeNull();
  expect(snsLabel("https://example.com/coach")?.platform).toBe("example.com");
  expect(snsLabel("https://example.com/coach")?.short).toBe("@coach");
  expect(snsLabel("https://example.com/a/b")?.short).toBe("example.com");

  await render("https://example.com/");
  const rootLink = container.querySelector("a");
  expect(rootLink?.getAttribute("aria-label")).toBe("example.com");
  expect(rootLink?.getAttribute("title")).toBe("example.com");
});

it.each([
  ["@tracktalk.office", "tracktalk.office"],
  ["@a", "a"],
  ["@TrackTalk_Office", "TrackTalk_Office"],
  [" \t@TrackTalk_Office\n", "TrackTalk_Office"],
  [`@${"a".repeat(30)}`, "a".repeat(30)],
])("%j を Instagram のアカウント名として判定する", (value, handle) => {
  expect(snsLabel(value)).toEqual({
    platform: "Instagram",
    short: `@${handle}`,
    href: `https://www.instagram.com/${handle}/`,
  });
});

it("31文字のアカウント名は Instagram として扱わない", () => {
  expect(snsLabel(`@${"a".repeat(31)}`)).toBeNull();
});

it("@tracktalk.office は Instagram のピル型リンクで出す", async () => {
  await render("@tracktalk.office");
  const links = container.querySelectorAll("a");
  expect(links).toHaveLength(1);
  const [link] = links;
  expect(link.getAttribute("href")).toBe("https://www.instagram.com/tracktalk.office/");
  expect(link.getAttribute("target")).toBe("_blank");
  expect(link.getAttribute("rel")).toBe("noopener noreferrer");
  expect(link.getAttribute("aria-label")).toBe("Instagram @tracktalk.office");
  expect(link.getAttribute("title")).toBe("Instagram @tracktalk.office");
  expect(link.textContent).toBe("Instagram");
  expectPill(link);
  const { svg, cls } = iconOf(link);
  expect(svg?.getAttribute("data-sns-icon")).toBe("Instagram");
  expect(cls).toContain("size-5");
  expect(svg?.getAttribute("stroke")).toBe("#E1306C");
  expect(arrowsOf(link)).toHaveLength(1);
});

it.each([
  "javascript:alert(1)",
  "@",
  "@.abc",
  "@abc.",
  "@a..b",
  "@a b",
  "@@abc",
  "@abc/",
  "@あいう",
  "tt_coach_account",
])("%s はチップ型のテキストで出す", async (value) => {
  await render(value);
  expect(container.querySelector("a")).toBeNull();
  const chip = container.querySelector("span");
  expect(chip?.textContent).toBe(value);
  expect(chip?.className).toContain("rounded-full");
  expect(chip?.className).not.toContain("min-h-11");
  expect(container.querySelector("svg")).toBeNull();
});

it.each([
  "https://www.instagram.com/testcoach/?utm_source=qr",
  "https://www.youtube.com/@someteam",
  "https://x.com/tracktalk",
  "https://example.com/a/b",
  "https://www.threads.com/@tracktalk",
])("A5：%s のピルには、ブランドグリフとは別に外部リンク記号（ArrowUpRight）が1つ、aria-hidden・size-3.5 で付く", async (url) => {
  await render(url);
  const link = container.querySelector("a");
  const svgs = Array.from(link?.querySelectorAll("svg") ?? []);
  expect(svgs).toHaveLength(2);
  const arrows = arrowsOf(link);
  expect(arrows).toHaveLength(1);
  const [arrow] = arrows;
  expect(arrow).not.toBe(svgs[0]);
  expect(arrow).toBe(svgs[1]);
  expect(arrow.getAttribute("aria-hidden")).toBe("true");
  expect(arrow.getAttribute("class")).toContain("size-3.5");
  expect(arrow.getAttribute("class")).toContain("shrink-0");
  expect(arrow.getAttribute("data-sns-icon")).toBeNull();
  // 記号は SVG なので、可視テキストに ↗ 等の文字は入らない（プラットフォーム名のみ）。
  expect(link?.textContent).toBe(snsLabel(url)?.platform);
  expect(link?.textContent).not.toMatch(/[↗→]/);
});

// #1387 接頭辞つきの値（「Instagram https://…」「Instagram @handle」）の追加解釈。
it("T1: 「Instagram https://…」は文中の URL を Instagram のリンクとして解釈し、a 要素で描画する", async () => {
  const value = "Instagram https://www.instagram.com/flash.cray/";
  expect(snsLabel(value)).toEqual({ platform: "Instagram", short: "@flash.cray", href: "https://www.instagram.com/flash.cray/" });
  await render(value);
  const link = container.querySelector("a");
  expect(link?.getAttribute("href")).toBe("https://www.instagram.com/flash.cray/");
  expect(link?.getAttribute("aria-label")).toBe("Instagram @flash.cray");
  expectPill(link);
  expect(iconOf(link).svg?.getAttribute("data-sns-icon")).toBe("Instagram");
});

it("T2: 他プラットフォームの接頭辞つき URL もそのプラットフォームとして解釈する", () => {
  expect(snsLabel("YouTube https://www.youtube.com/@tracktalk")).toEqual({
    platform: "YouTube",
    short: "@tracktalk",
    href: "https://www.youtube.com/@tracktalk",
  });
  expect(snsLabel("X：https://x.com/tracktalk。")).toEqual({ platform: "X", short: "@tracktalk", href: "https://x.com/tracktalk" });
});

it("T3: 「Instagram @flash.cray」は Instagram のハンドルとしてリンクになる", async () => {
  expect(snsLabel("Instagram @flash.cray")).toEqual({
    platform: "Instagram",
    short: "@flash.cray",
    href: "https://www.instagram.com/flash.cray/",
  });
  await render("Instagram @flash.cray");
  expect(container.querySelector("a")?.getAttribute("href")).toBe("https://www.instagram.com/flash.cray/");
});

it("T4: userinfo つき URL を含む値はリンクにしない", async () => {
  expect(snsLabel("Instagram https://user:pass@example.com/x")).toBeNull();
  await render("Instagram https://user:pass@example.com/x");
  expect(container.querySelector("a")).toBeNull();
  expect(container.querySelector("span")?.textContent).toBe("Instagram https://user:pass@example.com/x");
});

it("T5: URL もハンドルも含まない文章はテキストチップのまま", async () => {
  expect(snsLabel("Instagramやってます")).toBeNull();
  await render("Instagramやってます");
  expect(container.querySelector("a")).toBeNull();
  expect(container.querySelector("span")?.textContent).toBe("Instagramやってます");
});

it("T6: URL が2つ含まれる場合は最初の1つだけを使う", () => {
  expect(snsLabel("Instagram https://www.instagram.com/first/ YouTube https://www.youtube.com/@second")).toEqual({
    platform: "Instagram",
    short: "@first",
    href: "https://www.instagram.com/first/",
  });
  // 最初の URL が検証に通らなければ、2つ目は探さない。
  expect(snsLabel("ftp https://user@example.com/a https://www.instagram.com/second/")).toBeNull();
});

it("T7: 値の前後に空白があっても解釈できる", () => {
  expect(snsLabel(" Instagram https://www.instagram.com/flash.cray/ ")).toEqual({
    platform: "Instagram",
    short: "@flash.cray",
    href: "https://www.instagram.com/flash.cray/",
  });
  expect(snsLabel("　Instagram @flash.cray　")?.href).toBe("https://www.instagram.com/flash.cray/");
});

it("接頭辞つき @ハンドルは、ちょうど1つで検証に通るときだけリンクにする", () => {
  expect(snsLabel("Instagram @a @b")).toBeNull();
  expect(snsLabel("Instagram @a..b")).toBeNull();
  expect(snsLabel("Instagram @")).toBeNull();
  // 接頭辞の後ろ（最後のトークン）にあるときだけ。先頭・途中の @ トークンは解釈しない。
  expect(snsLabel("@a b")).toBeNull();
  expect(snsLabel("Instagram @a b")).toBeNull();
});

// #1509：公式記録ピル（CoachProofEntry、本体 #1413）を直接テストする。locale は既定の ja のまま。
it("P1: 公式記録ピルは有効な https URL でピル型リンクを出し、大きさは SNS ピルと同じ 36px 仕様", async () => {
  const href = "https://worldathletics.org/athletes/japan/example-14728195";
  await renderProof(href);
  const link = container.querySelector('a[data-testid="coach-proof-link"]');
  expect(link).not.toBeNull();
  expect(link?.getAttribute("href")).toBe(href);
  expect(link?.getAttribute("target")).toBe("_blank");
  expect(link?.getAttribute("rel")).toBe("noopener noreferrer");
  expect(link?.textContent).toBe("公式記録");
  expect(link?.getAttribute("title")).toBe("公式記録（worldathletics.org）");
  expect(link?.getAttribute("aria-label")).toBe("公式記録（worldathletics.org）");
  expect(link?.className).toContain("rounded-full");
  expectPillSize(link);
});

it("P2: 公式記録ピルの BadgeCheck は size-5・text-amber-300、外部リンク記号は size-3.5", async () => {
  await renderProof("https://worldathletics.org/athletes/japan/example-14728195");
  const link = container.querySelector('a[data-testid="coach-proof-link"]');
  const svgs = Array.from(link?.querySelectorAll("svg") ?? []);
  expect(svgs).toHaveLength(2);
  const badge = svgs[0].getAttribute("class") ?? "";
  expect(badge).toContain("size-5");
  expect(badge).toContain("text-amber-300");
  expect(badge).not.toContain("size-7");
  const arrows = arrowsOf(link);
  expect(arrows).toHaveLength(1);
  expect(arrows[0].getAttribute("class")).toContain("size-3.5");
  expect(arrows[0].getAttribute("class")).toContain("shrink-0");
});

it.each([
  "javascript:alert(1)",
  "http://worldathletics.org/athletes/x",
  "https://user:pass@worldathletics.org/athletes/x",
  "not a url",
])("P3: 公式記録ピルは不正な href（%s）では何も描画しない", async (href) => {
  await renderProof(href);
  expect(container.innerHTML).toBe("");
});
