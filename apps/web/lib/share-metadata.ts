import type { Metadata } from "next";
import { siteDescriptionEn, siteTitleEn } from "./metadata-en";
import { siteName, siteDescription, siteTitle } from "./site";

export function shareMetadata(path: "/" | "/coaching", language: "ja" | "en", title: string, description: string): Metadata {
  const images = ["/icons/tracktalk-512.png"];
  const en = path === "/" ? "/en" : "/en/coaching";
  const english = language === "en";
  const canonical = english ? en : path;
  const socialTitle = path === "/" ? title : `${title}｜${siteName}`;

  return {
    title: path === "/" ? { absolute: title } : title,
    description,
    alternates: { canonical, languages: { ja: path, en, "x-default": path } },
    openGraph: {
      ...(path === "/" ? { type: "website" as const, siteName } : {}),
      images,
      title: socialTitle,
      description,
      url: canonical,
      locale: english ? "en_US" : "ja_JP",
      alternateLocale: [english ? "ja_JP" : "en_US"],
    },
    twitter: { card: "summary", images, title: socialTitle, description },
  };
}

export function homeMetadata(language: "ja" | "en", query?: string): Metadata {
  const english = language === "en";
  return {
    ...shareMetadata("/", language, english ? siteTitleEn : siteTitle, english ? siteDescriptionEn : siteDescription),
    ...(query?.trim() ? { robots: { index: false, follow: true } } : {}),
  };
}
