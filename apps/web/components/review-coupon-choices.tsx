import { couponLabel, type pricedCouponOptions } from "@/lib/coaching-coupons";
import { formatDateTime } from "@/lib/format";
import { L } from "@/lib/i18n";

export function ReviewCouponChoices({ options, selected, choose, formatPrice }: {
  options: ReturnType<typeof pricedCouponOptions>;
  selected: string | null | undefined;
  choose: (id: string | null) => void;
  formatPrice: (yen: number) => string;
}) {
  return (
    <ul className="space-y-2" aria-label={L("クーポン")}>
      {options.map(({ coupon, discount, usable }) => (
        <li key={coupon.id ?? "legacy"}>
          <button
            type="button"
            disabled={!usable}
            aria-pressed={usable && selected === coupon.id}
            onClick={() => choose(coupon.id)}
            className="w-full rounded-lg border border-white/20 px-3 py-2 text-left aria-pressed:border-blue-400 disabled:opacity-50"
          >
            <span>{couponLabel(coupon)} · {L("割引額 {v0}", { v0: formatPrice(discount) })}</span>
            {coupon.expires_at ? <span className="block text-xs">{L("使うクーポンの有効期限：{v0}", { v0: formatDateTime(coupon.expires_at) })}</span> : null}
            {!usable ? <span className="block text-xs">{L("クーポンは3,000円以上の申込みで使えます")}</span> : null}
          </button>
        </li>
      ))}
    </ul>
  );
}
