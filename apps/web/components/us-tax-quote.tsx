"use client";

import { useEffect, useRef, useState } from "react";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { L } from "@/lib/i18n";
import { registrationStates } from "@/lib/registration-residence";
import { usTaxQuoteErrorMessage } from "@/lib/us-copy";
import {
  usBillingAddressComplete,
  type UsBillingAddress,
  type UsConfirmedTaxQuote,
  type UsTaxQuote,
} from "@/lib/us-tax-quote";
import { Input } from "@/components/ui/input";

// 米国購入の確認画面で請求先住所（州を含む）を入力し、サーバの
// sales tax 見積り（P/C/T/A）を取得する（US配線 A07）。
// 販売停止州・未確定州ではサーバが明示エラーを返し、ここで購入できない
// 旨を表示して quote を null のままにする（確定ボタンは親が無効化する）。
// 住所は見積りのためだけに送り、この画面では保存しない。
export function UsTaxQuoteForm({
  token,
  plan,
  coachID,
  useCoupon,
  referralCode,
  initialState,
  disabled,
  onQuoteChange,
}: {
  token: string | null;
  plan: "standard" | "premium";
  coachID: string;
  useCoupon: boolean;
  referralCode?: string;
  initialState: string;
  disabled?: boolean;
  onQuoteChange: (quote: UsConfirmedTaxQuote | null) => void;
}) {
  const [fields, setFields] = useState({ name: "", line1: "", city: "", zip: "" });
  // 州欄を触るまでは申告州を初期値にする（後から届いても追随する）。
  const [stateOverride, setStateOverride] = useState<string | null>(null);
  const address: UsBillingAddress = { ...fields, state: stateOverride ?? initialState };
  const [result, setResult] = useState<{ key: string; errorCode: string; reasons?: string[] } | null>(null);
  const onQuoteChangeRef = useRef(onQuoteChange);
  useEffect(() => {
    onQuoteChangeRef.current = onQuoteChange;
  }, [onQuoteChange]);

  const complete = usBillingAddressComplete(address);
  const requestKey = complete && token && coachID
    ? JSON.stringify([plan, coachID, useCoupon, referralCode ?? "", address])
    : "";
  const loading = requestKey !== "" && result?.key !== requestKey;
  const errorCode = result?.key === requestKey && requestKey !== "" ? result.errorCode : "";

  useEffect(() => {
    // 条件が変わったら古い見積りを確定に使わせない。
    onQuoteChangeRef.current(null);
    if (!requestKey || !token) return;
    let cancelled = false;
    const timer = setTimeout(() => {
      apiFetch<UsTaxQuote>("/v1/coaching/us-tax-quote", {
        method: "POST",
        token,
        body: JSON.stringify({
          plan,
          requested_coach_id: coachID,
          use_coupon: useCoupon,
          referral_code: referralCode ?? "",
          referral_discount: !useCoupon && !!referralCode?.trim(),
          billing_address: { ...address, country: "US" },
        }),
      })
        .then((quote) => {
          if (cancelled) return;
          setResult({ key: requestKey, errorCode: "" });
          onQuoteChangeRef.current(quote.purchasable ? { ...quote, billing_address: address } : null);
        })
        .catch((err: unknown) => {
          if (cancelled) return;
          onQuoteChangeRef.current(null);
          setResult({
            key: requestKey,
            errorCode: err instanceof ApiRequestError ? err.code : "unknown",
            reasons: err instanceof ApiRequestError ? err.reasons : undefined,
          });
        });
    }, 300);
    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
    // address は requestKey に含まれるため、依存は requestKey で足りる。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [coachID, plan, referralCode, requestKey, token, useCoupon]);

  function changeAddress(name: keyof typeof fields, value: string) {
    onQuoteChange(null);
    setFields((previous) => ({ ...previous, [name]: value }));
  }

  const field = "block space-y-1 text-sm";
  return (
    <fieldset disabled={disabled} className="space-y-3" data-testid="us-tax-quote-form">
      <legend className="text-sm font-semibold">{L("請求先住所")}</legend>
      <p className="text-xs text-slate-300">
        {L("税額は請求先住所の州で決まります。住所を入力すると、価格・クーポン・税・総額が表示されます。")}
      </p>
      <label className={field}>
        <span>{L("氏名")}</span>
        <Input
          name="billing_name"
          autoComplete="name"
          value={fields.name}
          onChange={(e) => changeAddress("name", e.target.value)}
          aria-required
        />
      </label>
      <label className={field}>
        <span>{L("住所")}</span>
        <Input
          name="billing_line1"
          autoComplete="street-address"
          value={fields.line1}
          onChange={(e) => changeAddress("line1", e.target.value)}
          aria-required
        />
      </label>
      <label className={field}>
        <span>{L("市区町村")}</span>
        <Input
          name="billing_city"
          autoComplete="address-level2"
          value={fields.city}
          onChange={(e) => changeAddress("city", e.target.value)}
          aria-required
        />
      </label>
      <label className={field}>
        <span>{L("州")}</span>
        <select
          name="billing_state"
          autoComplete="address-level1"
          className="block w-full rounded-md border border-white/20 bg-slate-900 px-3 py-2"
          value={address.state}
          onChange={(e) => {
            onQuoteChange(null);
            setStateOverride(e.target.value);
          }}
          aria-required
        >
          <option value="">{L("選んでください")}</option>
          {registrationStates.map(([code, name]) => (
            <option key={code} value={code}>{name}</option>
          ))}
        </select>
      </label>
      <label className={field}>
        <span>{L("ZIPコード")}</span>
        <Input
          name="billing_zip"
          autoComplete="postal-code"
          inputMode="numeric"
          value={fields.zip}
          onChange={(e) => changeAddress("zip", e.target.value)}
          aria-required
        />
      </label>
      {loading ? (
        <p role="status" className="text-xs text-slate-300">{L("税額を計算しています")}</p>
      ) : null}
      {errorCode ? (
        <p role="alert" className="text-sm text-red-400" data-testid="us-tax-quote-error">
          {usTaxQuoteErrorMessage(errorCode, result?.reasons)}
        </p>
      ) : null}
    </fieldset>
  );
}
