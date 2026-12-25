import { L } from "@/lib/i18n";
import { formatYen } from "@/lib/format";
import { formatBasePrice } from "@/lib/base-price";
import type { ReviewRequest } from "@/lib/types";

// コーチに見せる「この依頼の報酬」（本体 #2487）。円の依頼は従来どおり円価格×70%（coach_reward_yen）。
// ドルの依頼は円の額を出さず、ドル建ての報酬記録の額（coach_reward）を出す。記録がまだ無い依頼は
// 見込み額を出さず、別途確定することだけを書く。
export function coachRewardText(request: Pick<ReviewRequest, "coach_reward_yen" | "coach_reward" | "usd_order">): string | null {
  if (request.usd_order) {
    return request.coach_reward
      ? formatBasePrice({ currency: request.coach_reward.currency, amount_minor: request.coach_reward.amount_minor })
      : L("ドル建てで別途確定します");
  }
  return typeof request.coach_reward_yen === "number" ? formatYen(request.coach_reward_yen) : null;
}

export function CoachRewardLine({ request, className }: { request: Pick<ReviewRequest, "coach_reward_yen" | "coach_reward" | "usd_order">; className: string }) {
  const text = coachRewardText(request);
  if (text === null) return null;
  return <p className={className}>{L("この依頼の報酬")}: {text}</p>;
}
