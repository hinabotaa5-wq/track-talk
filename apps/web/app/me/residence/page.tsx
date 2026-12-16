"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useState, type FormEvent } from "react";
import { useAuth } from "@/components/auth-provider";
import { useLocale } from "@/components/locale-provider";
import { PageLoading } from "@/components/page-loading";
import { UsLegalConsentCheckboxes } from "@/components/us-legal-consent";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { apiErrorText, apiFetch, ApiRequestError } from "@/lib/api";
import { documentConsentVersions, usDocumentConsentVersions } from "@/lib/document-consent";
import { detectBrowserLocale, L, t } from "@/lib/i18n";
import { registrationStates, registrationTerritories } from "@/lib/registration-residence";
import { useActionLock } from "@/lib/use-action-lock";

const residencePath = "/v1/me/residence";
const consentPath = "/v1/me/consents/residence";
const selectClass = "block w-full rounded-md border border-white/20 bg-slate-900 px-3 py-2";
const stateNames = new Map<string, string>(registrationStates);

type Residence = { country: string; state: string; reassessment_pending: boolean };
type LoadResult = { residence: Residence } | { error: string };

export default function ResidencePage() {
  const { session, token, sessionLoading } = useAuth();
  const router = useRouter();

  useEffect(() => {
    if (!sessionLoading && !session) router.replace("/login?next=/me/residence");
  }, [router, session, sessionLoading]);

  if (sessionLoading || !session || !token) return <PageLoading label={L("読み込み中...")} />;
  return <ResidenceSettings key={session.user.id} token={token} />;
}

function ResidenceSettings({ token }: { token: string }) {
  const locale = useLocale();
  const [load, setLoad] = useState<LoadResult>();
  const [loadAttempt, setLoadAttempt] = useState(0);
  const [target, setTarget] = useState<{ country: string; state: string }>();
  const [dateEntered, setDateEntered] = useState(false);
  const [agreed, setAgreed] = useState(false);
  const [usAgreed, setUsAgreed] = useState(false);
  const [healthAgreed, setHealthAgreed] = useState(false);
  const [error, setError] = useState("");
  const [completed, setCompleted] = useState(false);
  const { pending, acquire, release } = useActionLock();

  useEffect(() => {
    const controller = new AbortController();
    apiFetch<Residence>(residencePath, { token, signal: controller.signal }).then(
      (residence) => {
        if (!controller.signal.aborted) setLoad({ residence });
      },
      (err: unknown) => {
        if (!controller.signal.aborted) {
          setLoad({ error: apiErrorText(err, L("居住地を読み込めませんでした")) });
        }
      },
    );
    return () => controller.abort();
  }, [token, loadAttempt]);

  const residence = load && "residence" in load ? load.residence : undefined;
  const country = target?.country ?? residence?.country ?? "";
  const state = target?.state ?? residence?.state ?? "";
  const us = country === "US";
  const supportedUS = us && stateNames.has(state);
  const supported = country === "JP" || supportedUS;
  const unsupported = country === "other" || (us && state !== "" && !supportedUS);
  const changed = !!residence && (country !== residence.country || state !== residence.state);
  const ready = supported && (us ? (dateEntered && usAgreed && healthAgreed) : agreed) &&
    (changed || residence?.reassessment_pending);
  const declaredCountry = residence?.country === "JP" ? t(locale, "register.residenceJP")
    : residence?.country === "US" ? t(locale, "register.residenceUS") : L("未申告");
  const declaredState = residence?.country === "US" ? stateNames.get(residence.state) : undefined;

  function retry() {
    setLoad(undefined);
    setLoadAttempt((attempt) => attempt + 1);
  }

  function choose(nextCountry: string, nextState: string) {
    setTarget({ country: nextCountry, state: nextState });
    setDateEntered(false);
    setAgreed(false);
    setUsAgreed(false);
    setHealthAgreed(false);
    setCompleted(false);
    setError("");
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!residence || !ready || !acquire()) return;
    const dateInput = event.currentTarget.elements.namedItem("date_of_birth") as HTMLInputElement | null;
    const date = dateInput?.value;
    if (dateInput) dateInput.value = "";
    setDateEntered(false);
    setError("");
    setCompleted(false);
    try {
      if (changed) {
        await apiFetch(consentPath + "/start", {
          method: "POST", token, body: JSON.stringify({ country, state }),
        });
        if (residence.country) setLoad({ residence: { ...residence, reassessment_pending: true } });
      }
      await apiFetch(consentPath, {
        method: "POST", token,
        body: JSON.stringify({
          country, state, language: detectBrowserLocale(),
          ...(us
            ? { date_of_birth: date, us_versions: usDocumentConsentVersions }
            : { versions: { terms: documentConsentVersions.terms, privacy: documentConsentVersions.privacy } }),
        }),
      });
      choose(country, state);
      setCompleted(true);
      try {
        setLoad({ residence: await apiFetch<Residence>(residencePath, { token }) });
        setTarget(undefined);
      } catch (err) {
        setLoad({ error: apiErrorText(err, L("居住地を読み込めませんでした")) });
        setTarget(undefined);
      }
    } catch (err) {
      if (err instanceof ApiRequestError && err.code === "consent_version_changed") {
        setError(L("説明の内容が更新されました。画面を読み直してから、もう一度確認してください。"));
        setAgreed(false);
        setUsAgreed(false);
        setHealthAgreed(false);
      } else if (err instanceof ApiRequestError && err.code === "age_below_threshold") {
        setError(L("変更先の年齢要件を満たしていません。現在の申告は変更されていません。"));
      } else {
        setError(apiErrorText(err, L("居住地を変更できませんでした")));
      }
      // The request may have reached the API even if its response was lost.
      try {
        setLoad({ residence: await apiFetch<Residence>(residencePath, { token }) });
      } catch {
        // Keep the last confirmed declaration and any acknowledged start.
      }
    } finally {
      release();
    }
  }

  return (
    <div className="mx-auto max-w-xl space-y-4">
      <Link href="/me" className="text-sm text-blue-400 underline">{t(locale, "mypage.title")}</Link>
      <h1 className="text-xl font-bold text-slate-100">{L("居住国の変更")}</h1>
      {completed ? <p role="status">{L("居住地の変更手続きが完了しました。")}</p> : null}
      {!load ? <PageLoading label={L("読み込み中...")} /> : null}
      {load && "error" in load ? (
        <div className="space-y-2">
          <p role="alert" className="text-sm text-red-400">{load.error}</p>
          <Button type="button" onClick={retry}>{L("もう一度読み込む")}</Button>
        </div>
      ) : null}
      {residence ? (
        <>
          <dl className="app-card space-y-1 p-4">
            <dt className="text-sm text-slate-300">{L("現在の申告")}</dt>
            <dd className="font-medium">{declaredCountry}{declaredState ? " · " + declaredState : null}</dd>
          </dl>
          {residence.reassessment_pending ? (
            <p role="status" className="text-sm text-slate-300">
              {L("居住地の再確認が完了するまでお申し込みできません。現在の申告を選んで手続きを完了することもできます。")}
            </p>
          ) : null}
          <form method="post" onSubmit={submit}>
            <fieldset disabled={pending} className="space-y-4">
              <label className="block space-y-1 text-sm">
                <span>{t(locale, "register.residenceCountry")}</span>
                <select className={selectClass} value={country} onChange={(e) => choose(e.target.value, "")}>
                  <option value="">{t(locale, "register.selectResidence")}</option>
                  <option value="JP">{t(locale, "register.residenceJP")}</option>
                  <option value="US">{t(locale, "register.residenceUS")}</option>
                  <option value="other">{t(locale, "register.residenceOther")}</option>
                </select>
              </label>
              {us ? (
                <label className="block space-y-1 text-sm">
                  <span>{t(locale, "register.residenceState")}</span>
                  <select className={selectClass} value={state} required onChange={(e) => choose(country, e.target.value)}>
                    <option value="">{t(locale, "register.selectResidence")}</option>
                    <optgroup label={t(locale, "register.statesAndDC")}>
                      {registrationStates.map(([code, name]) => <option key={code} value={code}>{name}</option>)}
                    </optgroup>
                    <optgroup label={t(locale, "register.territories")}>
                      {registrationTerritories.map(([code, name]) => <option key={code} value={code}>{name}</option>)}
                    </optgroup>
                  </select>
                </label>
              ) : null}
              {unsupported ? <p role="alert" className="text-sm text-red-400">{L("この居住地からは登録できません")}</p> : null}
              {supportedUS ? (
                <label className="block space-y-1 text-sm">
                  <span>{t(locale, "register.dateOfBirth")}</span>
                  <Input key={state} name="date_of_birth" type="date" autoComplete="off" required
                    onChange={(e) => setDateEntered(e.target.value !== "")} />
                </label>
              ) : null}
              {supported && !us ? (
                <label className="flex cursor-pointer items-start gap-2 text-sm">
                  <input type="checkbox" className="mt-1 size-4 shrink-0 accent-blue-600"
                    checked={agreed} onChange={(e) => setAgreed(e.target.checked)} required />
                  <span>
                    <Link href="/terms?document=ja" className="text-blue-400 underline">{L("利用規約")}</Link>
                    {L("と")}
                    <Link href="/privacy?document=ja" className="text-blue-400 underline">{L("プライバシーポリシー")}</Link>
                    {L("に同意する")}
                  </span>
                </label>
              ) : null}
              {supportedUS ? (
                <UsLegalConsentCheckboxes termsPrivacyChecked={usAgreed} healthChecked={healthAgreed}
                  onTermsPrivacyChange={setUsAgreed} onHealthChange={setHealthAgreed} disabled={pending} />
              ) : null}
              <Button type="submit" disabled={!ready || pending}>
                {pending ? t(locale, "common.sending") : L("居住地を申告する")}
              </Button>
            </fieldset>
          </form>
        </>
      ) : null}
      {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
    </div>
  );
}
