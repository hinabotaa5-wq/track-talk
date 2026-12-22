import { currentLocale, L } from "@/lib/i18n";
import type { PremiumKind, ReviewRequest } from "./types";

// プレミアム（本体 #1053、補足 7231984993・補足2 7231991592 の再設計）。動画をテーマごとのグループに分けて申込全体で1〜5本送り、
// コーチがグループごとの自由記入＋最後の「まとめ」で返す。制限は合計5本・5グループまで（グループごとの本数に制限なし）。
// テンプレ・本数・入力の上限は API（apps/api/internal/httpx/premium.go）と揃える。

// 新しく選べるグループのテーマのテンプレ（本体 #2053 で レース／スタート／後半／トレーニング の4枠）。全部を埋める必要はなく、
// 同じテンプレのグループを何個作ってもよい。「その他」（other）は新しく選べないが、既存の依頼の表示のためにラベルを残す。
// 「トレーニング」の内部値は既存データと DB の CHECK 制約に合わせて practice のまま。API（premium.go）と揃える。
export const premiumKinds: PremiumKind[] = ["race", "start", "second_half", "practice"];

export const premiumKindLabels: Record<PremiumKind, string> = {
  get race() { return L("レース"); },
  get start() { return L("スタート"); },
  get second_half() { return L("後半"); },
  get practice() { return L("トレーニング"); },
  get other() { return L("その他"); },
};

export const maxPremiumVideos = 5;
export const maxPremiumGroups = 5;
// 返却のグループごとの記入と、最後のまとめの上限。
export const maxPremiumSectionChars = 2000;
export const maxPremiumSummaryChars = 2000;

// グループの入力の上限。意識・目的・見てほしいことは全グループ共通で必須（本体 #1269）、タイム・風速はレースのグループの動画だけ（コンディションは本体 #1201 で入力をやめた。API の上限は休眠で残る）。
export const premiumGroupInputLimits = { title: 30, focus_note: 300 } as const;
export const premiumVideoInputLimits = { race_time: 100, wind_speed: 50 } as const;

// defaultGroupTitle は、テンプレを選んだときのテーマ名。同じ名前がもうあれば番号を付ける（返却の引用単位はテーマ名なので重ねない）。
export function defaultGroupTitle(kind: PremiumKind, taken: string[]): string {
  const base = premiumKindLabels[kind];
  if (!taken.includes(base)) return base;
  for (let n = 2; ; n++) {
    // 英語表示は「Race 2」のように間を空ける（本番点検 12/22：「Race1」と詰まって見えた）。
    const title = currentLocale() === "en" ? `${base} ${n}` : `${base}${n}`;
    if (!taken.includes(title)) return title;
  }
}

export function isPremium(request: Pick<ReviewRequest, "plan">): boolean {
  return request.plan === "premium";
}

// プレミアムの申込画面への道。コーチ一覧のプレミアムタブ・特集ページから使う。
export function premiumRequestHref(coachID: string): string {
  return `/coaching/new?plan=premium&coach=${encodeURIComponent(coachID)}&pay=card`;
}
