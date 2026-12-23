// @vitest-environment jsdom
import { afterEach, describe, expect, it } from "vitest";
import { renderToString } from "react-dom/server";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { showsBackButton } from "@/components/bottom-nav";
import Page, { metadata } from "./page";
import { OssLicensesView } from "./page-view";

const notesJa = [
  "画像処理に sharp および libvips（LGPL-3.0-or-later）を利用しています。改変せずに利用しており、libvips のソースコードは https://github.com/libvips/libvips 、sharp のソースコードは https://github.com/lovell/sharp で入手できます。",
  "caniuse-lite は CC-BY-4.0 の下で提供されています（https://github.com/browserslist/caniuse-lite ）。",
  "dompurify は MPL-2.0 または Apache-2.0 のいずれかを選択できる条件で提供されており、TrackTalk では Apache-2.0 を選択します。",
];

function render() {
  const container = document.createElement("div");
  container.innerHTML = renderToString(<OssLicensesView />);
  return container;
}

afterEach(() => setActiveLocale("ja"));

describe("OSSライセンス表記 /legal/oss", () => {
  it("metadata は title・description 付きで noindex にしない", () => {
    expect(metadata.title).toBe("OSSライセンス表記");
    expect(metadata.description).toBeTruthy();
    expect(metadata.robots).toBeUndefined();
    expect(renderToString(<Page />)).toContain("OSSライセンス表記");
  });

  it("日本語表示：見出し・導入文・確定文面の注記・代表的な依存・nav が出る", () => {
    const root = render();
    const text = root.textContent ?? "";
    expect(root.querySelector("h1")?.textContent).toBe("OSSライセンス表記");
    expect(text).toContain("TrackTalk は次のオープンソースソフトウェアを利用しています。各ソフトウェアは、それぞれのライセンス条件の下で提供されています。");
    for (const note of notesJa) expect(text).toContain(note);
    const web = root.querySelector("[data-testid=oss-web]")?.textContent ?? "";
    const api = root.querySelector("[data-testid=oss-api]")?.textContent ?? "";
    for (const name of ["next ", "react ", "posthog-js ", "dompurify ", "caniuse-lite ", "sharp "]) expect(web).toContain(name);
    expect(api).toContain("github.com/jackc/pgx/v5 ");
    expect(api).toContain("github.com/go-chi/chi/v5 ");
    expect(root.querySelector('a[href="https://github.com/libvips/libvips"]')).not.toBeNull();
    expect(root.querySelector('a[href="https://spdx.org/licenses/LGPL-3.0-or-later.html"]')).not.toBeNull();
    // 複合表記は文字列のまま出し、構成要素ごとにリンクする。
    expect(web).toMatch(/posthog-js \S+ — \(Apache-2\.0 AND MIT\)/);
    expect(web).toMatch(/dompurify \S+ — \(MPL-2\.0 OR Apache-2\.0\)/);
    expect(root.querySelector('a[href="https://spdx.org/licenses/MPL-2.0.html"]')).not.toBeNull();
    const hrefs = [...root.querySelectorAll("nav a")].map((a) => a.getAttribute("href"));
    expect(hrefs).toEqual(["/terms", "/privacy", "/contact"]);
    expect(text).not.toMatch(/たたき台|下書き|未確定|要確認|TODO/);
  });

  it("英語表示：英語の見出し・導入文・注記が出て、日本語が残らない", () => {
    installEnglish(en);
    setActiveLocale("en");
    const root = render();
    const text = root.textContent ?? "";
    expect(root.querySelector("h1")?.textContent).toBe("Open source licenses");
    expect(text).toContain("TrackTalk uses the following open source software.");
    expect(text).toContain("We use sharp and libvips (LGPL-3.0-or-later) for image processing.");
    expect(text).toContain("caniuse-lite is provided under CC-BY-4.0");
    expect(text).toContain("TrackTalk chooses Apache-2.0.");
    expect(text).toContain("github.com/jackc/pgx/v5");
    expect(text).not.toMatch(/[\u3040-\u30ff\u4e00-\u9fff]/);
    const hrefs = [...root.querySelectorAll("nav a")].map((a) => a.getAttribute("href"));
    expect(hrefs).toEqual(["/legal/us-terms", "/legal/us-privacy", "/contact"]);
    expect(text).not.toMatch(/TODO/);
  });

  it("戻るボタンの対象", () => {
    expect(showsBackButton("/legal/oss")).toBe(true);
  });
});
