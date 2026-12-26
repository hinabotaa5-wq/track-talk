"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import { apiFetch } from "@/lib/api";
import { currentLocale, englishLoaded, L } from "@/lib/i18n";
import { priceDisplayCountry } from "@/lib/base-price";
import { usLegalVersions } from "@/lib/us-legal";

// 米国居住者向けの同意チェック（US配線 A03）。US 規約・プライバシーと
// CHDPP（消費者健康データプライバシーポリシー）は別々のチェックで同意を取る。
export function UsLegalConsentCheckboxes({
  termsPrivacyChecked,
  healthChecked,
  onTermsPrivacyChange,
  onHealthChange,
  disabled,
  showHealthConsent = true,
  fromRegister = false,
}: {
  termsPrivacyChecked: boolean;
  healthChecked: boolean;
  onTermsPrivacyChange: (checked: boolean) => void;
  onHealthChange: (checked: boolean) => void;
  disabled?: boolean;
  // 健康データ同意は WA/NV 居住者向け。登録画面では州で出し分ける（#1837）。
  // 既定は従来どおり表示し、同意画面・申込画面の挙動は変えない。
  showHealthConsent?: boolean;
  // 新規登録から開いた規約系ページでは下のメニューを出さない（#2551 修正6）。
  fromRegister?: boolean;
}) {
  const from = fromRegister ? "?from=register" : "";
  return (
    <div className="space-y-2">
      <label className="flex cursor-pointer items-start gap-2 text-sm">
        <input
          type="checkbox"
          className="mt-1 size-4 shrink-0 accent-blue-600"
          checked={termsPrivacyChecked}
          disabled={disabled}
          onChange={(e) => onTermsPrivacyChange(e.target.checked)}
        />
        <span>
          <Link href={`/legal/us-terms${from}`} className="text-blue-400 underline">{L("米国向け利用規約")}</Link>
          {L("と")}
          <Link href={`/legal/us-privacy${from}`} className="text-blue-400 underline">{L("米国向けプライバシーポリシー")}</Link>
          {L("に同意する")}
        </span>
      </label>
      {showHealthConsent ? (
      <label className="flex cursor-pointer items-start gap-2 text-sm">
        <input
          type="checkbox"
          className="mt-1 size-4 shrink-0 accent-blue-600"
          checked={healthChecked}
          disabled={disabled}
          onChange={(e) => onHealthChange(e.target.checked)}
        />
        <span>
          <Link href={`/legal/consumer-health-data-privacy${from}`} className="text-blue-400 underline">{L("消費者健康データプライバシーポリシー")}</Link>
          {L("に同意する")}
        </span>
      </label>
      ) : null}
    </div>
  );
}

// 申告居住国・州。取得できるまでは空文字で、米国向け同意チェックは
// 出さない（サーバ側でも未同意の購入は止める）。
export function useResidence(token: string | null): { country: string; state: string; purchaseReason: string; purchaseAvailableAt: string; loaded: boolean } {
  const [residence, setResidence] = useState<{ token: string; country: string; state: string; purchaseReason: string; purchaseAvailableAt: string; loaded: boolean }>();
  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    apiFetch<{ country: string; state: string; purchase_reason?: string; purchase_available_at?: string }>("/v1/me/residence", { token })
      .then((data) => {
        if (!cancelled) setResidence({ token, country: data.country ?? "", state: data.state ?? "", purchaseReason: data.purchase_reason ?? "", purchaseAvailableAt: data.purchase_available_at ?? "", loaded: true });
      })
      .catch(() => {
        // 取得失敗時は日本向け表示のまま。同意・購入可否はサーバが判定する。
        if (!cancelled) setResidence({ token, country: "", state: "", purchaseReason: "", purchaseAvailableAt: "", loaded: true });
      });
    return () => {
      cancelled = true;
    };
  }, [token]);
  // 特集はログアウト後も表示されるので、前のセッションの価格を残さない。
  return residence?.token === token ? residence : { country: "", state: "", purchaseReason: "", purchaseAvailableAt: "", loaded: false };
}

// 米国居住で、購入スイッチが閉じているために申し込めない（本体 #1991）。
// #2155: 最終段（支払い画面作成）で止まる理由（受付期間外・件数の上限・販売停止・居住地変更直後）と、
// 保存済みの生年が未成年を示す理由（#2149）も閉じる。
export const usOrderingClosedReasons = ["us_purchase_disabled", "us_exposure_window", "us_exposure_limit", "us_sale_gate", "residence_recently_changed", "us_birth_data_underage"];

export function usOrderingClosed(residence: { country: string; purchaseReason: string }): boolean {
  return residence.country === "US" && usOrderingClosedReasons.includes(residence.purchaseReason);
}

export function useResidenceCountry(token: string | null): string {
  return useResidence(token).country;
}

// 申込みの国（申告居住国。未申告は日本）と、価格を見せる通貨の国（priceDisplayCountry）をまとめて返す。
// 価格の表示通貨だけが変わり、申込み可否・請求・税は country（申告居住国）のまま。
export function usePriceCountries(token: string | null): { residence: ReturnType<typeof useResidence>; country: "JP" | "US"; priceCountry: "JP" | "US" } {
  const residence = useResidence(token);
  const country = residence.country === "US" ? "US" : "JP";
  const priceCountry = priceDisplayCountry(residence.country, token !== null, currentLocale() === "en" && englishLoaded());
  return { residence, country, priceCountry };
}

// 申込リクエストに載せる US 同意の欄（米国居住のときだけ送る）。
export function usConsentBody(country: string, termsPrivacyChecked: boolean, healthChecked: boolean, language: "ja" | "en") {
  if (country !== "US") return {};
  return {
    us_consent: termsPrivacyChecked,
    us_health_consent: healthChecked,
    us_consent_versions: {
      terms: usLegalVersions.terms,
      privacy: usLegalVersions.privacy,
      consumerHealthData: usLegalVersions.consumerHealthData,
    },
    us_consent_language: language,
  };
}

// 購入確認画面の対象・カード発行国条件。申告居住国で出し分ける。
// 未申告・取得前は日本向け文言（購入可否はサーバが判定する）。
export function EligibilityCardNotice({ country, cashPayment }: { country: string; cashPayment: boolean }) {
  if (country === "US") {
    return (
      <p data-testid="eligibility-card-notice" className="text-xs text-slate-300">
        {L("申込みは、米国（WA・CT・NV・AK・COの5州を除く45州とワシントンDC）に居住する方を対象とします。")}
        {cashPayment ? <>{" "}{L("米国に居住する方は、発行国を問わずクレジットカードをご利用いただけます。")}</> : null}
      </p>
    );
  }
  // 日本向け・中立の対象・カード文言は日本語表示では出さない（運営者決定 2026-12-15）。
  // 開示は規約・特商法・FAQに残る。日本語以外の表示でのみ出す。
  if (currentLocale() === "ja") return null;
  if (country === "JP") {
    return (
      <p data-testid="eligibility-card-notice" className="text-xs text-slate-300">
        {L("申込みは、日本に居住する方を対象とします。")}
        {cashPayment ? <>{" "}{L("お支払いは日本で発行されたクレジットカードのみです。日本国外で発行されたカードでは受け付けず、代金の確保を取り消します。")}</> : null}
      </p>
    );
  }
  // 未申告・居住国取得前・取得失敗・日本/米国以外の申告は、日本向けに倒さない。
  // 米国居住者でも取得前や取得失敗時に「日本居住者・日本発行カードのみ」と
  // 読める文面が出ないよう、日本・米国両方の対象とカード条件を述べる。
  return (
    <p data-testid="eligibility-card-notice" className="text-xs text-slate-300">
      {L("申込みは、日本、または米国（WA・CT・NV・AK・COの5州を除く45州とワシントンDC）に居住する方を対象とします。")}
      {cashPayment ? <>{" "}{L("日本に居住する方のお支払いは日本で発行されたクレジットカードのみです。")}{" "}{L("米国に居住する方は、発行国を問わずクレジットカードをご利用いただけます。")}</> : null}
    </p>
  );
}
