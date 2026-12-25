import { L } from "@/lib/i18n";
import { formatYen } from "@/lib/format";
import { formatUsdCents } from "@/lib/us-tax-quote";
import type { ReviewRequest, ReviewUsdPayment } from "@/lib/types";

// 米国（ドル払い）の依頼の支払い状態（本体 #2487）。ドルの支払いは支払い時に確定し、仮押さえはない。
function usdPaymentLabel(p: ReviewUsdPayment): string {
  switch (p.status) {
    case "refunded": return L("返金済み");
    case "partially_refunded": return L("一部返金済み");
    case "refund_pending": return L("返金手続き中");
    default: return L("支払い済み");
  }
}

// 割引の注記（本体 #2492）。紹介コードの20%引きは購入画面・確認画面と同じ「紹介コード割引（20%OFF）」、
// クーポンは従来どおり。種類の記録が無い古い依頼は、どちらとも断定せず「割引」とだけ書く。
function discountNote(kind: ReviewRequest["discount_kind"], amount: string): string {
  if (kind === "referral_code") return L("（紹介コード割引（20%OFF）で{v0}引き）", { v0: amount });
  if (kind === "coupon") return L("（クーポンで{v0}引き）", { v0: amount });
  return L("（割引{v0}）", { v0: amount });
}

// 依頼の支払額・支払状態を1行ずつ再掲する（穴調査 13-3）。コーチ名は回答の見出しにだけ出す既存の決まり（本体 #984）を守り、ここには出さない。申込後や決済から戻ったときに、
// 何の支払いかを画面で確かめられるようにする。値は API の依頼（作成時に固定した価格）をそのまま出す。
export function ReviewOrderSummary({ request }: { request: ReviewRequest }) {
  // 米国の依頼は、実際に請求したドルの税込み総額と割引を出す。円の金額（コーチの日本向け価格）と
  // 「お支払い: なし」は出さない（本体 #2487）。通貨は依頼の通貨で決め、表示言語では切り替えない。
  const usd = request.usd_payment;
  if (usd) {
    return (
      <div data-testid="review-order-summary" className="space-y-0.5 text-sm text-slate-300">
        <p>
          <span className="[word-break:keep-all]">{L("お支払い額: {v0}（税込）", { v0: formatUsdCents(usd.total_cents) })}</span>
          {usd.discount_cents > 0
            ? usd.discount_kind === "referral_code"
              ? L("（紹介コード割引（20%OFF）で{v0}引き）", { v0: formatUsdCents(usd.discount_cents) })
              : L("（クーポンで{v0}引き）", { v0: formatUsdCents(usd.discount_cents) })
            : null}
        </p>
        <p>{L("お支払い: {v0}", { v0: usdPaymentLabel(usd) })}</p>
      </div>
    );
  }
  // 仮押さえ（authorized）と確定（captured）を分けて出す（本体 #2282。どちらも「済み」だと
  // 着手前キャンセル可の説明と合わなかった）。
  const paymentLabel = request.payment?.status === "authorized"
    ? L("仮押さえ中（回答が返った時に確定）")
    : request.payment?.status === "captured"
      ? L("確定済み")
      : request.status === "awaiting_payment" ? L("まだです") : request.payment ? L("取り消し・返金済み") : L("なし");
  const price = request.cash_price_yen ?? request.base_price_yen;
  return (
    <div data-testid="review-order-summary" className="space-y-0.5 text-sm text-slate-300">
      {typeof price === "number" && !request.use_tickets ? (
        <p>
          <span className="[word-break:keep-all]">{L("お支払い額: {v0}（税込）", { v0: formatYen(price) })}</span>
          {request.coupon_discount_yen ? discountNote(request.discount_kind, formatYen(request.coupon_discount_yen)) : null}
        </p>
      ) : null}
      <p>{L("お支払い: {v0}", { v0: paymentLabel })}</p>
    </div>
  );
}
