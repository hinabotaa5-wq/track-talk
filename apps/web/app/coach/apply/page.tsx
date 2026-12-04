"use client";
import { L } from "@/lib/i18n";

import { PageLoading } from "@/components/page-loading";

import { useAuth } from "@/components/auth-provider";
import { CoachPhotoForm, uploadCoachPhoto } from "@/components/coach-photo";
import { CoachInviteForm } from "@/components/coach-invite";
import { CoachSnsEntry } from "@/components/coach-sns-entry";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { coachEventLabels, coachEvents, coachStatusLabels, coachTierLabels } from "@/lib/coach-recruit";
import { coachPriceMinYen, parseYenInput } from "@/lib/coach-price";
import { coachingEnabled } from "@/lib/features";
import { formatDateTime } from "@/lib/format";
import { BestRecordDisplayField } from "@/components/best-record-display-field";
import type { BestRecordDisplay, CoachApplication, CoachEvent, CoachTier } from "@/lib/types";
import { useActionLock } from "@/lib/use-action-lock";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useRef, useState, type FormEvent } from "react";

// コーチの応募。SNSまたはホームページは最低1件必要。
// 運営が審査し、結果はこの画面と通知で伝える。

type Draft = {
  name: string;
  tier: CoachTier;
  events: CoachEvent[];
  best_record: string;
  best_record_display: BestRecordDisplay;
  achievements: string;
  sns_urls: string;
  hitokoto: string;
  // 希望価格（任意、円。本体 #1052）。運営が承認したものが初期価格になる。空欄なら送らない。
  desired_standard_price: string;
  desired_premium_price: string;
};

const emptyDraft: Draft = { name: "", tier: "coach", events: [], best_record: "", best_record_display: "best_record", achievements: "", sns_urls: "", hitokoto: "", desired_standard_price: "", desired_premium_price: "" };


const chip = (on: boolean) =>
  `rounded-full border px-3 py-1.5 text-sm transition active:scale-[0.98] ${
    on ? "border-blue-400 bg-blue-500/30 text-pure-white" : "border-white/25 bg-white/10 text-slate-200"
  }`;

const statusNotes: Record<CoachApplication["status"], string> = {
  get pending() { return L("運営が内容を確認しています。審査中は内容を書き直せます。"); },
  get approved() { return coachingEnabled ? L("応募が承認されました。コーチ画面で受付を始められます。") : L("応募が承認されました。コーチングは準備中です。活動の開始は公開後にご案内します。"); },
  get rejected() { return L("今回は見送りになりました。内容を見直して、もう一度応募できます。"); },
  get suspended() { return L("コーチの活動を停止しています。詳しくはお問い合わせください。"); },
  get withdrawn() { return L("コーチをやめました。もう一度応募すると、審査からやり直します。"); },
  get ended() { return L("コーチの登録は終了しました。残りの報酬は次の支払日にお支払いします。詳しくはお問い合わせください。"); },
};

function draftFrom(a: CoachApplication): Draft {
  return {
    name: a.name ?? "",
    tier: "coach",
    events: a.events,
    best_record: a.best_record,
    best_record_display: a.best_record_display ?? "best_record",
    achievements: a.achievements,
    sns_urls: (a.sns_urls ?? []).join("\n"),
    hitokoto: a.hitokoto ?? "",
    desired_standard_price: "",
    desired_premium_price: "",
  };
}

export default function CoachApplyPage() {
  const { session, profile, token, loading } = useAuth();
  const router = useRouter();
  const [application, setApplication] = useState<CoachApplication | null>(null);
  const [loaded, setLoaded] = useState(false);
  const [draft, setDraft] = useState<Draft>(emptyDraft);
  const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({});
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  const { pending, acquire, release } = useActionLock();
  // 入力中の内容を、トークンの更新による読み直しで消さないよう、フォームを埋めるのは初回の読み込みだけにする。
  const draftFilled = useRef(false);

  useEffect(() => {
    if (!loading && !session) {
      router.replace(`/login?next=${encodeURIComponent(window.location.pathname)}`);
    }
  }, [loading, session, router]);

  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    apiFetch<{ application: CoachApplication | null }>("/v1/coach/me", { token })
      .then((d) => {
        if (cancelled) return;
        setApplication(d.application);
        if (d.application && !draftFilled.current) setDraft(draftFrom(d.application));
        draftFilled.current = true;
        setLoaded(true);
      })
      .catch(() => {
        if (!cancelled) setError(L("読み込みに失敗しました"));
      });
    return () => {
      cancelled = true;
    };
  }, [token]);

  const [photo, setPhoto] = useState<File | null>(null);

  function toggleEvent(group: CoachEvent) {
    setDraft((d) => ({
      ...d,
      events: d.events.includes(group) ? d.events.filter((g) => g !== group) : [...d.events, group],
    }));
  }

  async function onSubmit(event: FormEvent) {
    event.preventDefault();
    if (!acquire()) return;
    setFieldErrors({});
    setMessage("");
    setError("");
    try {
      const sns_urls = draft.sns_urls.split("\n").map((v) => v.trim()).filter(Boolean);
      const missing: Record<string, string> = {};
      if (!draft.name.trim()) missing.name = L("名前を入力してください");
      if (draft.events.length === 0) missing.events = L("担当種目を1つ以上選んでください");
      if (!draft.best_record.trim()) missing.best_record = L("記録を入力してください");
      if (!draft.achievements.trim()) missing.achievements = L("成績や指導経験を入力してください");
      if (sns_urls.length === 0) missing.sns_urls = L("SNS・ホームページを1件以上入力してください");
      if (!photo && !application?.photo_url) missing.photo = L("顔写真を選んでください");
      const desiredStandard = parseYenInput(draft.desired_standard_price);
      const desiredPremium = parseYenInput(draft.desired_premium_price);
      if (desiredStandard !== null && !(desiredStandard >= coachPriceMinYen)) missing.desired_standard_price_yen = L("希望価格は500円以上の整数で入力してください");
      if (desiredPremium !== null && !(desiredPremium >= coachPriceMinYen)) missing.desired_premium_price_yen = L("希望価格は500円以上の整数で入力してください");
      if (Object.keys(missing).length > 0) {
        setFieldErrors(missing);
        return;
      }
      const d = await apiFetch<{ application: CoachApplication }>("/v1/coach/applications", {
        method: "POST",
        token,
        body: JSON.stringify({
          name: draft.name, tier: draft.tier, events: draft.events, best_record: draft.best_record, best_record_display: draft.best_record_display,
          achievements: draft.achievements, hitokoto: draft.hitokoto, sns_urls,
          desired_standard_price_yen: desiredStandard, desired_premium_price_yen: desiredPremium,
        }),
      });
      setApplication(d.application);
      setDraft(draftFrom(d.application));
      const done = application?.status === "pending" ? L("応募内容を更新しました") : L("応募しました。審査の結果をお待ちください。");
      if (photo) {
        try {
          setApplication(await uploadCoachPhoto(photo, token));
          setPhoto(null);
          setMessage(done);
        } catch (err) {
          setMessage(L("応募は受け付けましたが、顔写真を登録できませんでした（{v0}）。下の「顔写真」からもう一度選んでください。", { v0: err instanceof Error ? err.message : L("エラー") }));
        }
      } else {
        setMessage(done);
      }
    } catch (err) {
      if (err instanceof ApiRequestError) {
        if (err.fields) setFieldErrors(err.fields);
        else setError(err.message);
      } else {
        setError(L("送信に失敗しました"));
      }
    } finally {
      release();
    }
  }

  if (loading || !session || (!loaded && !error)) {
    return <PageLoading screen label={L("読み込み中...")} />;
  }

  const editable = !application || application.status === "pending" || application.status === "rejected" || application.status === "withdrawn";
  const fieldError = (key: string) =>
    fieldErrors[key] ? <p className="text-sm text-red-400">{fieldErrors[key]}</p> : null;

  return (
    <div className="mx-auto max-w-md space-y-6">
      <div className="space-y-2">
        <h1 className="text-2xl font-bold">{L("コーチに応募する")}</h1>
        <p className="text-sm text-slate-200">{L("運営が内容を確認して、結果をこの画面でお知らせします。")}</p>
      </div>

      {application ? (
        <section className="space-y-1 rounded-xl border border-blue-400/40 bg-blue-500/15 p-3">
          <p className="text-sm font-semibold text-white">
            {coachStatusLabels[application.status]}
            <span className="ml-2 text-xs font-normal text-slate-300">{L("応募日 {v0}", { v0: formatDateTime(application.applied_at) })}</span>
          </p>
          <p className="text-sm text-slate-100">{statusNotes[application.status]}</p>
          {application.status === "approved" ? (
            <Link href="/coach" className="text-sm text-blue-300 underline">{L("コーチ画面へ")}</Link>
          ) : null}
          {application.status === "pending" ? (
            <Link href="/coach/withdraw" className="block text-sm text-blue-300 underline">{L("応募を取り下げる")}</Link>
          ) : null}
          {application.status === "pending" && coachingEnabled ? (
            <p className="text-xs text-slate-300">{L("結果を通知で受け取るには、")}<Link href="/me/push" className="text-blue-300 underline">{L("通知の設定")}</Link>{L("をしてください。")}</p>
          ) : null}
        </section>
      ) : null}

      {application && (application.status === "pending" || application.status === "approved") ? (
        <CoachPhotoForm application={application} nickname={application.name || profile?.nickname || null} token={token} onSaved={setApplication} />
      ) : null}

      {error ? <p className="text-sm text-red-400">{error}</p> : null}

      {editable ? <CoachInviteForm token={token} onAccepted={(next) => { setApplication(next); setDraft(draftFrom(next)); }} /> : null}

      {editable ? (
        <form onSubmit={onSubmit} className="space-y-5">
          <p className="text-sm text-slate-200">{L("コーチの仕事内容や報酬など、コーチ機能の詳細は")}<Link href="/coach/about" replace className="text-blue-300 underline">{L("コーチ機能について")}</Link>{L("で確認できます。")}</p>
          <p className="text-sm text-slate-200">{L("TrackTalk で知り合った選手と、個人の連絡先（LINE の ID・メールアドレス・電話番号など）を交換することや、TrackTalk を通さずに同じ内容の指導を直接取引することは禁止されています。自分のレッスンや、公開している SNS・ホームページへの案内は、添削の回答やプロフィールからできます。")}</p>
          <label className="block space-y-1 text-sm">
            <span className="font-semibold">{L("名前")}</span>
            <Input value={draft.name} maxLength={80} autoComplete="name" required
              onChange={(e) => setDraft((d) => ({ ...d, name: e.target.value }))} />
            {fieldError("name")}
          </label>
          <fieldset className="space-y-2">
            <legend className="text-sm font-semibold">{L("担当種目(複数可)")}</legend>
            <div className="flex flex-wrap gap-2">
              {coachEvents.map((group) => (
                <button
                  key={group}
                  type="button"
                  aria-pressed={draft.events.includes(group)}
                  onClick={() => toggleEvent(group)}
                  className={chip(draft.events.includes(group))}
                >
                  {coachEventLabels[group]}
                </button>
              ))}
            </div>
            {fieldError("events")}
          </fieldset>

          <label className="block space-y-1 text-sm">
            <span className="font-semibold">{L("記録")}</span>
            <Input
              value={draft.best_record}
              required
              maxLength={200}
              placeholder={L("例: 100m 10秒95(2025年)")}
              onChange={(e) => setDraft((d) => ({ ...d, best_record: e.target.value }))}
            />
            {fieldError("best_record")}
          </label>

          <BestRecordDisplayField name="best-record-display" value={draft.best_record_display} onChange={(v) => setDraft((d) => ({ ...d, best_record_display: v }))} />
          {fieldError("best_record_display")}

          <label className="block space-y-1 text-sm">
            <span className="font-semibold">{L("成績や指導経験")}</span>
            <Textarea
              rows={3}
              value={draft.achievements}
              required
              maxLength={500}
              placeholder={L("例: インターハイ 100m 準決勝")}
              onChange={(e) => setDraft((d) => ({ ...d, achievements: e.target.value }))}
            />
            {fieldError("achievements")}
          </label>

          <label className="block space-y-1 text-sm">
            <span className="font-semibold">{L("SNS・ホームページ")}</span>
            <Textarea
              rows={3}
              required
              value={draft.sns_urls}
              placeholder={"@example\nhttps://example-club.jp/"}
              onChange={(e) => setDraft((d) => ({ ...d, sns_urls: e.target.value }))}
            />
            <span className="block text-xs text-slate-300">{L("SNSのアカウント名やホームページのURLなどを自由に入力できます。1行に1件ずつ、1〜3件（各300文字以内）入力してください。公開後はコーチの紹介に表示されます。")}</span>
            {fieldError("sns_urls")}
          </label>

          <label className="block space-y-1 text-sm">
            <span className="font-semibold">{L("ひとこと")}</span>
            <Input
              value={draft.hitokoto}
              maxLength={100}
              onChange={(e) => setDraft((d) => ({ ...d, hitokoto: e.target.value }))}
            />
            <span className="block text-xs text-slate-300">{L("選手へのひとことを入力できます（任意・100文字以内）。公開後はコーチの紹介に表示されます。")}</span>
            {fieldError("hitokoto")}
          </label>

          {/* 希望価格（任意。本体 #1052）。運営が確認して承認した額が初期価格になる。 */}
          <fieldset className="space-y-2 text-sm">
            <legend className="font-semibold">{L("希望価格（任意）")}</legend>
            <span className="block text-xs text-slate-300">{L("1回あたりの希望価格を円で入力できます（500円以上）。運営が確認して承認した額が、あなたの価格になります。空欄のままでも応募できます。")}</span>
            <label className="block space-y-1">
              <span>{L("スタンダードの希望価格（円）")}</span>
              <Input
                inputMode="numeric"
                value={draft.desired_standard_price}
                placeholder="1000"
                onChange={(e) => setDraft((d) => ({ ...d, desired_standard_price: e.target.value }))}
              />
              {fieldError("desired_standard_price_yen")}
            </label>
            <label className="block space-y-1">
              <span>{L("プレミアムの希望価格（円）")}</span>
              <Input
                inputMode="numeric"
                value={draft.desired_premium_price}
                onChange={(e) => setDraft((d) => ({ ...d, desired_premium_price: e.target.value }))}
              />
              {fieldError("desired_premium_price_yen")}
            </label>
          </fieldset>

          {!application?.photo_url ? (
            <label className="block space-y-1 text-sm">
              <span className="font-semibold">{L("顔写真")}</span>
              <input
                className="block w-full text-sm text-slate-300 file:mr-3 file:rounded-full file:border-0 file:bg-white/15 file:px-3 file:py-2 file:text-sm file:font-semibold file:text-slate-100"
                type="file"
                required
                accept="image/jpeg,image/png,image/webp,image/heic,image/heif"
                onChange={(e) => setPhoto(e.target.files?.[0] ?? null)}
                disabled={pending}
              />
              <span className="block text-xs text-slate-300">{L("顔がはっきり写った写真にしてください。コーチ一覧に載ります。")}</span>
              {fieldError("photo")}
            </label>
          ) : null}
          {message ? (
            <div className="flex items-center gap-3 rounded-xl border border-green-400/40 bg-green-500/15 p-4">
              <svg className="size-6 shrink-0 text-green-400" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={2.5} strokeLinecap="round" strokeLinejoin="round">
                <path d="M22 11.08V12a10 10 0 1 1-5.93-9.14" />
                <polyline points="22 4 12 14.01 9 11.01" />
              </svg>
              <p className="text-sm font-semibold text-green-300">{message}</p>
            </div>
          ) : null}
          <Button type="submit" className="w-full" disabled={pending || (!photo && !application?.photo_url)}>
            {application?.status === "pending" ? L("応募内容を更新する") : L("応募する")}
          </Button>
        </form>
      ) : application ? (
        <dl className="space-y-2 rounded-xl border border-white/20 glass bg-white/10 p-3 text-sm">
          <div>
            <dt className="text-xs text-slate-300">{L("名前")}</dt>
            <dd>{application.name || profile?.nickname || L("未登録")}</dd>
          </div>
          <div>
            <dt className="text-xs text-slate-300">{L("枠")}</dt>
            <dd>{coachTierLabels[application.tier]}</dd>
          </div>
          <div>
            <dt className="text-xs text-slate-300">{L("担当種目")}</dt>
            <dd>{application.events.map((g) => coachEventLabels[g]).join(L("、"))}</dd>
          </div>
          <div>
            <dt className="text-xs text-slate-300">{L("記録")}</dt>
            <dd className="whitespace-pre-wrap">{application.best_record_display === "active_coach" ? L("現役コーチ") : application.best_record}</dd>
          </div>
          <div>
            <dt className="text-xs text-slate-300">{L("成績や指導経験")}</dt>
            <dd className="whitespace-pre-wrap">{application.achievements}</dd>
          </div>
          {(application.sns_urls ?? []).length ? (
            <div>
              <dt className="text-xs text-slate-300">{L("SNS・ホームページ")}</dt>
              <dd className="mt-1 flex flex-wrap items-center gap-1.5">
                {application.sns_urls.map((entry) => <CoachSnsEntry key={entry} value={entry} />)}
              </dd>
            </div>
          ) : null}
          {application.hitokoto ? (
            <div>
              <dt className="text-xs text-slate-300">{L("ひとこと")}</dt>
              <dd className="whitespace-pre-wrap">{application.hitokoto}</dd>
            </div>
          ) : null}
        </dl>
      ) : null}
    </div>
  );
}
