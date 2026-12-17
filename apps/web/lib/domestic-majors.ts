import { rememberImport, type ImportInfo } from "./import-freshness";
import { currentLocale, L } from "./i18n";
import { apiFetch } from "./api";
import type { DomesticMajor } from "./types";

type DomesticCategory = DomesticMajor["category"];

export type DomesticMeet = { slug: string; label: string; category: DomesticCategory };

// Every meet the importer looks for. A meet with no edition in the season is listed as 日程未定.
const DOMESTIC_MEETS: DomesticMeet[] = [
  { slug: "nissin-cup", get label() { return L("日清食品カップ 全国小学生陸上競技交流大会"); }, category: "youth" },
  { slug: "zenchu", get label() { return L("全日本中学校陸上競技選手権大会"); }, category: "youth" },
  { slug: "interhigh", get label() { return L("全国高等学校陸上競技対校選手権大会(インターハイ)"); }, category: "youth" },
  { slug: "junior-u16-u18", get label() { return L("ジュニアオリンピック U16・U18"); }, category: "youth" },
  { slug: "junior-u20", get label() { return L("ジュニアオリンピック U20"); }, category: "youth" },
  { slug: "incare-hokkaido", get label() { return L("北海道学生陸上競技対校選手権大会"); }, category: "student" },
  { slug: "incare-tohoku", get label() { return L("東北学生陸上競技対校選手権大会"); }, category: "student" },
  { slug: "incare-kanto", get label() { return L("関東学生陸上競技対校選手権大会"); }, category: "student" },
  { slug: "incare-hokushinetsu", get label() { return L("北信越学生陸上競技対校選手権大会"); }, category: "student" },
  { slug: "incare-tokai", get label() { return L("東海学生陸上競技対校選手権大会"); }, category: "student" },
  { slug: "incare-kansai", get label() { return L("関西学生陸上競技対校選手権大会"); }, category: "student" },
  { slug: "incare-chushikoku", get label() { return L("中国四国学生陸上競技対校選手権大会"); }, category: "student" },
  { slug: "incare-kyushu", get label() { return L("九州学生陸上競技対校選手権大会"); }, category: "student" },
  { slug: "nihon-incare", get label() { return L("日本学生陸上競技対校選手権大会(全日本インカレ)"); }, category: "student" },
  { slug: "nihon-championships", get label() { return L("日本陸上競技選手権大会"); }, category: "open" },
  { slug: "jitsugyodan", get label() { return L("全日本実業団対抗陸上競技選手権大会"); }, category: "open" },
  { slug: "izumo-ekiden", get label() { return L("出雲全日本大学選抜駅伝競走"); }, category: "distance" },
  { slug: "univ-women-ekiden", get label() { return L("全日本大学女子駅伝対校選手権大会"); }, category: "distance" },
  { slug: "univ-ekiden", get label() { return L("全日本大学駅伝対校選手権大会"); }, category: "distance" },
  { slug: "queens-ekiden", get label() { return L("全日本実業団対抗女子駅伝競走大会(クイーンズ駅伝)"); }, category: "distance" },
  { slug: "junior-high-ekiden", get label() { return L("全国中学駅伝大会"); }, category: "distance" },
  { slug: "high-school-ekiden", get label() { return L("全国高等学校駅伝競走大会"); }, category: "distance" },
  { slug: "fukuoka-marathon", get label() { return L("福岡国際マラソン"); }, category: "distance" },
  { slug: "fujisan-ekiden", get label() { return L("全日本大学女子選抜駅伝競走(富士山女子駅伝)"); }, category: "distance" },
  { slug: "new-year-ekiden", get label() { return L("全日本実業団対抗駅伝競走大会(ニューイヤー駅伝)"); }, category: "distance" },
  { slug: "prefectural-women-ekiden", get label() { return L("全国都道府県対抗女子駅伝競走大会"); }, category: "distance" },
  { slug: "prefectural-men-ekiden", get label() { return L("全国都道府県対抗男子駅伝競走大会"); }, category: "distance" },
  { slug: "osaka-women-marathon", get label() { return L("大阪国際女子マラソン"); }, category: "distance" },
  { slug: "beppu-oita-marathon", get label() { return L("別府大分毎日マラソン"); }, category: "distance" },
  { slug: "osaka-marathon", get label() { return L("大阪マラソン"); }, category: "distance" },
  { slug: "tokyo-marathon", get label() { return L("東京マラソン"); }, category: "distance" },
  { slug: "nagoya-women-marathon", get label() { return L("名古屋ウィメンズマラソン"); }, category: "distance" },
];

const US_MEETS: DomesticMeet[] = [
  { slug: "us-usa-indoor", label: "USA Track & Field Indoor Championships", category: "open" },
  { slug: "us-usa-outdoor", label: "USA Track & Field Outdoor Championships", category: "open" },
  { slug: "us-usatf-u20", label: "USATF U20 Championships", category: "youth" },
  { slug: "us-usatf-junior-olympic", label: "USATF Junior Olympic Track & Field Championships", category: "youth" },
  { slug: "us-usatf-masters-indoor", label: "USATF Masters Indoor Championships", category: "open" },
  { slug: "us-usatf-masters-outdoor", label: "USATF Masters Outdoor Championships", category: "open" },
  { slug: "us-usatf-cross-country", label: "USATF Cross Country Championships", category: "distance" },
  { slug: "us-usatf-marathon", label: "USATF Marathon Championships", category: "distance" },
  { slug: "us-ncaa-indoor", label: "NCAA Division I Indoor Track and Field Championships", category: "student" },
  { slug: "us-ncaa-outdoor", label: "NCAA Division I Outdoor Track and Field Championships", category: "student" },
  { slug: "us-ncaa-cross-country", label: "NCAA Division I Cross Country Championships", category: "student" },
  { slug: "us-penn-relays", label: "Penn Relays", category: "student" },
  { slug: "us-drake-relays", label: "Drake Relays", category: "student" },
  { slug: "us-texas-relays", label: "Clyde Littlefield Texas Relays", category: "student" },
  { slug: "us-millrose-games", label: "Millrose Games", category: "open" },
  { slug: "us-prefontaine-classic", label: "Prefontaine Classic", category: "open" },
  { slug: "us-boston-marathon", label: "Boston Marathon", category: "distance" },
  { slug: "us-chicago-marathon", label: "Chicago Marathon", category: "distance" },
  { slug: "us-nyc-marathon", label: "New York City Marathon", category: "distance" },
  { slug: "us-nike-outdoor-nationals", label: "Nike Outdoor Nationals", category: "youth" },
  { slug: "us-new-balance-nationals-indoor", label: "New Balance Nationals Indoor", category: "youth" },
];

type Country = DomesticMajor["country"];

export function majorCountry(): Country {
  return currentLocale() === "en" ? "us" : "jp";
}

export function undecidedDomesticMeets(majors: DomesticMajor[], country = majorCountry()) {
  const scheduled = new Set(majors.map((major) => major.slug));
  const meets = country === "us" ? US_MEETS : DOMESTIC_MEETS;
  return meets.filter((meet) => !scheduled.has(meet.slug));
}

type MajorCache = {
  majors: DomesticMajor[] | null;
  request: Promise<DomesticMajor[]> | null;
};

function emptyCache(): MajorCache {
  return { majors: null, request: null };
}

const caches = { jp: emptyCache(), us: emptyCache() };

export function peekDomesticMajors(country = majorCountry()) {
  return caches[country].majors;
}

export function clearDomesticMajors() {
  // 国ごとに世代を入れ替える。進行中の読み込みが書き込めるのは旧世代だけ。
  caches.jp = emptyCache();
  caches.us = emptyCache();
}

export function loadDomesticMajors(country = majorCountry()) {
  const cache = caches[country];
  if (cache.majors) return Promise.resolve(cache.majors);
  if (!cache.request) {
    cache.request = apiFetch<ImportInfo & { majors: DomesticMajor[] }>(`/v1/domestic-majors?country=${country}`)
      .then((data) => {
        const majors = data.majors ?? [];
        // 一括デプロイの切り替わりに旧APIが国指定を無視しても日本分を英語画面に出さない。
        if (majors.some((m) => (m.country ?? "jp") !== country)) throw new Error("Unexpected meet country");
        rememberImport(majors, data);
        cache.majors = majors;
        return majors;
      })
      .catch((err) => {
        cache.request = null;
        throw err;
      });
  }
  return cache.request;
}
