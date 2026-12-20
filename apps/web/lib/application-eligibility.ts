import { isForeignCoach } from "./foreign-coach-consent";
import { L } from "./i18n";
import type { Profile } from "./types";

// 申込み可否の早期表示（本体 #2090）。
// 海外コーチへの申込みは当面、18歳以上であることが確認できる人だけ。
// 未成年（の可能性がある人）は保護者許可チェックを通しても海外コーチには
// 申し込めないため、チェックや確定の前に理由を出して止める。
// 国内コーチは従来どおり保護者許可で申し込める。13歳未満は全コーチ不可。
// 判定材料は API が profile から返す値（purchase_notice_required /
// under_13_not_allowed）で、API 側でも同じ判定で検証する。

export type ApplicationBlockReason = "under_13" | "minor_foreign_coach";

export function applicationBlockReason(
  profile: Pick<Profile, "purchase_notice_required" | "under_13_not_allowed"> | null | undefined,
  coachCountryCode: string | null | undefined,
): ApplicationBlockReason | null {
  if (profile?.under_13_not_allowed === true) return "under_13";
  if (profile?.purchase_notice_required === true && isForeignCoach(coachCountryCode)) {
    return "minor_foreign_coach";
  }
  return null;
}

export function applicationBlockMessage(reason: ApplicationBlockReason): string {
  if (reason === "under_13") return L("13歳未満の方は登録・申込みできません。");
  return L("海外のコーチへのお申し込みは、18歳以上であることが確認できる方のみです。国内のコーチには、保護者の許可を得てお申し込みいただけます。");
}

// 指定コーチが候補に入らない理由（API の coach_unavailable_reason、本体 #2090）。
// 管理者でも自己申込みは候補から外れるため、「受け付けていません」とだけ
// 出すと原因を取り違える。理由ごとに正しい文言を出す。
export type CoachUnavailableReason =
  | "self"
  | "premium_not_offered"
  | "standard_not_offered"
  | "event_not_offered"
  | "not_accepting";

export function coachUnavailableMessage(
  reason: string | null | undefined,
  plan: "standard" | "premium",
): string {
  switch (reason) {
    case "self":
      return L("ご自身のコーチアカウントには申し込めません");
    case "premium_not_offered":
      return L("このコーチはプレミアムプランを設定していません");
    case "standard_not_offered":
      return L("このコーチはスタンダードプランを設定していません");
    case "event_not_offered":
      return L("このコーチは選んだ種目を受け付けていません");
    default:
      return plan === "premium"
        ? L("このコーチは現在、プレミアムを受け付けていません")
        : L("このコーチは現在、スタンダードを受け付けていません");
  }
}

// 複数種目分の理由から、画面に出す1つを選ぶ。自己申込み・プラン未設定は
// 種目によらない理由なので、種目外・受付外より優先する。
const reasonPriority: Record<string, number> = {
  self: 4,
  premium_not_offered: 3,
  standard_not_offered: 3,
  not_accepting: 2,
  event_not_offered: 1,
};

export function pickCoachUnavailableReason(reasons: (string | null | undefined)[]): string | null {
  let best: string | null = null;
  for (const reason of reasons) {
    if (!reason) continue;
    if (best === null || (reasonPriority[reason] ?? 0) > (reasonPriority[best] ?? 0)) best = reason;
  }
  return best;
}
