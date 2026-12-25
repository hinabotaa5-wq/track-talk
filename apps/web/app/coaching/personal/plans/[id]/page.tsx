"use client";
import { validateLength } from "@/lib/validate-length";
import { L } from "@/lib/i18n";
import { useResidenceCountry } from "@/components/us-legal-consent";

import { ContactNotice, useSolicitationGuard } from "@/components/contact-notice";
import { PageLoading } from "@/components/page-loading";

import { useAuth } from "@/components/auth-provider";
import { CoachAvatar } from "@/components/coach-photo";
import { ContractConsentChecks, noConsents, type ContractConsents } from "@/components/coaching-contracts";
import { ForeignCoachConsent } from "@/components/foreign-coach-consent";
import { TranslationConsent } from "@/components/translation-consent";
import { translationConsentBody, translationConsentNeeded } from "@/lib/translation-consent";
import { foreignCoachConsentBody, isForeignCoach } from "@/lib/foreign-coach-consent";
import { PlanIncludesList, TrialBadge } from "@/components/coaching-plans";
import { SellerNote } from "@/components/seller-note";
import { CoachCommerceDisclosure } from "@/components/coach-commerce";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { coachEventLabels, coachTierLabels } from "@/lib/coach-recruit";
import { planDescriptionText, planSummary, planTitleText } from "@/lib/coaching-plan";
import { coachDisplayText } from "@/lib/coach-display";
import type { CoachEvent, CoachingContract, CoachingMe, PublicCoachingPlan } from "@/lib/types";
import { useActionLock } from "@/lib/use-action-lock";
import Link from "next/link";
import { useParams, useRouter } from "next/navigation";
import { useEffect, useState, type FormEvent } from "react";

// パーソナル指導（継続プラン）の申込みを受け付けるか。提供していないので閉じる（本体 #1546）。
const personalCoachingOpen: boolean = false;

// パーソナル指導に申し込む。いまは提供しておらず、全員に「提供していません」だけを出す（本体 #1546。
// API も契約作成を全員 403 で閉じている）。申込フォームは将来の提供開始に備えて残す。
// コーチが48時間以内に承諾し、72時間以内に支払う（18歳未満は保護者が同意して支払う）と期間が始まる。
// Stripe の鍵がない間は支払いなしのデモ版で、承諾したら始まる。

const chip = (on: boolean) =>
  `rounded-full border px-3 py-1.5 text-sm transition active:scale-[0.98] ${
    on ? "border-blue-400 bg-blue-500/30 text-pure-white" : "border-white/25 bg-white/10 text-slate-200"
  }`;

export default function ApplyCoachingPlanPage() {
  const { id } = useParams<{ id: string }>();
  const { session, token, loading } = useAuth();
  const residenceCountry = useResidenceCountry(token);
  const router = useRouter();
  const [data, setData] = useState<PublicCoachingPlan | null>(null);
  const [me, setMe] = useState<CoachingMe | null>(null);
  const [loadError, setLoadError] = useState("");
  const [event, setEvent] = useState<CoachEvent | null>(null);
  const [goal, setGoal] = useState("");
  const [record, setRecord] = useState("");
  const [message, setMessage] = useState("");
  const guard = useSolicitationGuard();
  const [consents, setConsents] = useState<ContractConsents>(noConsents);
  const [foreignConsent, setForeignConsent] = useState(false);
  // 翻訳同意（本体 #2023）。言語が異なるコーチのときだけ黄色枠を出し、未チェックから始める。
  const [translationConsent, setTranslationConsent] = useState(false);
  // サーバーが翻訳同意の欄エラーを返したら、画面側の言語判定によらず枠を出す。
  const [translationForced, setTranslationForced] = useState(false);
  const [fields, setFields] = useState<Record<string, string>>({});
  const [error, setError] = useState("");
  const { pending, acquire, release } = useActionLock();

  useEffect(() => {
    if (!loading && !session) {
      router.replace(`/login?next=${encodeURIComponent(window.location.pathname)}`);
    }
  }, [loading, session, router]);

  useEffect(() => {
    let cancelled = false;
    apiFetch<PublicCoachingPlan>(`/v1/coaching/plans/${id}`)
      .then((d) => {
        if (!cancelled) setData(d);
      })
      .catch((err) => {
        if (!cancelled) setLoadError(err instanceof ApiRequestError ? err.message : L("読み込みに失敗しました"));
      });
    return () => {
      cancelled = true;
    };
  }, [id]);

  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    apiFetch<CoachingMe>("/v1/me/coaching", { token })
      .then((d) => {
        if (!cancelled) setMe(d);
      })
      .catch(() => {
        if (!cancelled) setLoadError(L("読み込みに失敗しました"));
      });
    return () => {
      cancelled = true;
    };
  }, [token]);

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (!guard.allow([goal, record, message].join("\n"))) return;
    if (!acquire()) return;
    setError("");
    setFields({});
    try {
      const d = await apiFetch<{ contract: CoachingContract }>("/v1/coaching/contracts", {
        method: "POST",
        token,
        body: JSON.stringify({ plan_id: id, event, goal, current_record: record, message, preferred_dates: [], ...consents, ...foreignCoachConsentBody(isForeignCoach(data?.coach.country_code), foreignConsent), ...translationConsentBody(translationConsentNeeded(data?.coach.locale, translationForced), translationConsent) }),
      });
      router.push(`/coaching/personal/${d.contract.id}`);
    } catch (err) {
      if (err instanceof ApiRequestError && err.fields) {
        setFields(err.fields);
        if ("translation_consent" in err.fields) setTranslationForced(true);
      }
      else setError(err instanceof ApiRequestError ? err.message : L("送信に失敗しました"));
      release();
    }
  }

  if (loadError) return <p className="text-sm text-red-400">{loadError}</p>;
  if (loading || !session || !data || !me) return <PageLoading screen label={L("読み込み中...")} />;

  const { plan, coach } = data;
  const displayName = coachDisplayText(coach.name, coach.name_en);
  const translationRequired = translationConsentNeeded(coach.locale, translationForced);
  const fieldError = (key: string) => (fields[key] ? <p className="text-sm text-red-400">{fields[key]}</p> : null);

  return (
    <div className="mx-auto max-w-md space-y-6">
      <div className="space-y-2">
        {data.payments ? null : (
          <p className="inline-flex rounded-full border border-blue-400/40 bg-blue-500/15 px-2.5 py-0.5 text-xs font-semibold text-blue-300">{L("デモ版")}</p>
        )}
        <h1 className="text-2xl font-bold">{L("パーソナル指導に申し込む")}</h1>
        <SellerNote coachName={displayName} residenceCountry={residenceCountry} />
        {data.commerce ? <CoachCommerceDisclosure commerce={data.commerce} /> : null}
      </div>

      <section className="space-y-3 rounded-2xl border border-white/20 glass bg-white/10 p-4 text-sm">
        <div className="flex items-center gap-3">
          <CoachAvatar url={coach.photo_url} name={displayName} />
          <div>
            <p className="font-bold text-white">{displayName ?? L("名前なし")}</p>
            <p className="text-xs text-slate-300">{coachTierLabels[coach.tier]}</p>
          </div>
        </div>
        <div className="space-y-1 border-t border-white/15 pt-3">
          {plan.kind === "trial" ? <TrialBadge /> : null}
          <p className="font-semibold text-white">{planTitleText(plan.title)}</p>
          <p className="text-xs text-slate-300">{planSummary(plan, true)}</p>
          <PlanIncludesList plan={plan} forAthlete />
          {planDescriptionText(plan.description) ? <p className="whitespace-pre-wrap text-slate-200">{planDescriptionText(plan.description)}</p> : null}
          {plan.kind === "trial" ? (
            <p className="text-xs text-slate-300">{L("このコーチの指導を前に受けたことがある人は、お試しには申し込めません。")}</p>
          ) : null}
        </div>
      </section>

      {!personalCoachingOpen ? (
        <p className="text-sm text-slate-200" data-testid="personal-closed">{L("パーソナル指導（継続プラン）は提供していません。")}</p>
      ) : !me.birth_month ? (
        <div className="space-y-3">
          <p className="text-sm text-slate-200">{L("先に生まれた年月を登録してください。18歳未満の人は、コーチが引き受けたあとに保護者の同意が必要です。")}</p>
          <Link
            href="/me/coaching"
            className="flex min-h-11 w-full items-center justify-center rounded-md bg-blue-600 px-4 text-sm font-semibold text-pure-white"
          >{L("生まれた年月を登録する")}</Link>
        </div>
      ) : (
        <form onSubmitCapture={validateLength} onSubmit={onSubmit} className="space-y-5">
          <fieldset className="space-y-2">
            <legend className="text-sm font-semibold">{L("種目")}</legend>
            <div className="flex flex-wrap gap-2">
              {coach.events.map((ev) => (
                <button key={ev} type="button" aria-pressed={event === ev} onClick={() => setEvent(ev)} className={chip(event === ev)}>
                  {coachEventLabels[ev]}
                </button>
              ))}
            </div>
            {fieldError("event")}
          </fieldset>
          <label className="block space-y-1.5 text-sm">
            <span className="font-semibold">{L("目標（200文字まで）")}</span>
            <Input value={goal} charLimit={200} onChange={(e) => setGoal(e.target.value)} placeholder={L("例: 秋の大会で12秒台を出したい")} />
            {fieldError("goal")}
          </label>
          <label className="block space-y-1.5 text-sm">
            <span className="font-semibold">{L("いまの記録（100文字まで）")}</span>
            <Input value={record} charLimit={100} onChange={(e) => setRecord(e.target.value)} placeholder={L("例: 100m 13秒20")} />
            {fieldError("current_record")}
          </label>
          <label className="block space-y-1.5 text-sm">
            <span className="font-semibold">{L("相談したいこと（1000文字まで）")}</span>
            <Textarea
              rows={5}
              value={message}
              charLimit={1000}
              onChange={(e) => setMessage(e.target.value)}
              placeholder={L("例: スタートの出遅れが気になっています。練習は週4回です。")}
            />
            <ContactNotice className="block" />
            {guard.warning}
            {fieldError("message")}
          </label>
          <ContractConsentChecks value={consents} onChange={setConsents} errors={fields} />
          <ForeignCoachConsent coachName={displayName ?? L("名前なし")} countryCode={coach.country_code} kind="contract" checked={foreignConsent} onChange={setForeignConsent} disabled={pending} />
          {fieldError("foreign_coach_consent")}
          <TranslationConsent show={translationRequired} coachName={displayName ?? L("名前なし")} kind="contract" checked={translationConsent} onChange={setTranslationConsent} disabled={pending} />
          {fieldError("translation_consent")}
          <p className="text-xs text-slate-300">
            {!data.payments
              ? L("コーチが48時間以内に引き受けると、その時から期間が始まります。デモ版なので支払いはありません。")
              : me.is_minor
                ? L("コーチが48時間以内に引き受けたら、そのあとの画面で保護者のメールアドレスを入れてください。保護者が72時間以内に同意してお支払いをすると、その時から期間が始まります。始まってから72時間コーチの書き込みがなければ、全額を返金します。")
                : L("コーチが48時間以内に引き受けたら、72時間以内にお支払いください（カード・Apple Pay・Google Pay）。支払った時から期間が始まります。始まってから72時間コーチの書き込みがなければ、全額を返金します。")}
          </p>
          {error ? <p className="text-sm text-red-400">{error}</p> : null}
          {translationRequired && !translationConsent ? <p role="status" className="text-xs text-slate-300">{L("翻訳への同意にチェックを入れてください。")}</p> : null}
          <Button
            type="submit"
            className="w-full"
            disabled={pending || !event || !consents.agree_report || !consents.agree_detection || (isForeignCoach(coach.country_code) && !foreignConsent) || (translationRequired && !translationConsent)}
          >{L("申し込む")}</Button>
        </form>
      )}
    </div>
  );
}
