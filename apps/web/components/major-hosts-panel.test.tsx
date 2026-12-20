/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { MajorHostsPanel } from "./major-hosts-panel";
import { apiFetch } from "@/lib/api";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { clearMajorHosts } from "@/lib/major-hosts";
import type { MajorHost } from "@/lib/types";

vi.mock("@/lib/api", () => ({ apiFetch: vi.fn() }));
vi.mock("next/navigation", () => ({ useRouter: () => ({ back: vi.fn(), push: vi.fn() }) }));

const photo = "https://upload.wikimedia.org/wikipedia/commons/thumb/a/ab/Tokyo.jpg/960px-Tokyo.jpg";
const source = "https://commons.wikimedia.org/wiki/File:Tokyo.jpg";
const licenseUrl = "https://creativecommons.org/licenses/by-sa/4.0";

function host(extra: Partial<MajorHost>): MajorHost {
  return {
    kind: "worlds", year: 2027, name: "世界陸上", city: "東京", country: "日本", venue: "",
    starts_on: "2027-09-01", ends_on: "2027-09-10", schedule_label: "2027年9月", image_url: photo, page_url: "",
    image_author: "Taro Yamada", image_license: "CC BY-SA 4.0", image_license_url: licenseUrl,
    image_source_url: source, image_title: "Tokyo skyline",
    ...extra,
  };
}

async function show(hosts: Partial<MajorHost>[] | MajorHost[]) {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.mocked(apiFetch).mockResolvedValue({ hosts });
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  await act(async () => root.render(<MajorHostsPanel />));
  return {
    container,
    credit: () => container.querySelector<HTMLParagraphElement>('[data-testid="host-photo-credit"]'),
    img: () => container.querySelector("img"),
    unmount: () => act(async () => root.unmount()),
  };
}

beforeEach(() => {
  clearMajorHosts();
  setActiveLocale("ja");
});
afterEach(() => {
  document.body.innerHTML = "";
  setActiveLocale("ja");
});

function links(p: HTMLElement) {
  return Array.from(p.querySelectorAll("a")).map((a) => ({ text: a.textContent, href: a.getAttribute("href"), target: a.getAttribute("target"), rel: a.getAttribute("rel") }));
}

describe("開催都市写真の作者・ライセンス・出典（#1553）", () => {
  it("T9 作者・タイトル・ライセンスを決まった形で出し、出典とライセンスへリンクする", async () => {
    const view = await show([host({})]);
    const credit = view.credit()!;
    expect(view.img()?.getAttribute("src")).toBe(photo);
    expect(credit.textContent).toBe("写真: Taro Yamada「Tokyo skyline」/ CC BY-SA 4.0（Wikimedia Commons、表示用に切り抜き）");
    expect(links(credit)).toEqual([
      { text: "Taro Yamada", href: source, target: "_blank", rel: "noopener noreferrer" },
      { text: "CC BY-SA 4.0", href: licenseUrl, target: "_blank", rel: "noopener noreferrer" },
    ]);
    // フォーカスが見えるスタイルがある。
    for (const a of Array.from(credit.querySelectorAll("a"))) expect(a.className).toContain("focus-visible:ring-2");
    await view.unmount();
  });

  it("T9 作者だけ・タイトルだけ・どちらも無し・ライセンス URL 無しでも崩れない", async () => {
    let view = await show([host({ image_title: "" })]);
    expect(view.credit()!.textContent).toBe("写真: Taro Yamada / CC BY-SA 4.0（Wikimedia Commons、表示用に切り抜き）");
    expect(links(view.credit()!).map((l) => l.text)).toEqual(["Taro Yamada", "CC BY-SA 4.0"]);
    await view.unmount();

    clearMajorHosts();
    view = await show([host({ image_author: "", image_license: "Public domain", image_license_url: "" })]);
    expect(view.credit()!.textContent).toBe("写真: 「Tokyo skyline」/ Public domain（Wikimedia Commons、表示用に切り抜き）");
    expect(links(view.credit()!)).toEqual([{ text: "「Tokyo skyline」", href: source, target: "_blank", rel: "noopener noreferrer" }]);
    await view.unmount();

    clearMajorHosts();
    view = await show([host({ image_author: "", image_title: "", image_license: "CC0", image_license_url: "" })]);
    expect(view.credit()!.textContent).toBe("写真: CC0（Wikimedia Commons、表示用に切り抜き）");
    expect(links(view.credit()!)).toEqual([{ text: "Wikimedia Commons", href: source, target: "_blank", rel: "noopener noreferrer" }]);
    await view.unmount();
  });

  it("T9 取得値は HTML として解釈せず、テキストのまま出す", async () => {
    const view = await show([host({ image_author: '<img src=x onerror="alert(1)">', image_title: "<b>t</b>" })]);
    expect(view.container.querySelectorAll("img")).toHaveLength(1);
    expect(view.credit()!.querySelector("b")).toBeNull();
    expect(view.credit()!.textContent).toContain('<img src=x onerror="alert(1)">');
    await view.unmount();
  });

  it("T9 長い作者名でも折り返す指定がある", async () => {
    const view = await show([host({ image_author: "A".repeat(200) + "…" })]);
    expect(view.credit()!.className).toContain("break-words");
    expect(view.credit()!.className).toContain("text-xs");
    await view.unmount();
  });

  it("T10 ライセンス名か出典が空なら、写真も表記も出さない", async () => {
    for (const extra of [{ image_license: "" }, { image_source_url: "" }, { image_source_url: "javascript:alert(1)" }]) {
      clearMajorHosts();
      const view = await show([host(extra)]);
      expect(view.img()).toBeNull();
      expect(view.credit()).toBeNull();
      expect(view.container.textContent).toContain("東京");
      await view.unmount();
    }
  });

  it("T10 旧 API の応答（新しい項目が無い）でも落ちず、写真を出さない", async () => {
    const old = { kind: "worlds", year: 2027, name: "世界陸上", city: "東京", country: "日本", venue: "", starts_on: "2027-09-01", ends_on: "2027-09-10", schedule_label: "2027年9月", image_url: photo, page_url: "" };
    const view = await show([old as Partial<MajorHost>]);
    expect(view.container.textContent).toContain("東京");
    expect(view.img()).toBeNull();
    expect(view.credit()).toBeNull();
    await view.unmount();
  });

  it("T10 画像の読み込みに失敗したら、元の URL を試し、それも失敗したら表記ごと消える", async () => {
    const direct = "https://upload.wikimedia.org/wikipedia/commons/a/ab/Tokyo.jpg";
    const view = await show([host({ image_url: direct })]);
    const first = view.img()!;
    expect(first.getAttribute("src")).toBe("https://upload.wikimedia.org/wikipedia/commons/thumb/a/ab/Tokyo.jpg/960px-Tokyo.jpg");
    await act(async () => first.dispatchEvent(new Event("error")));
    expect(view.img()!.getAttribute("src")).toBe(direct);
    expect(view.credit()).not.toBeNull();
    await act(async () => view.img()!.dispatchEvent(new Event("error")));
    expect(view.img()).toBeNull();
    expect(view.credit()).toBeNull();
    await view.unmount();
  });

  it("T11 英語では固定部分だけ訳し、作者・タイトル・ライセンス名はそのまま", async () => {
    installEnglish(en);
    setActiveLocale("en");
    const view = await show([host({})]);
    expect(view.credit()!.textContent?.replace(/\s+/g, " ")).toBe("Photo: Taro Yamada “Tokyo skyline” / CC BY-SA 4.0 (Wikimedia Commons, cropped for display)");
    await view.unmount();
  });
});

describe("大会詳細の開催国表示（#2099）", () => {
  it("日本語表示では詳細に開催国を出す", async () => {
    const view = await show([host({ city: "北京市", country: "中国", venue: "国家体育場" })]);
    expect(view.container.textContent).toContain("開催国");
    expect(view.container.textContent).toContain("中国");
    await view.unmount();
  });

  it("英語表示でも詳細に開催国を英語名で出す", async () => {
    installEnglish(en);
    setActiveLocale("en");
    const view = await show([
      host({ city: "北京市", country: "中国", venue: "国家体育場" }),
      host({ kind: "olympics", year: 2028, city: "ロサンゼルス", country: "アメリカ合衆国", schedule_label: "2028年" }),
    ]);
    expect(view.container.textContent).toContain("Host country");
    expect(view.container.textContent).toContain("China");
    expect(view.container.textContent).toContain("United States");
    // 日本語の国名・会場は英語表示に残さない。
    expect(view.container.textContent).not.toContain("中国");
    expect(view.container.textContent).not.toContain("アメリカ合衆国");
    await view.unmount();
  });

  it("開催国が空・不明でも表示が壊れず、行ごと出さない", async () => {
    let view = await show([host({ country: "" })]);
    expect(view.container.textContent).toContain("東京");
    expect(view.container.textContent).not.toContain("開催国");
    await view.unmount();

    clearMajorHosts();
    installEnglish(en);
    setActiveLocale("en");
    view = await show([host({ country: "未知の国" })]);
    expect(view.container.textContent).toContain("Details");
    expect(view.container.textContent).not.toContain("Host country");
    expect(view.container.textContent).not.toContain("未知の国");
    await view.unmount();
  });
});

describe("開催地の日程表示（英語化残件）", () => {
  it("月だけ決まった開催地は英語で月名を出し、Date TBD にしない", async () => {
    installEnglish(en);
    setActiveLocale("en");
    const view = await show([host({})]);
    expect(view.container.textContent).toContain("September 2027 (dates TBD)");
    expect(view.container.textContent).not.toContain("Date TBD");
    await view.unmount();
  });

  it("日にちまで決まった開催地は英語で月/日を出す", async () => {
    installEnglish(en);
    setActiveLocale("en");
    const view = await show([host({ schedule_label: "2027年9月10日〜19日" })]);
    expect(view.container.textContent).toContain("9/10–19");
    await view.unmount();
  });
});
