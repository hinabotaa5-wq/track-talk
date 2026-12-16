import type { MetadataRoute } from "next";

export default function manifest(): MetadataRoute.Manifest {
  return {
    name: "TrackTalk",
    short_name: "TrackTalk",
    description: "Track and field form review service", // 英語固定（R-05。静的生成で言語別に出し分けられないため）
    start_url: "/coaching",
    display: "standalone",
    background_color: "#ffffff",
    theme_color: "#ffffff",
    lang: "en",
    icons: [
      { src: "/icons/tracktalk-192.png", sizes: "192x192", type: "image/png", purpose: "any" },
      { src: "/icons/tracktalk-512.png", sizes: "512x512", type: "image/png", purpose: "any" },
      { src: "/icons/tracktalk-512.png", sizes: "512x512", type: "image/png", purpose: "maskable" },
    ],
  };
}
