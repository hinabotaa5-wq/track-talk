import { describe, expect, it } from "vitest";
import { displayableHostPhoto, displayableHostPhotoUrls } from "./major-hosts";
import { en } from "./i18n-en";
import type { MajorHost } from "./types";

const base = {
  kind: "olympics", year: 2028, name: "", city: "", country: "", venue: "", starts_on: "", ends_on: "", schedule_label: "", page_url: "",
  image_url: "https://upload.wikimedia.org/a.jpg", image_author: " Taro ", image_title: "", image_license: "CC BY 4.0",
  image_license_url: "https://creativecommons.org/licenses/by/4.0", image_source_url: "https://commons.wikimedia.org/wiki/File:A.jpg",
} satisfies MajorHost;

describe("displayableHostPhoto（#1553）", () => {
  it("表示情報の揃った写真だけを返す", () => {
    expect(displayableHostPhoto(base)).toEqual({
      url: base.image_url, author: "Taro", title: "", license: "CC BY 4.0", licenseUrl: base.image_license_url, sourceUrl: base.image_source_url,
    });
    expect(displayableHostPhoto({ ...base, image_license: "" })).toBeNull();
    expect(displayableHostPhoto({ ...base, image_source_url: "" })).toBeNull();
    expect(displayableHostPhoto({ ...base, image_url: "" })).toBeNull();
    // 作者が空（パブリックドメイン等）だけでは隠さない。ライセンス URL が https でなければリンクにしない。
    expect(displayableHostPhoto({ ...base, image_author: "", image_license_url: "http://x" })).toMatchObject({ author: "", licenseUrl: "" });
    // 旧 API の応答（項目が無い）。
    const old = { ...base } as Partial<MajorHost>;
    delete old.image_license;
    delete old.image_source_url;
    expect(displayableHostPhoto(old as MajorHost)).toBeNull();
  });

  it("先読みは表示する写真だけ", () => {
    expect(displayableHostPhotoUrls([base, { ...base, image_url: "https://upload.wikimedia.org/b.jpg", image_license: "" }])).toEqual([base.image_url]);
  });

  it("T11 旧キーは辞書から消え、新しい文言に英語がある", () => {
    expect(en["写真: Wikimedia Commons"]).toBeUndefined();
    for (const key of ["写真:", "「{title}」", "（", "、表示用に切り抜き）"]) expect(en[key]).toBeDefined();
  });
});
