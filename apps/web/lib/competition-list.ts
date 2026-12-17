import { rememberImport, type ImportInfo } from "./import-freshness";
import { L } from "@/lib/i18n";
import { apiFetch } from "@/lib/api";
import type { Competition } from "@/lib/types";

const freshForMs = 5 * 60 * 1000;
const listError = "大会一覧を取得できませんでした。";

type CompetitionList = {
  items: Competition[];
  error: string;
  at: number;
};

const cache = new Map<string, CompetitionList>();
const inflight = new Map<string, Promise<CompetitionList>>();
// 消したあとに、消す前に始めた読み込みが古い一覧を書き戻さないよう、消すたびに進める。
let generation = 0;

// month が 0 ならシーズン全体。
function competitionCacheKey(prefecture: string, month: number) {
  return `${prefecture}:${month || "season"}`;
}

export function readCompetitions(prefecture: string, month: number) {
  return cache.get(competitionCacheKey(prefecture, month));
}

export function clearCompetitions() {
  generation++;
  cache.clear();
  inflight.clear();
}

// 大会の日程はログインなしで読める。
export function loadCompetitions(prefecture: string, month: number) {
  const key = competitionCacheKey(prefecture, month);
  const hit = cache.get(key);
  if (hit && Date.now() - hit.at < freshForMs) return Promise.resolve(hit);

  const pending = inflight.get(key);
  if (pending) return pending;

  const startedAt = generation;
  const query = month ? `prefecture=${prefecture}&month=${month}` : `prefecture=${prefecture}`;
  const request = apiFetch<ImportInfo & { competitions: Competition[] }>(`/v1/competitions?${query}`)
    .then((data) => {
      const items = data.competitions ?? [];
      rememberImport(items, data);
      const entry = { items, error: "", at: Date.now() };
      if (startedAt === generation) cache.set(key, entry);
      return entry;
    })
    .catch(() => {
      const previous = cache.get(key);
      if (previous && !previous.error) return previous;
      return { items: [] as Competition[], error: L(listError), at: 0 };
    })
    .finally(() => {
      if (inflight.get(key) === request) inflight.delete(key);
    });

  inflight.set(key, request);
  return request;
}
