import { expect, it } from "vitest";
import { en } from "@/lib/i18n-en";
import { metadataDescriptionEn, siteDescriptionEn } from "@/lib/metadata-en";
import { coachingDescription, siteDescription, siteTitle } from "@/lib/site";
import { generateMetadata as home } from "./(home)/page";
import EnglishHome, { generateMetadata as englishHome } from "./en/page";
import Coaching, { metadata as coaching } from "./coaching/page";
import EnglishCoaching, { metadata as englishCoaching } from "./en/coaching/page";

it("uses coaching for both English routes and keeps search indexing rules", async () => {
  expect(EnglishHome).toBe(Coaching);
  expect(EnglishCoaching).toBe(Coaching);
  for (const generate of [home, englishHome]) {
    expect((await generate({ searchParams: Promise.resolve({ q: " run " }) })).robots).toEqual({ index: false, follow: true });
    expect((await generate({ searchParams: Promise.resolve({ q: " " }) })).robots).toBeUndefined();
  }
});

it("pairs each canonical URL with the translated social metadata", async () => {
  const props = { searchParams: Promise.resolve({}) };
  const homeTitle = "TrackTalk | " + en[siteTitle.split("｜")[1]];
  const reviewTitle = en[String(coaching.title)];
  for (const [metadata, ja, english, translated, title, description] of [
    [await home(props), "/", "/en", false, siteTitle, siteDescription],
    [await englishHome(props), "/", "/en", true, homeTitle, siteDescriptionEn],
    [englishCoaching, "/coaching", "/en/coaching", true, reviewTitle, metadataDescriptionEn[coachingDescription]],
  ] as const) {
    expect(description).toBeTruthy();
    expect(metadata.title).toEqual(ja === "/" ? { absolute: title } : title);
    expect(metadata.description).toBe(description);
    const canonical = translated ? english : ja;
    expect(metadata.alternates).toEqual({ canonical, languages: { ja, en: english, "x-default": ja } });
    const social = { title: ja === "/" ? title : title + "｜TrackTalk", description };
    expect(metadata.openGraph).toMatchObject({
      ...social, url: canonical, locale: translated ? "en_US" : "ja_JP",
      alternateLocale: [translated ? "ja_JP" : "en_US"],
    });
    expect(metadata.twitter).toEqual({ ...social, card: "summary" });
  }
});
