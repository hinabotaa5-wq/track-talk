"use client";
import { documentConsentVersions, usDocumentConsentVersions } from "@/lib/document-consent";
import { formatDateTime } from "@/lib/format";
import { overseasConsentVersion } from "@/lib/overseas-consent";
import { detectBrowserLocale, L } from "@/lib/i18n";
import { UsLegalConsentCheckboxes, useResidence } from "@/components/us-legal-consent";

import { PageLoading } from "@/components/page-loading";

import { useAuth } from "@/components/auth-provider";
import { OverseasConsentNotice } from "@/components/overseas-consent-notice";
import { OverseasProvisionConsentText, ServiceConsentText } from "@/components/service-consent-text";
import { GateSignOutButton } from "@/components/gate-sign-out-button";
import { Button } from "@/components/ui/button";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { loginPathFrom, safeNextPath } from "@/lib/safe-next";
import { useActionLock } from "@/lib/use-action-lock";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useEffect, useState } from "react";

// 登録画面を通らずに入った人も、規約などと海外への提供に同意する画面（国外提供は別のチェック、#2316 1H-04）。
// 同意しない人は使い続けられないので、退会の画面へ案内する。
function ConsentForm() {
  const { session, token, profile, loading, refreshProfile } = useAuth();
  const router = useRouter();
  const next = safeNextPath(useSearchParams().get("next"));
  const [checked, setChecked] = useState(false);
  // 国外への個人情報の提供は別のチェックで同意を取る（#2316 1H-04）。米国居住者はこれだけを出す。
  const [overseasChecked, setOverseasChecked] = useState(false);
  // 米国居住者は US 規約・プライバシーと CHDPP への同意も同じ画面で取る。
  const residence = useResidence(token);
  const residenceCountry = residence.country;
  const [usChecked, setUsChecked] = useState(false);
  const [usHealthChecked, setUsHealthChecked] = useState(false);
  const usConsentReady = residenceCountry !== "US" || (usChecked && usHealthChecked);
  const consentReady = overseasChecked && (residenceCountry === "US" ? usConsentReady : checked);
  const [error, setError] = useState("");
  // undefined は取得中。文章保持の延長の期限がある人は、初回同意済みでも
  // この画面を任意で開いて同意を記録できる（#1864）。
  const [textDeadline, setTextDeadline] = useState<string | null | undefined>(undefined);
  const { pending, acquire, release } = useActionLock();

  useEffect(() => {
    if (loading) return;
    if (!session) router.replace(loginPathFrom(window.location));
    else if (profile?.overseas_consent && profile?.documents_consent && textDeadline === null) router.replace(next);
  }, [loading, session, profile, next, router, textDeadline]);

  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    apiFetch<{ deadline: string | null }>("/v1/me/consents/text-retention", { token })
      .then(({ deadline }) => { if (!cancelled) setTextDeadline(deadline); })
      .catch(() => { if (!cancelled) setTextDeadline(null); });
    return () => { cancelled = true; };
  }, [token]);

  async function onConsent() {
    if (!consentReady) {
      setError(L("同意のチェックを入れてから続けてください。"));
      return;
    }
    if (!acquire()) return;
    setError("");
    try {
      if (!profile?.overseas_consent) {
        await apiFetch<void>("/v1/me/consents/overseas", { method: "POST", token, body: JSON.stringify({ version: overseasConsentVersion }) });
      }
      // 米国居住者は US 文書への同意だけを記録し、日本語文書の版は送らない（R-01）。
      await apiFetch<void>("/v1/me/consents/documents", { method: "POST", token, body: JSON.stringify(residenceCountry === "US"
        ? { us_versions: usDocumentConsentVersions, language: detectBrowserLocale() }
        : { versions: documentConsentVersions, language: detectBrowserLocale() }) });
      await refreshProfile();
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.message : L("同意を記録できませんでした。時間をおいてもう一度お試しください。"));
    } finally {
      release();
    }
  }

  async function onRefuse() {
    if (!acquire()) return;
    setError("");
    try {
      await apiFetch<void>("/v1/me/consents/documents/refuse", { method: "POST", token });
      router.replace("/me/delete");
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.message : L("選択を記録できませんでした"));
    } finally {
      release();
    }
  }

  // ログイン状態と居住国が分かるまで同意対象を出さない（米国居住者に日本語文書の同意を一瞬でも見せない）。
  // サーバー描画やログイン確認中（token がまだ無い間）にフォームを出すと、その間に入れたチェックが
  // 確定後の描き直しで失われ、「同意して続ける」が押せないまま残る（#2247）。未ログインはログインへ移る。
  if (loading || !token || !residence.loaded) return <PageLoading screen label={L("読み込み中...")} />;

  return (
    <div className="mx-auto max-w-2xl space-y-4">
      <h1 className="text-2xl font-bold">{L("利用にあたっての同意")}</h1>
      <p className="text-sm leading-7 text-slate-300">{L("TrackTalk を利用する前に、以下の内容を確認してください。")}</p>
      <details className="space-y-2 text-sm">
        <summary className="cursor-pointer text-blue-300">{L("国外への個人情報の提供について")}</summary>
        <OverseasConsentNotice />
      </details>
      {residenceCountry !== "US" ? (
        <label className="flex cursor-pointer items-start gap-2 text-sm">
          <input
            type="checkbox"
            className="mt-1 size-4 shrink-0 accent-blue-600"
            checked={checked}
            onChange={(e) => setChecked(e.target.checked)}
          />
          <ServiceConsentText variant="jp" />
        </label>
      ) : null}
      <label className="flex cursor-pointer items-start gap-2 text-sm">
        <input
          type="checkbox"
          className="mt-1 size-4 shrink-0 accent-blue-600"
          checked={overseasChecked}
          onChange={(e) => setOverseasChecked(e.target.checked)}
        />
        <OverseasProvisionConsentText />
      </label>
      {residenceCountry === "US" ? (
        <UsLegalConsentCheckboxes
          termsPrivacyChecked={usChecked}
          healthChecked={usHealthChecked}
          onTermsPrivacyChange={setUsChecked}
          onHealthChange={setUsHealthChecked}
          disabled={pending}
        />
      ) : null}
      {error ? <p className="text-sm text-red-400">{error}</p> : null}
      <Button type="button" className="w-full" disabled={!consentReady || pending || !session} onClick={onConsent}>{L("同意して続ける")}</Button>
      <p className="text-sm text-slate-300">{L("同意しない場合、本サービスを利用できません。退会の手続き、プライバシーの請求、お問い合わせは、同意しなくても利用できます。すでに購入したサービスで保管しているデータは、購入時の条件に従って処理を終えます。")}</p>
      <p className="text-sm text-slate-300"><Link href="/me/delete" className="text-blue-300 underline">{L("退会の手続き")}</Link>{L("からアカウントとデータを削除できます。わからないことは")}<Link href="/contact" className="text-blue-300 underline">{L("お問い合わせ")}</Link>{L("ください。")}</p>
      <Link href="/me/privacy" className="block text-sm text-blue-300 underline">{L("プライバシーの請求")}</Link>
      {textDeadline ? <p className="text-sm text-slate-300">{L("契約・相談の文章の再同意期限は {date}（日本時間）です。", { date: formatDateTime(textDeadline) })}</p> : null}
      {profile?.overseas_consent && !profile.documents_consent ? (
        <div className="space-y-2 text-sm text-slate-300">
          <p>{L("契約・追加相談の文章の保持を延長するには、通知に記載された期限までに選手とコーチ双方の再同意が必要です。")}</p>
          <Link href="/me/coaching/requests" className="block text-blue-300 underline">{L("添削の履歴を見る")}</Link>
          <Link href="/me/coaching/personal" className="block text-blue-300 underline">{L("契約の履歴を見る")}</Link>
        </div>
      ) : null}
      <Button type="button" className="w-full" variant="secondary" disabled={pending || !session} onClick={() => void onRefuse()}>{L("同意せず退会の手続きへ")}</Button>
      {/* 同意せずにこの端末から離れられるようにする（全体監査 #1418）。 */}
      <GateSignOutButton />
    </div>
  );
}

export default function ConsentPage() {
  return (
    <Suspense fallback={<PageLoading screen label={L("読み込み中...")} />}>
      <ConsentForm />
    </Suspense>
  );
}
