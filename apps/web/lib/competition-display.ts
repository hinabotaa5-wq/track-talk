import { currentLocale, englishLoaded, hasEnglish, L, localizeJaDate } from "@/lib/i18n";

// 県別の大会一覧は #549 で廃止したため、大会カードの日付とリンクの見せ方は
// 国際大会の一覧でだけ使う。
import { formatDate } from "@/lib/format";
import type { Competition, DomesticMajor } from "@/lib/types";

export function competitionDestination(competition: Competition) {
  // 新着から補った最新の要項を優先し、無ければ年間表の要項を出す。
  if (competition.guidelines_url) return { href: competition.guidelines_url, label: L("要項") };
  if (competition.link_label === "要項") return { href: competition.organizer_url, label: L("要項") };
  if (competition.link_label) {
    // 辞書に無いラベルが増えても英語表示で日本語を残さない（網羅は
    // i18n-api-coverage.test.ts が API 側のラベル一覧と照合する）。
    const label = currentLocale() === "en" && englishLoaded() && !hasEnglish(competition.link_label)
      ? L("公式サイト")
      : L(competition.link_label);
    return { href: competition.organizer_url, label };
  }
  return { href: competition.organizer_url, label: L("公式サイト") };
}

export function competitionDates(startsOn: string, endsOn: string | null) {
  const start = formatDate(startsOn);
  if (!endsOn) return start;
  const end = formatDate(endsOn);
  return start === end ? start : L("{start} 〜 {end}", { start, end });
}

// 国内主要大会の日付。日本語は API の日程表記そのまま、英語は国際大会と同じ書式（formatDate）にそろえる。
export function domesticCompetitionDates(major: Pick<DomesticMajor, "starts_on" | "ends_on" | "schedule_label">) {
  if (currentLocale() === "en" && englishLoaded()) return competitionDates(major.starts_on, major.ends_on);
  return localizeJaDate(major.schedule_label);
}

// 国内主要大会の英語名（英語化 R-07）。大会は slug が固定（API domestic_majors.go の
// DomesticMeets）なので、英語名はここで持つ。slug が増えたらここにも足すこと
// （competition-display.test.ts が API 側の slug 一覧と照合する）。
export const domesticMajorNameEn: Record<string, string> = {
  "nissin-cup": "Nissin Foods Cup National Elementary School Athletics Championships",
  "zenchu": "All-Japan Junior High School Athletics Championships",
  "junior-u16-u18": "U18 / U16 Japan Athletics Championships",
  "junior-u20": "U20 Japan Athletics Championships",
  "interhigh": "National High School Athletics Championships (Inter-High)",
  "incare-hokkaido": "Hokkaido Intercollegiate Athletics Championships",
  "incare-tohoku": "Tohoku Intercollegiate Athletics Championships",
  "incare-kanto": "Kanto Intercollegiate Athletics Championships",
  "incare-hokushinetsu": "Hokushinetsu Intercollegiate Athletics Championships",
  "incare-tokai": "Tokai Intercollegiate Athletics Championships",
  "incare-kansai": "Kansai Intercollegiate Athletics Championships",
  "incare-chushikoku": "Chushikoku Intercollegiate Athletics Championships",
  "incare-kyushu": "Kyushu Intercollegiate Athletics Championships",
  "nihon-incare": "Japan Intercollegiate Athletics Championships",
  "nihon-championships": "Japan Athletics Championships",
  "jitsugyodan": "All-Japan Corporate Athletics Championships",
  "izumo-ekiden": "Izumo All-Japan University Ekiden",
  "univ-women-ekiden": "All-Japan University Women's Ekiden",
  "univ-ekiden": "All-Japan University Ekiden",
  "queens-ekiden": "All-Japan Corporate Women's Ekiden (Queens Ekiden)",
  "junior-high-ekiden": "National Junior High School Ekiden",
  "high-school-ekiden": "National High School Ekiden",
  "fukuoka-marathon": "Fukuoka International Marathon",
  "fujisan-ekiden": "All-Japan University Women's Selection Ekiden (Fujisan Ekiden)",
  "new-year-ekiden": "All-Japan Corporate Ekiden (New Year Ekiden)",
  "prefectural-women-ekiden": "National Prefectural Women's Ekiden",
  "prefectural-men-ekiden": "National Prefectural Men's Ekiden",
  "osaka-women-marathon": "Osaka International Women's Marathon",
  "beppu-oita-marathon": "Beppu-Oita Mainichi Marathon",
  "osaka-marathon": "Osaka Marathon",
  "tokyo-marathon": "Tokyo Marathon",
  "nagoya-women-marathon": "Nagoya Women's Marathon",
};

const japaneseText = /[぀-ヿ㐀-鿿]/;

// 英語表示の大会名・会場。英語名が無い大会は日本語名を出さず一般名にし、
// 日本語の会場・開催地は出さない（R-07）。
export function domesticMajorName(major: Pick<DomesticMajor, "slug" | "name" | "country">): string {
  if (major.country === "us" || currentLocale() !== "en") return major.name;
  return domesticMajorNameEn[major.slug] ?? "Major domestic meet in Japan";
}

export function domesticMajorVenue(major: Pick<DomesticMajor, "venue" | "country">): string {
  if (major.country === "jp" && currentLocale() === "en" && japaneseText.test(major.venue)) return "";
  return major.venue;
}

export function competitionName(competition: Pick<Competition, "name" | "name_en">): string {
  if (currentLocale() !== "en") return competition.name;
  if (competition.name_en) return competition.name_en;
  return japaneseText.test(competition.name) ? "International competition" : competition.name;
}

export function competitionLocation(competition: Pick<Competition, "location" | "location_en">): string {
  if (currentLocale() !== "en") return competition.location;
  if (competition.location_en) return competition.location_en;
  return japaneseText.test(competition.location) ? "" : competition.location;
}
