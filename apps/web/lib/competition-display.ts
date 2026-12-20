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

// 世界陸上・オリンピックの開催国の英語名（#2099）。開催国は日本語 Wikipedia の
// 取り込み値しか無く（API に英語名の項目が無い）、英語表示では詳細から行ごと
// 消えていたため、写真クレジットの都市名でしか場所が分からなかった。
// 国内主要大会の英語名（domesticMajorNameEn）と同じく、英語名はここで持つ。
// 新しい開催国が決まったらここにも足すこと。辞書に無い日本語の国名は、
// 英語表示で日本語を残さない（R-07）ため行ごと出さない。
// 国旗の alt 由来の正式名（中華人民共和国・アメリカ合衆国など）も引けるようにする。
export const majorHostCountryEn: Record<string, string> = {
  "日本": "Japan",
  "中国": "China",
  "中華人民共和国": "China",
  "ケニア": "Kenya",
  "ドイツ": "Germany",
  "アメリカ": "United States",
  "アメリカ合衆国": "United States",
  "米国": "United States",
  "オーストラリア": "Australia",
  "フランス": "France",
  "イギリス": "United Kingdom",
  "英国": "United Kingdom",
  "グレートブリテン及び北アイルランド連合王国": "United Kingdom",
  "カタール": "Qatar",
  "ハンガリー": "Hungary",
  "スペイン": "Spain",
  "イタリア": "Italy",
  "カナダ": "Canada",
  "ブラジル": "Brazil",
  "メキシコ": "Mexico",
  "韓国": "South Korea",
  "大韓民国": "South Korea",
  "ロシア": "Russia",
  "ロシア連邦": "Russia",
  "フィンランド": "Finland",
  "スウェーデン": "Sweden",
  "ノルウェー": "Norway",
  "デンマーク": "Denmark",
  "オランダ": "Netherlands",
  "ベルギー": "Belgium",
  "スイス": "Switzerland",
  "オーストリア": "Austria",
  "ポーランド": "Poland",
  "チェコ": "Czechia",
  "ギリシャ": "Greece",
  "トルコ": "Turkey",
  "南アフリカ": "South Africa",
  "南アフリカ共和国": "South Africa",
  "モロッコ": "Morocco",
  "エジプト": "Egypt",
  "ナイジェリア": "Nigeria",
  "エチオピア": "Ethiopia",
  "インド": "India",
  "インドネシア": "Indonesia",
  "タイ": "Thailand",
  "ベトナム": "Vietnam",
  "マレーシア": "Malaysia",
  "シンガポール": "Singapore",
  "フィリピン": "Philippines",
  "台湾": "Taiwan",
  "ニュージーランド": "New Zealand",
  "アルゼンチン": "Argentina",
  "チリ": "Chile",
  "ペルー": "Peru",
  "コロンビア": "Colombia",
  "ジャマイカ": "Jamaica",
  "バハマ": "Bahamas",
  "キューバ": "Cuba",
  "アイルランド": "Ireland",
  "ポルトガル": "Portugal",
  "クロアチア": "Croatia",
  "セルビア": "Serbia",
  "ウクライナ": "Ukraine",
  "ルーマニア": "Romania",
  "ブルガリア": "Bulgaria",
  "スロベニア": "Slovenia",
  "スロバキア": "Slovakia",
  "エストニア": "Estonia",
  "ラトビア": "Latvia",
  "リトアニア": "Lithuania",
  "アイスランド": "Iceland",
  "カザフスタン": "Kazakhstan",
  "ウズベキスタン": "Uzbekistan",
  "サウジアラビア": "Saudi Arabia",
  "アラブ首長国連邦": "United Arab Emirates",
  "イスラエル": "Israel",
  "イラン": "Iran",
  "バーレーン": "Bahrain",
  "オマーン": "Oman",
  "クウェート": "Kuwait",
};

// 開催国の表示名。空・不明（辞書に無い日本語名を英語表示する場合）は空を返し、
// 呼び出し側は行ごと出さない。すでに英語などの非日本語名はそのまま出す。
export function majorHostCountry(country: string): string {
  const name = country.trim();
  if (!name) return "";
  if (currentLocale() !== "en") return name;
  return majorHostCountryEn[name] ?? (japaneseText.test(name) ? "" : name);
}
