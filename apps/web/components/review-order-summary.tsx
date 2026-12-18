import { L } from "@/lib/i18n";
import { formatYen } from "@/lib/format";
import type { ReviewRequest } from "@/lib/types";

// 依頼の支払額・支払状態を1行ずつ再掲する（穴調査 13-3）。コーチ名は回答の見出しにだけ出す既存の決まり（本体 #984）を守り、ここには出さない。申込後や決済から戻ったときに、
// 何の支払いかを画面で確かめられるようにする。値は API の依頼（作成時に固定した価格）をそのまま出す。
export function ReviewOrderSummary({ request }: { request: ReviewRequest }) {
  const paidStatus = request.payment?.status === "authorized" || request.payment?.status === "captured";
  const price = request.cash_price_yen ?? request.base_price_yen;
  return (
    <div data-testid="review-order-summary" className="space-y-0.5 text-sm text-slate-300">
      {typeof price === "number" && !request.use_tickets ? (
        <p>
          {L("お支払い額: {v0}（税込）", { v0: formatYen(price) })}
          {request.coupon_discount_yen ? L("（クーポンで{v0}引き）", { v0: formatYen(request.coupon_discount_yen) }) : null}
        </p>
      ) : null}
      <p>{L("お支払い: {v0}", { v0: paidStatus ? L("済み") : request.status === "awaiting_payment" ? L("まだです") : request.payment ? L("取り消し・返金済み") : L("なし") })}</p>
    </div>
  );
}
