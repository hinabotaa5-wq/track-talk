"use client";
import { validateLength } from "@/lib/validate-length";
import { Textarea } from "@/components/ui/textarea";
import { reviewPlainText } from "@/lib/review-plain-text";
import { TranslationConsentPromptBox } from "@/components/translation-consent";
import { CoachingVideo } from "@/components/coaching-video";
import { privacyHrefForResidence } from "@/lib/legal-links";
import { useResidenceCountry } from "@/components/us-legal-consent";
import { LoadedReferralCard } from "@/components/coaching-referral";
import { L, translateStoredText } from "@/lib/i18n";

import { Button } from "@/components/ui/button";
import { useHeaderBackOverride } from "@/components/header-back-override";
import { PageLoading } from "@/components/page-loading";

import { useAuth } from "@/components/auth-provider";
import { reportConfirmOptions, useConfirm } from "@/components/confirm-dialog";
import { ReviewInfoHistory, ResubmitForm } from "@/components/review-info-request";
import { ReviewWithdrawalNotice } from "@/components/review-withdraw";
import { CoachingConsultations } from "@/components/coaching-consultations";
import { CoachSnsEntry } from "@/components/coach-sns-entry";
import { eventListLabel, coachText } from "@/lib/coaching-display";
import { ReviewResponseView } from "@/components/review-response";
import { PremiumVideoGroups } from "@/components/premium-review";
import { isPremium, isPremiumVideoFormat } from "@/lib/premium";
import { coachEventLabels } from "@/lib/coach-recruit";
import { MinorPurchaseDeclaration } from "@/components/minor-purchase-declaration";
import { PushPermissionGuide } from "@/components/push-permission-guide";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { formatDateTime, formatLocalDateTime, formatTimeLeft } from "@/lib/format";
import { ReviewOrderSummary } from "@/components/review-order-summary";
import { purchaseNoticeShown, useMinorDeclaration } from "@/lib/minor-purchase";
import { availableReviewPayMethods, helpfulLabels, reviewQuestionText, reviewStatusLabels, reviewVideosPurgedNote } from "@/lib/review";
import type { HelpfulAnswer, ReviewPayMethod, ReviewRequest } from "@/lib/types";
import { useNow } from "@/lib/use-now";
import { useActionLock } from "@/lib/use-action-lock";
import Link from "next/link";
import { useParams, useRouter, useSearchParams } from "next/navigation";
import { Suspense, useEffect, useRef, useState } from "react";

const chip = (on: boolean) =>
  `rounded-full border px-3 py-1.5 text-sm transition active:scale-[0.98] disabled:opacity-50 ${
    on ? "border-blue-400 bg-blue-500/30 text-pure-white" : "border-white/25 bg-white/10 text-slate-200"
  }`;

// 返答が届いたあとの操作: 7日後の「役に立ちましたか」、通報。（星評価は廃止）
function ResponseActions({ request, token, onChange }: { request: ReviewRequest; token: string | null; onChange: (r: ReviewRequest) => void }) {
  const [error, setError] = useState("");
  const [reason, setReason] = useState("other");
  const [detail, setDetail] = useState("");
  const [reported, setReported] = useState(request.response_reported ?? false);
  const { pending, acquire, release } = useActionLock();
  const confirmDialog = useConfirm();
  const response = request.response;
  if (!response || response.hidden) return null;
  const helpful = request.rating?.helpful ?? null;

  async function post(path: string, body: unknown) {
    if (!acquire()) return;
    setError("");
    try {
      onChange(await apiFetch<ReviewRequest>(`/v1/coaching/requests/${request.id}/${path}`, { method: "POST", token, body: JSON.stringify(body) }));
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.message : L("送信に失敗しました"));
    } finally {
      release();
    }
  }

  async function report() {
    if (!(await confirmDialog(reportConfirmOptions({ title: L("この返答を運営に通報しますか？") })))) return;
    if (!acquire()) return;
    setError("");
    try {
      await apiFetch("/v1/reports", {
        method: "POST",
        token,
        body: JSON.stringify({ target_type: "review_response", target_id: request.id, reason, detail: detail.trim() }),
      });
      setReported(true);
    } catch (err) {
      if (err instanceof ApiRequestError && err.status === 409) setReported(true);
      else setError(L("通報できませんでした"));
    } finally {
      release();
    }
  }

  return (
    <div className="space-y-5">
      {response.helpful_asked ? (
        <section className="space-y-2">
          <h2 className="text-sm font-semibold">{L("アドバイスは役に立ちましたか")}</h2>
          <div className="flex flex-wrap gap-2">
            {(Object.keys(helpfulLabels) as HelpfulAnswer[]).map((h) => (
              <button key={h} type="button" disabled={pending} aria-pressed={helpful === h} onClick={() => void post("helpful", { helpful: h })} className={chip(helpful === h)}>
                {helpfulLabels[h]}
              </button>
            ))}
          </div>
        </section>
      ) : null}

      {error ? <p className="text-sm text-red-400">{error}</p> : null}
      {reported ? (
        <p className="text-xs text-slate-300">{L("通報しました。運営が確認します。")}</p>
      ) : (
        <fieldset className="space-y-3 text-sm" disabled={pending}>
          <label className="block">{L("通報理由")}
            <select className="mt-1 block w-full rounded-lg bg-slate-900 p-2" value={reason} onChange={e => setReason(e.target.value)}>
              <option value="off_platform_contact">{L("サービス外での直接連絡・連絡先の聞き出し")}</option>
              <option value="child_safety">{L("未成年に関する安全上の問題")}</option>
              <option value="other">{L("その他")}</option>
            </select>
          </label>
          <label className="block">{L("詳細（任意・500文字以内）")}
            <Textarea rows={3} charLimit={500} className="mt-1 block w-full rounded-lg bg-slate-900 p-2" value={detail} onChange={e => setDetail(e.target.value)} />
          </label>
          <button type="button" onClickCapture={validateLength} onClick={() => void report()} className="min-h-11 text-blue-300 underline">{L("この返答を通報する")}</button>
        </fieldset>
      )}
    </div>
  );
}

// 完了した1回プランのあとの導線は「新しい動画で依頼する」だけ（本体 #984）。
// 継続プランは休眠させたので（本体 #1007）、一覧フラグの真偽にかかわらず「継続プランを見る」と「準備中」の表示は出さない。
function CompletedNextSteps({ coachID }: { coachID: string | null }) {
  const again = coachID ? `/coaching/new?coach=${encodeURIComponent(coachID)}` : "/coaching/new";
  return (
    <nav aria-label={L("次の依頼")} className="grid gap-2">
      <Link href={again} className="block min-h-11 w-full rounded-xl bg-blue-600 px-4 py-3 text-center text-sm font-semibold text-pure-white transition active:scale-[0.98]">{L("新しい動画で依頼する")}</Link>
    </nav>
  );
}

// 支払いのあと戻ってきたとき、Stripe からの知らせが届いてコーチを探し始めるまで、何回か読み直す。
const paidPolls = 10;

// お支払いがまだの依頼。支払い方法を選んで、支払い画面を開き直す。
// 開き直しでは紹介コードを受け付けない（#2151）。申込み時に紹介コード割引が付いた依頼は、申込み時の金額のまま支払う。
// 未成年（の可能性がある人）は、開き直すときも購入のたびの宣言にチェックが要る（本体 #1045）。
function PayAgain({ request, token }: { request: ReviewRequest; token: string | null }) {
  const { profile, session } = useAuth();
  const needsDeclaration = purchaseNoticeShown(profile);
  const [error, setError] = useState("");
  const declaration = useMinorDeclaration(session?.user?.email);
  const declared = declaration.checked && !declaration.guardian.emailError;
  const { pending, acquire, release } = useActionLock();

  async function pay(method: ReviewPayMethod) {
    if (needsDeclaration && !declared) {
      setError(L("購入前の注意事項を確認して、チェックを入れてください。"));
      return;
    }
    if (!acquire()) return;
    setError("");
    try {
      const d = await apiFetch<ReviewRequest>(`/v1/coaching/requests/${request.id}/checkout`, {
        method: "POST",
        token,
        body: JSON.stringify({ method, ...declaration.reviewBody(needsDeclaration) }),
      });
      if (d.checkout_url) window.location.assign(d.checkout_url);
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.message : L("お支払いの画面を開けませんでした"));
      release();
    }
  }

  return (
    <section className="space-y-2">
      <p className="text-sm text-slate-200">{L("2時間たってもお支払いがなければ、この依頼は消えます。")}</p>
      {needsDeclaration ? <MinorPurchaseDeclaration guardian={declaration.guardian} checked={declaration.checked} onChange={declaration.setChecked} onShown={declaration.markShown} disabled={pending} /> : null}
      {availableReviewPayMethods.map((m) => (
        <button
          key={m}
          type="button"
          disabled={pending || (needsDeclaration && !declared)}
          onClick={() => void pay(m)}
          className="min-h-11 w-full rounded-md bg-blue-600 px-4 text-sm font-semibold text-pure-white transition active:scale-[0.98] disabled:opacity-50"
        >{L("確定してお支払いへ")}</button>
      ))}
      {error ? <p className="text-sm text-red-400">{error}</p> : null}
    </section>
  );
}

function ReviewCompletionPushGuide({ id, userId, token }: { id: string; userId: string; token: string }) {
  const [available, setAvailable] = useState(false);

  useEffect(() => {
    let active = true;
    void Promise.all([
      apiFetch<{ settings: { category: string; push: boolean }[] }>("/v1/me/notification-settings", { token }),
      apiFetch<{ public_key: string }>("/v1/push/public-key"),
    ]).then(([settings, key]) => {
      if (active && key.public_key && settings.settings.some((setting) => setting.category === "review" && setting.push)) {
        setAvailable(true);
      }
    }).catch(() => {
      // 返却通知を使えることが確認できたときだけ案内する。
    });
    return () => { active = false; };
  }, [token]);

  return available ? <PushPermissionGuide userId={userId} token={token} completedReviewId={id} /> : null;
}

// 送った添削の依頼と、届いた返答。
function ReviewRequestView() {
  const { session, token, loading } = useAuth();
  const residenceCountry = useResidenceCountry(token);
  const router = useRouter();
  const { id } = useParams<{ id: string }>();
  const paid = useSearchParams().get("paid") === "1";
  const [polls, setPolls] = useState(0);
  const [request, setRequest] = useState<ReviewRequest | null>(null);
  const [error, setError] = useState("");

  const [cancelError, setCancelError] = useState("");
  const now = useNow();
  const { pending: canceling, acquire: acquireCancel, release: releaseCancel } = useActionLock();
  const confirmDialog = useConfirm();
  const rootRef = useRef<HTMLDivElement>(null);

  // 下部リンク（お問い合わせ・プライバシー）から戻ると、画面が真っ暗なまま再描画が止まり、
  // タップやスクロールで戻ることがある（本体 #2095）。詳細が描かれた直後と、履歴キャッシュから
  // 戻ったときに、一瞬だけ合成レイヤーを作って外し、再描画を促す。見た目と配置は変えない。
  const loadedRequestID = request?.id;
  useEffect(() => {
    if (!loadedRequestID) return;
    const repaint = () => {
      const root = rootRef.current;
      if (!root) return;
      root.style.transform = "translateZ(0)";
      requestAnimationFrame(() => requestAnimationFrame(() => {
        if (rootRef.current === root) root.style.transform = "";
      }));
    };
    repaint();
    window.addEventListener("pageshow", repaint);
    return () => window.removeEventListener("pageshow", repaint);
  }, [loadedRequestID]);

  async function cancelReview() {
    if (!await confirmDialog({
      title: request && isPremium(request) ? L("プレミアムの依頼をキャンセルしますか？") : L("スタンダードの依頼をキャンセルしますか？"),
      body: request?.status === "awaiting_payment"
        ? L("まだお支払いは済んでいません。取り消すと、この依頼ではお支払いができなくなります。")
        : L("お支払いは全額返金・取消し、割引クーポンは返還します。"),
      confirmLabel: L("依頼をキャンセルする"),
      cancelLabel: L("戻る"),
    }) || !acquireCancel()) return;
    setCancelError("");
    const path = `/v1/coaching/requests/${id}`;
    try {
      setRequest(await apiFetch<ReviewRequest>(`${path}/cancel`, { method: "POST", token }));
    } catch (err) {
      if (err instanceof ApiRequestError && err.status === 409) {
        const latest = await apiFetch<ReviewRequest>(path, { token }).catch(() => null);
        if (latest) setRequest(latest);
        // コーチが対応を始めていたら、その旨の赤字一本だけを出す（本体 #2095）。
        // API の「この依頼はいまキャンセルできません」を重ねて出さない。
        if (!latest?.started_at) setCancelError(err.message);
      } else {
        setCancelError(err instanceof ApiRequestError ? err.message : L("依頼をキャンセルできませんでした"));
      }
    } finally {
      releaseCancel();
    }
  }

  useEffect(() => {
    if (!loading && !session) {
      router.replace(`/login?next=${encodeURIComponent(window.location.pathname)}`);
    }
  }, [loading, session, router]);

  useEffect(() => {
    if (!token || !id) return;
    let cancelled = false;
    // お支払い待ちの間は、支払い画面から戻った URL（?paid=1）だけで成否を決めず、Stripe の実際の状態をサーバーで確かめる。
    // 確かめられなかったときは、Webhook が届くのを待つ（読み直しは下の paidPolls）。
    async function read() {
      let d = await apiFetch<ReviewRequest>(`/v1/coaching/requests/${id}`, { token });
      if (!d.health_hold && d.status === "awaiting_payment") {
        try {
          const synced = await apiFetch<ReviewRequest>(`/v1/coaching/requests/${id}/payment/sync`, { method: "POST", token });
          if (synced.status !== "awaiting_payment") d = await apiFetch<ReviewRequest>(`/v1/coaching/requests/${id}`, { token });
        } catch { /* Webhook の到着を待つ。 */ }
      }
      return d;
    }
    read()
      .then((d) => {
        if (!cancelled) setRequest(d);
      })
      .catch((err) => {
        if (!cancelled) setError(err instanceof ApiRequestError && err.status === 404 ? L("依頼が見つかりません") : L("読み込みに失敗しました"));
      });
    return () => {
      cancelled = true;
    };
  }, [token, id, polls]);

  const feedbackDestination = !loading && session && !error && request?.id === id && request.response &&
    (request.status === "returned" || request.status === "clarifying") && !request.feedback_submitted
    ? `/coaching/requests/${id}/feedback` : null;
  useHeaderBackOverride(`/coaching/requests/${id}`, feedbackDestination);

  const waitingForPayment = paid && request?.status === "awaiting_payment" && polls < paidPolls;
  useEffect(() => {
    if (!waitingForPayment) return;
    const t = window.setTimeout(() => setPolls((n) => n + 1), 2000);
    return () => window.clearTimeout(t);
  }, [waitingForPayment, polls]);

  if (error) return <p className="text-sm text-red-400">{error}</p>;
  if (loading || !session || !request) return <PageLoading screen label={L("読み込み中...")} />;
  if (request.health_hold) return <p role="status" className="mx-auto max-w-md rounded-xl border p-4">{L("運営が内容を確認しています")}</p>;

  const waiting = request.status === "queued" || request.status === "offered" || request.status === "in_review";
  const completedPayment = request.payment?.status === "authorized" || request.payment?.status === "captured";
  const offerPushGuide = paid && request.id === id && completedPayment && (waiting || request.status === "needs_info");

  const active = request.status === "in_review" || request.status === "needs_info";
  const deadline = request.status === "needs_info" ? request.info_request?.resubmit_by : request.due_at;
  const canCancel = request.status === "awaiting_payment" || (active && !request.started_at && !!deadline && now !== null && Date.parse(deadline) > now);

  return (
    <div ref={rootRef} className="mx-auto max-w-md space-y-5">
      {request.health_masked ? <p role="status" className="rounded-xl border p-3 text-sm">{L("依頼の記入内容は運営により削除されました。")}</p> : null}
      {/* 支払い画面から戻った直後は、まず支払いが済んだことを出す（点検 2026-12-22 L4。以前は紹介の案内が先頭に来て、済んだのか分かりにくかった）。 */}
      {paid && request.id === id && completedPayment ? (
        <p role="status" className="rounded-xl border border-emerald-300/40 bg-emerald-400/10 p-3 text-sm font-semibold text-emerald-100">{L("お支払いが完了し、依頼を受け付けました。")}</p>
      ) : null}
      {offerPushGuide && token ? <ReviewCompletionPushGuide key={`${session.user.id}:${id}`} id={id} userId={session.user.id} token={token} /> : null}
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0 space-y-1">
          {isPremium(request) ? (
            <h1 className="text-2xl font-bold">{L("プレミアム")}</h1>
          ) : (
            <h1 className="text-2xl font-bold">{L("スタンダード")}</h1>
          )}
          <p className="text-sm text-slate-300">{L("送った日時 {v0}", { v0: formatDateTime(request.created_at) })}</p>
          {isPremium(request) ? <p className="text-sm text-slate-300">{eventListLabel((request.events?.length ? request.events : [request.event]).map((event) => coachEventLabels[event]))}</p> : null}
          {/* 状態と期限は色に頼らずテキストで出す（CM-13、WCAG 2.2 AA 1.4.1）。 */}
          <p className="text-sm font-semibold text-slate-100">{L("状態: {v0}", { v0: request.canceled_at ? L("依頼をキャンセルしました") : request.withdrawal ? L("コーチの都合で終了しました") : request.status === "in_review" && !request.started_at ? L("着手待ち") : reviewStatusLabels[request.status] })}</p>
          {request.status === "in_review" ? (
            <DeadlineLine text={L("回答期限: {v0}", { v0: formatDateTime(request.due_at) })} iso={request.due_at} now={now} />
          ) : null}
          {request.status === "needs_info" && request.info_request ? (
            <DeadlineLine text={L("再提出期限: {v0}", { v0: formatDateTime(request.info_request.resubmit_by) })} iso={request.info_request.resubmit_by} now={now} />
          ) : null}
          <ReviewOrderSummary request={request} />
        </div>
      </div>
      <aside className="space-y-1 rounded-xl border border-white/20 p-3 text-sm leading-6">
        <p>{L("コーチからサービス外（SNSのDMなど）で直接連絡が来たり、連絡先を聞かれたりしたら、応じずに運営へお知らせください。")}</p>
        <Link className="text-blue-300 underline" href="/contact#child-safety">{L("運営に通報・相談する")}</Link>
      </aside>
      {/* 紹介の案内は支払いの済んだ申込みに出す（#2088：クーポン利用・紹介コード割引購入でも出す。#2095 と同じ最終形）。
          状態と注文内容の下に置き、依頼そのものの情報を先に読めるようにする（点検 L4）。 */}
      {completedPayment ? <LoadedReferralCard token={token} variant="compact" /> : null}

      <TranslationConsentPromptBox prompt={request.translation_consent_prompt} coachName={request.coach?.name ?? request.requested_coach_name ?? L("名前なし")} kind={isPremium(request) ? "premium" : "standard"} />
      {canCancel ? (
        <div className="space-y-1">
          <Button type="button" variant="secondary" disabled={canceling} onClick={() => void cancelReview()}>{L("依頼をキャンセルする")}</Button>
          <p className="text-xs text-slate-300">{request.status === "awaiting_payment" ? L("まだお支払いは済んでいません。") : L("コーチが着手する前はキャンセルできます。")}</p>
        </div>
      ) : null}
      {active && request.started_at ? (
        <p className="text-sm font-semibold text-red-400">{L("コーチが対応を始めたため、キャンセルできません。")}</p>
      ) : null}
      {cancelError ? <p role="alert" className="text-sm text-red-400">{cancelError}</p> : null}
      {request.requested_coach_id && !(request.response && request.coach) && request.status === "expired" ? <Link href="/coaching/new" className="inline-block text-sm text-blue-300 underline">{L("別のコーチを選んで申し込む")}</Link> : null}

      {request.status === "awaiting_payment" ? (
        waitingForPayment ? (
          <p className="text-sm text-slate-100">{L("お支払いを確かめています。このままお待ちください。")}</p>
        ) : (
          <PayAgain request={request} token={token} />
        )
      ) : null}

      {request.withdrawal ? <ReviewWithdrawalNotice withdrawal={request.withdrawal} paid={Boolean(request.payment)} /> : null}
      {request.info_request ? <ReviewInfoHistory info={request.info_request} viewer="requester" body={coachText(request.info_request.body, request.info_request_ja, request.info_request_en, { mine: false, state: request.info_request_ja_translation_state, altState: request.info_request_en_translation_state })} /> : null}
      {request.status === "needs_info" ? <ResubmitForm request={request} token={token} onChange={setRequest} /> : null}

      <section aria-label={L("依頼内容")} className="space-y-3 rounded-2xl border border-white/20 glass bg-white/5 p-4">
        <h2 className="text-sm font-semibold text-slate-300">{L("依頼内容")}</h2>
        {/* プレミアム（本体 #1053）は、動画を枠ごとにまとめ、動画ごとの入力を併記する。相談内容の自由記述はない。 */}
        {isPremium(request) ? (
          <>
            <PremiumAthleteInfo request={request} />
            <PremiumVideoGroups groups={request.premium_groups ?? []} purgedNote={request.videos_purged ? reviewVideosPurgedNote() : null} format={isPremiumVideoFormat(request) ? "video" : "group"} />
          </>
        ) : request.video_url ? (
          <CoachingVideo
            src={request.video_url}
            poster={request.thumbnail_url || undefined}
            controls
            playsInline
            preload="metadata"
            className="mx-auto w-full max-w-[260px] max-h-[300px] rounded-xl bg-black"
          />
        ) : request.videos_purged ? (
          <p className="text-sm text-slate-200">{reviewVideosPurgedNote()}</p>
        ) : null}
        {isPremium(request) ? null : (
          <div className="space-y-1">
            {/* 動画の中でどの選手か（本体 #1175）。自分が何と送ったか確かめられるように、動画の下・相談内容の上に出す。値の無い既存依頼では出さない。 */}
            {request.subject_description ? (
              <dl data-testid="review-subject-description" className="space-y-0.5 pb-1">
                <dt className="text-xs font-semibold text-slate-300">{L("動画の中でどの選手か")}</dt>
                <dd className="whitespace-pre-wrap break-words text-sm">{translateStoredText(request.subject_description)}</dd>
              </dl>
            ) : null}
            <p className="whitespace-pre-wrap break-words text-sm">{reviewPlainText(reviewQuestionText(request))}</p>
          </div>
        )}
      </section>

      {request.response ? (
        <>
          <ReviewResponseView response={request.response} viewer="requester" coach={request.coach} premiumGroups={isPremium(request) ? request.premium_groups ?? [] : undefined} premiumVideosPurgedNote={request.videos_purged ? reviewVideosPurgedNote() : null} premiumFormat={isPremiumVideoFormat(request) ? "video" : "group"} />
          {/* 担当コーチの SNS・ホームページ（本体 #1124）。コーチ詳細と同じ部品・同じリンク仕様。登録が無ければ欄ごと出さない。 */}
          {request.coach?.sns_urls?.length ? (
            <section aria-label={L("SNS・ホームページ")} className="space-y-2 rounded-2xl border border-white/20 glass bg-white/5 p-4">
              <h2 className="text-xs text-slate-300">{L("SNS・ホームページ")}</h2>
              <div className="flex flex-wrap gap-1.5">
                {request.coach.sns_urls.map((entry) => <CoachSnsEntry key={entry} value={entry} />)}
              </div>
            </section>
          ) : null}
          <ResponseActions request={request} token={token} onChange={setRequest} />
          {/* 追加質問は販売を終了した（本体 #984）。販売終了前に購入した分だけを記録として出す（新規の購入・入力欄は出さない）。 */}
          {id ? <CoachingConsultations rootID={id} kind="review" token={token} /> : null}
        </>
      ) : null}

      {request.status === "returned" ? <CompletedNextSteps coachID={request.coach?.id ?? null} /> : null}

      {/* 取消・返金・品質・苦情・プライバシーの導線は、購入導線と同程度に見つけやすくする（CM-13）。 */}
      <nav aria-label={L("取消・返金・品質・苦情について")} className="space-y-2 rounded-2xl border border-white/20 glass bg-white/5 p-4">
        <h2 className="text-sm font-semibold text-slate-300">{L("取消・返金・品質・苦情について")}</h2>
        <div className="flex flex-col gap-2">
          <Link href="/me/coaching/requests" className="flex min-h-11 items-center rounded-xl border border-white/25 bg-white/10 px-4 py-3 text-sm font-semibold text-blue-300 transition active:scale-[0.98]">{L("自分の依頼一覧を見る")}</Link>
          <Link href={`/me/contact?request=${encodeURIComponent(id)}`} className="flex min-h-11 items-center rounded-xl border border-white/25 bg-white/10 px-4 py-3 text-sm font-semibold text-blue-300 transition active:scale-[0.98]">{L("取消・返金・苦情はお問い合わせください")}</Link>
          <Link href={privacyHrefForResidence(residenceCountry)} className="flex min-h-11 items-center rounded-xl border border-white/25 bg-white/10 px-4 py-3 text-sm font-semibold text-blue-300 transition active:scale-[0.98]">{L("プライバシーについて")}</Link>
        </div>
      </nav>

    </div>
  );
}

// プレミアムの申込全体の入力（自己ベスト・目標タイム）。値のある項目だけ出す。
function PremiumAthleteInfo({ request }: { request: ReviewRequest }) {
  const rows = [
    { label: L("自己ベスト"), value: request.pb },
    { label: L("目標タイム"), value: request.goal_time },
  ].filter((row): row is { label: string; value: string } => Boolean(row.value));
  if (rows.length === 0) return null;
  return (
    <dl aria-label={L("選手情報")} className="space-y-2">
      {rows.map((row) => (
        <div key={row.label} className="space-y-0.5">
          <dt className="text-xs font-semibold text-slate-300">{row.label}</dt>
          <dd className="whitespace-pre-wrap break-words text-sm">{reviewPlainText(row.value)}</dd>
        </div>
      ))}
    </dl>
  );
}

export default function ReviewRequestPage() {
  return (
    <Suspense fallback={<PageLoading screen label={L("読み込み中...")} />}>
      <ReviewRequestView />
    </Suspense>
  );
}

// 期限の行。日本時間を主に、端末が日本時間以外なら現地時刻を併記し、残り時間を付ける（#2294 F-4、コーチ側 #2286 と同じ形）。
// 端末のタイムゾーンと「いま」に依存するので、useNow が入るまで（サーバー描画とハイドレーションの間）は日本時間だけを出す。
function DeadlineLine({ text, iso, now }: { text: string; iso: string; now: number | null }) {
  const local = now !== null ? formatLocalDateTime(iso) : null;
  return (
    <p className="text-sm text-slate-300">
      {text}
      {local ? <> · {L("あなたの現地時刻")}: {local}</> : null}
      {now !== null ? <> · {formatTimeLeft(iso, now)}</> : null}
    </p>
  );
}
