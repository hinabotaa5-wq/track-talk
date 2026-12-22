import { apiFetch, ApiRequestError } from "./api";
import type { PublicCoach } from "./types";

// 特集コーチの並び（本体 #1193）。指定の正本は API の DB で、GET /v1/coaching/featured-coaches が
// featured_order 順のプロフィール ID を返す。並び順が特集ページのスライドの回転の基準
// （初期表示は1時間ごとに交代する。本体 #1169）。
// ページ内で何度呼ばれても取得は1回だけにする（モジュール単位で結果を共有する）。
// 取得に失敗したら失敗を呼び出し側へ伝え、結果は取り置かない（再試行で取り直す。本体 #1433）。
// 特集が0人（正常な空）なら /coaching は準備中表示になる。
let cached: Promise<string[]> | null = null;
// 特集の一覧の応答に入っている各コーチの詳細（GET /v1/coaches/{id} と同じ形）。並び（ID の列）ごとに取り置く。
// これがあれば詳細を1人ずつ取りに行かない（点検 2026-12-22 M2。以前はトップの表示が2往復待ちだった）。
// 先読みと同じく次の表示で使い切る。2回目以降の表示は従来どおり詳細を取り直す（古い内容を出し続けない）。
const embedded = new Map<string, PublicCoach[]>();

type FeaturedResponse = { coach_ids: string[]; coaches?: PublicCoach[] };

function rememberEmbedded(data: FeaturedResponse): string[] {
  const ids = Array.isArray(data.coach_ids) ? data.coach_ids : [];
  if (Array.isArray(data.coaches)) embedded.set(ids.join(","), data.coaches);
  return ids;
}
let preloaded: Promise<{ ids: string[]; details: Promise<PublicCoach[] | null> } | null> | undefined;

async function fetchFeaturedCoachIDs(): Promise<string[]> {
  return rememberEmbedded(await apiFetch<FeaturedResponse>("/v1/coaching/featured-coaches"));
}

// A15: 国別掲載順。US は JST 日次スナップショットの回転順を API が返す。
// JP の既存取得 (モジュール共有キャッシュ) とは分けて毎回取り直す。
export async function loadFeaturedCoachIDsForCountry(country: "JP" | "US"): Promise<string[]> {
  return rememberEmbedded(await apiFetch<FeaturedResponse>(`/v1/coaching/featured-coaches?country=${country}`));
}

export function loadFeaturedCoachIDs(): Promise<string[]> {
  if (!cached) {
    const request: Promise<string[]> = (preloaded
      ? preloaded.then((pending) => pending?.ids ?? fetchFeaturedCoachIDs())
      : fetchFeaturedCoachIDs()
    ).catch((error) => {
      // 失敗は取り置かない。次の呼び出し（再試行）で取り直す（本体 #1433）。
      if (cached === request) cached = null;
      throw error;
    });
    cached = request;
  }
  return cached;
}

// 公開されていない（404）コーチを除き、ほかの失敗は画面側に伝える。
async function fetchFeaturedCoachDetails(ids: readonly string[]): Promise<PublicCoach[]> {
  const key = ids.join(",");
  const inline = embedded.get(key);
  if (inline) {
    embedded.delete(key);
    return [...inline];
  }
  const coaches = await Promise.all(ids.map(async (id) => {
    try {
      return await apiFetch<PublicCoach>(`/v1/coaches/${encodeURIComponent(id)}`);
    } catch (error) {
      if (error instanceof ApiRequestError && error.status === 404) return null;
      throw error;
    }
  }));
  return coaches.filter((coach) => coach !== null);
}

// ログアウトの処理中に、遷移先で必要な公開データを取り始める。
// 先読みは次の表示で使い切る。失敗時は通常の取得に戻す。
export function preloadFeaturedCoachDetails(): () => void {
  const request = (cached ?? fetchFeaturedCoachIDs())
    .then((ids) => ({ ids, details: fetchFeaturedCoachDetails(ids).catch(() => null) }))
    .catch(() => null);
  preloaded = request;
  return () => {
    if (preloaded === request) preloaded = undefined;
  };
}

export async function loadFeaturedCoachDetails(ids: readonly string[]): Promise<PublicCoach[]> {
  const key = ids.join(",");
  const inline = embedded.get(key);
  if (inline) {
    embedded.delete(key);
    preloaded = undefined;
    return [...inline];
  }
  const pending = preloaded;
  preloaded = undefined;
  if (pending) {
    const request = await pending;
    if (request && request.ids.length === ids.length && request.ids.every((id, i) => id === ids[i])) {
      const coaches = await request.details;
      if (coaches) return coaches;
    }
  }
  return fetchFeaturedCoachDetails(ids);
}
