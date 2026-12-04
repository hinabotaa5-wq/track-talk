import { apiFetch } from "./api";

// 特集コーチの並び（本体 #1193）。指定の正本は API の DB で、GET /v1/coaching/featured-coaches が
// featured_order 順のプロフィール ID を返す。並び順が特集ページのスライドの回転の基準
// （初期表示は1時間ごとに交代する。本体 #1169）。
// ページ内で何度呼ばれても取得は1回だけにする（モジュール単位で結果を共有する）。
// 取得に失敗したら空の並びとして扱う（一覧表示に倒す。コーチ一覧のデータ自体は API のゲートで
// 守られるため、特集外コーチが一覧に出ることはない）。
let cached: Promise<string[]> | null = null;

export function loadFeaturedCoachIDs(): Promise<string[]> {
  if (!cached) {
    cached = apiFetch<{ coach_ids: string[] }>("/v1/coaching/featured-coaches")
      .then((d) => (Array.isArray(d.coach_ids) ? d.coach_ids : []))
      .catch(() => []);
  }
  return cached;
}
