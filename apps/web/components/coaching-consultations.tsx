"use client";
import { validateLength } from "@/lib/validate-length";
import { CoachingVideo } from "@/components/coaching-video";
import { L } from "@/lib/i18n";

import { DownloadCoachingText } from "@/components/coaching-messages";
import { ContactNotice, useSolicitationGuard } from "@/components/contact-notice";
import { WorkOrderTermsView, WorkOrderView } from "@/components/work-order-terms";
import { reportConfirmOptions, useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { MinorPurchaseDeclaration } from "@/components/minor-purchase-declaration";
import { ForeignCoachConsent } from "@/components/foreign-coach-consent";
import { TranslationConsent, TranslationConsentPromptBox } from "@/components/translation-consent";
import { isTranslationConsentFieldError, translationConsentBody, translationConsentNeeded } from "@/lib/translation-consent";
import { foreignCoachConsentBody, isForeignCoach } from "@/lib/foreign-coach-consent";
import { useAuth } from "@/components/auth-provider";
import { ReviewPayNotice } from "@/components/review-pay-notice";
import { apiFetch, apiErrorText, ApiRequestError } from "@/lib/api";
import { eagerVideoQuery, uploadVideoToCloudinary, type CloudinarySignature } from "@/lib/cloudinary-upload";
import { canClarify, consultationStatus, type Consultation, type ConsultationRoom } from "@/lib/coaching-consultations";
import { athleteText, coachText, originalTextClass, type DisplayedText } from "@/lib/coaching-display";
import { TranslationNotices } from "@/components/translation-notice";
import { coachingConsultationEnabled, coachingMessagingEnabled, consultationClosedNote, messagingClosedNote } from "@/lib/features";
import { formatChatDateTime, formatDateTime, formatDisplayPrice, formatYen } from "@/lib/format";
import { purchaseNoticeShown, useMinorDeclaration } from "@/lib/minor-purchase";
import { maxReviewSeconds, tooLong, videoDuration } from "@/lib/review";
import { useActionLock } from "@/lib/use-action-lock";
import Link from "next/link";
import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";

// 下書きはサーバーに保存してから購入へ進む。購入後も同じ部屋で再開できる。
// 動画添削のあとの追加質問（kind="review"）は販売を終了した（本体 #984）。販売終了前に購入された分（1つの添削につき質問1回・回答1回の
// 一方通行、1回500円の都度払い）を記録として出し、コーチの受諾・回答だけを残す。新しい質問の入力欄・購入導線は出さない。
// 継続プランの追加相談も購入済みの履歴を表示する。
export function CoachingConsultations({ rootID, kind, token, guardianToken }: { rootID: string; kind: "review" | "contract"; token: string | null; guardianToken?: string }) {
  const base = guardianToken ? `/v1/guardian/${encodeURIComponent(guardianToken)}` : "/v1/coaching";
  const roomPath = `${base}/${kind === "review" ? (guardianToken ? "reviews" : "requests") : "contracts"}/${rootID}/consultations`;
  const [data, setData] = useState<ConsultationRoom | null>(null);
  const [error, setError] = useState("");
  // 動画添削のあとの追加質問の支払いで、購入前チェックを出す相手か（本体 #1045。未成年の可能性がある人だけ）。
  const { profile } = useAuth();
  const noticeShown = purchaseNoticeShown(profile);
  const load = useCallback(async () => {
    const d = await apiFetch<ConsultationRoom>(roomPath, { token });
    setData(d);
  }, [roomPath, token]);
  useEffect(() => {
    let live = true;
    const refresh = () => { apiFetch<ConsultationRoom>(roomPath, { token }).then((d) => { if (live) setData(d); }).catch((e) => { if (live) setError(apiErrorText(e, L(kind === "review" ? "追加質問を読み込めませんでした" : "追加相談を読み込めませんでした"))); }); };
    refresh(); window.addEventListener("focus", refresh);
    // 動画添削のあとの追加質問は1往復で終わるので、会話のような定期更新はしない（フォーカス時の読み直しだけ）。
    const timer = kind === "review" ? null : window.setInterval(refresh, 30000);
    return () => { live = false; if (timer) window.clearInterval(timer); window.removeEventListener("focus", refresh); };
  }, [roomPath, token, kind]);
  if (!data) return error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null;
  // ゲートが閉じている間は、過去の相談がある添削だけ記録として出す（送る欄は出さない）。
  // 追加質問は販売終了なので、購入済み（下書き以外）が無い添削では枠ごと出さない。
  if (kind === "review" && data.consultations.every((c) => c.status === "draft")) return null;
  // コーチは添削の担当本人なので、動画添削のあとの追加質問の選手向け説明は出さない。
  // 選手から質問が届くまで（相談なし・選手の下書きだけ）は枠ごと出さない。届いたあとは受諾・回答のためにカードだけを出す。
  const coachReview = kind === "review" && data.role === "coach";
  if (coachReview && data.consultations.every((c) => c.status === "draft")) return null;
  const open = data.consultations.some((c) => ["draft", "awaiting_payment", "offered", "in_review"].includes(c.status));
  const draft = data.consultations.find((c) => c.status === "draft" && !c.purged);
  const sendEnabled = kind === "review" ? coachingConsultationEnabled : coachingMessagingEnabled;
  const heading = kind === "review" ? L("追加質問") : L("追加相談");
  const canCompose = kind === "contract" && !data.sales_ended && sendEnabled && data.role === "requester";
  const canExport = kind === "contract" && !guardianToken &&
    (data.role === "requester" || data.role === "coach" && !isForeignCoach(data.coach_country_code)) &&
    data.consultations.some((c) => !c.hidden && !c.purged && ["answered", "offered", "in_review", "declined"].includes(c.status));
  return <section className="space-y-4 rounded-2xl border border-white/20 bg-white/5 p-4" aria-label={heading}>
    <h2 className="font-bold">{heading}</h2>
    {kind === "review" ? <p className="text-xs text-slate-300">{L("追加質問の販売は終了しました。販売終了前に購入した追加質問は、購入時の条件のとおり扱います。")}</p> : null}
    {kind === "contract" ? <>
    <p className="text-sm text-slate-200">{L("購入済みの追加相談は、質問1件にコーチが1回答えます。回答への確認は7日以内に1回無料です。")}</p>
    <p className="text-xs text-slate-300">{L("コーチの受諾は24時間以内、受諾後の回答は12時間以内。辞退・未回答の期限切れは全額返金します。文章の保存期間は双方の再同意によって決まります。")}</p>
    {data.sales_ended ? <p className="text-xs text-slate-300">{L("継続プランの追加相談は販売を終了しました")}</p> : null}
    </> : null}
    {data.role === "requester" ? <TranslationConsentPromptBox prompt={data.translation_consent_prompt} coachName={data.coach_display_name ?? L("名前なし")} kind="consultation" onAgreed={() => void load()} /> : null}
    {data.consultations.filter((c) => c.status !== "draft").map((c) => <ConsultationCard key={c.id} consultation={c} kind={kind} sendEnabled={sendEnabled} salesEnded={Boolean(data.sales_ended)} role={data.role} base={base} token={token} guardian={!!guardianToken} reload={load} needsDeclaration={kind === "review" && c.funding === "cash" && noticeShown} />)}
    {canExport ? <DownloadCoachingText id={rootID} exportPath={`/v1/coaching/contracts/${rootID}/messages/export?scope=consultations`} label={L("追加相談の文章をダウンロード")} token={token} /> : null}
    {!sendEnabled ? <p className="text-xs text-slate-300">{kind === "review" ? L(consultationClosedNote) : L(messagingClosedNote)}</p> : null}
    {canCompose && (draft || data.can_purchase && !open) ? <ConsultationDraft key={draft?.id ?? "new"} kind={kind} draft={draft} roomPath={roomPath} token={token} minor={draft?.minor ?? !!data.minor} price={draft?.price_yen ?? data.price_yen} requiresVideo={data.requires_video} coachName={data.coach_display_name} coachCountry={data.coach_country_code} coachLocale={data.coach_locale} reload={load} /> : null}
    {canCompose && !data.can_purchase && !draft && !open ? <p className="text-xs text-slate-300">{L(data.block_reason)}</p> : null}
    {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
  </section>;
}

// 追加質問・追加相談の価格は、選手・保護者側では英語表示のときドルで見せる（本体 #1085、英語化残件）。
// コーチ側は報酬の基準なので円のまま。
function consultationPrice(_kind: "review" | "contract", role: ConsultationRoom["role"], yen: number) {
  return role !== "coach" ? formatDisplayPrice(yen) : formatYen(yen);
}

async function uploadVideo(file: File, token: string | null): Promise<string> {
  if (file.size > 100 * 1024 * 1024) throw new Error(L("動画は100MB以内にしてください"));
  if (tooLong(await videoDuration(file))) throw new Error(L("動画は{maxReviewSeconds}秒以内にしてください", { maxReviewSeconds }));
  const signed = await apiFetch<CloudinarySignature>(`/v1/uploads/coaching-video${eagerVideoQuery}`, { method: "POST", token });
  const uploaded = await uploadVideoToCloudinary(file, signed, token, () => {});
  if (uploaded.public_id !== signed.public_id) throw new Error(L("アップロードに失敗しました"));
  return uploaded.public_id;
}
function ConsultationDraft({ kind, draft, roomPath, token, price, requiresVideo, coachName, coachCountry, coachLocale, reload }: {
  kind: "review" | "contract"; draft?: Consultation; roomPath: string; token: string | null; minor: boolean; price: number; requiresVideo: boolean; coachName?: string; coachCountry?: string; coachLocale?: string; reload: () => Promise<void>;
}) {
  // 未成年（の可能性がある人）が動画添削のあとの追加質問をその場で払うときは、購入のたびの宣言が要る（本体 #1045）。
  // 送るたびにチェックなしから始める。動画添削のあとの追加質問は都度払いのみなので funding はつねに cash。
  const { profile } = useAuth();
  const needsDeclaration = kind === "review" && purchaseNoticeShown(profile);
  const declaration = useMinorDeclaration();
  const declared = declaration.checked;
  const [foreignConsent, setForeignConsent] = useState(false);
  const needsForeignConsent = isForeignCoach(coachCountry);
  // 翻訳同意（本体 #2023）。言語が異なるコーチへの相談ごとに黄色枠で必須にし、未チェックから始める。
  const [translationConsent, setTranslationConsent] = useState(false);
  const [translationForced, setTranslationForced] = useState(false);
  const needsTranslationConsent = translationConsentNeeded(coachLocale, translationForced);
  const [body, setBody] = useState(draft?.question ?? "");
  const [file, setFile] = useState<File | null>(null);
  const [videoID, setVideoID] = useState(draft?.video_public_id ?? "");
  const [error, setError] = useState("");
  const requestKey = useRef(draft?.request_key ?? crypto.randomUUID());
  const { pending, acquire, release } = useActionLock();
  const guard = useSolicitationGuard();
  async function submit() {
    if (!guard.allow(body)) return;
    if (needsDeclaration && !declared) { setError(L("購入前の注意事項を確認して、チェックを入れてください。")); return; }
    if (needsForeignConsent && !foreignConsent) { setError(L("海外のコーチへデータを渡すことへの同意が必要です。説明を確認して、チェックを入れてください。")); return; }
    if (needsTranslationConsent && !translationConsent) { setError(L("言語が異なるコーチへのお申し込みには、翻訳への同意が必要です。説明を確認して、チェックを入れてください")); return; }
    if (!acquire()) return;
    setError("");
    try {
      let video = videoID;
      if (file) { video = await uploadVideo(file, token); setVideoID(video); setFile(null); }
      const saved = await apiFetch<{ consultation: Consultation }>(roomPath, { method: "POST", token, body: JSON.stringify({ request_key: requestKey.current, body, video_public_id: video, ...foreignCoachConsentBody(needsForeignConsent, foreignConsent), ...translationConsentBody(needsTranslationConsent, translationConsent) }) });
      const result = await apiFetch<{ checkout_url?: string }>(`/v1/coaching/consultations/${saved.consultation.id}/submit`, { method: "POST", token, body: JSON.stringify({ ...declaration.body(needsDeclaration), ...foreignCoachConsentBody(needsForeignConsent, foreignConsent), ...translationConsentBody(needsTranslationConsent, translationConsent) }) });
      if (result.checkout_url) { window.location.assign(result.checkout_url); return; }
      await reload();
    } catch (e) {
      if (isTranslationConsentFieldError(e) || (e instanceof ApiRequestError && e.code === "translation_consent_required")) setTranslationForced(true);
      setError(apiErrorText(e, e instanceof Error ? e.message : L("送信できませんでした")));
    } finally { release(); }
  }
  return <div className="space-y-3">
    <p className="text-sm font-semibold">{L("{v0} / 質問1件と回答1件", { v0: consultationPrice(kind, "requester", price) })}</p>
    <ConsultationTermsNote kind={kind} />
    <ContactNotice />
    {guard.warning}
    <Textarea aria-label={L(kind === "review" ? "追加質問の質問" : "追加相談の質問")} value={body} onChange={(e) => setBody(e.target.value)} charLimit={2000} disabled={pending} placeholder={L("新しく相談したいこと")} />
    <label className="block rounded-xl border border-white/25 bg-white/10 p-3 text-xs text-slate-200">{L("動画（60秒・100MB以内")}{requiresVideo ? L("、必須") : L("、任意")}{L("）")}<input type="file" accept="video/*" disabled={pending} onChange={(e) => setFile(e.target.files?.[0] ?? null)} className="mt-2 block w-full text-sm text-slate-300 file:mr-3 file:rounded-full file:border-0 file:bg-white/15 file:px-3 file:py-2 file:text-sm file:font-semibold file:text-slate-100" /></label>
    {videoID && !file ? <p className="text-xs text-slate-300">{L("保存済みの動画を添付します。")}<button type="button" disabled={pending} onClick={() => setVideoID("")} className="underline">{L("外す")}</button></p> : null}
    <p className="text-xs text-slate-300">{kind === "review" ? L("下書きは7日間保存します。送信後は変更できません。") : L("購入前に下書きを7日間保存します。送信後は内容を変更できません。{v0}", { v0: L("18歳未満の方のパーソナル指導の相談は、保護者が支払います。") })}</p>
    {kind === "review" ? <ReviewPayNotice /> : null}
    <ForeignCoachConsent coachName={coachName ?? L("名前なし")} countryCode={coachCountry} kind="consultation" checked={foreignConsent} onChange={setForeignConsent} disabled={pending} />
    <TranslationConsent show={needsTranslationConsent} coachName={coachName ?? L("名前なし")} kind="consultation" checked={translationConsent} onChange={setTranslationConsent} disabled={pending} />
    {needsDeclaration ? <MinorPurchaseDeclaration checked={declared} onChange={declaration.setChecked} onShown={declaration.markShown} disabled={pending} /> : null}
    <Button type="button" disabled={pending || !body.trim() && !file && !videoID || (needsDeclaration && !declared) || (needsForeignConsent && !foreignConsent) || (needsTranslationConsent && !translationConsent)} onClickCapture={validateLength} onClick={() => void submit()}>{pending ? L("保存・送信中…") : L("質問する（{v0}）", { v0: consultationPrice(kind, "requester", price) })}</Button>
    {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
  </div>;
}
// 購入の前に、1回の購入で相談できる範囲と、契約の相手・支払い先を示す（利用規約の第6条と第8条に合わせる）。
export function ConsultationTermsNote({ kind }: { kind: "review" | "contract" }) {
  if (kind === "review") {
    return <div className="space-y-1 text-xs leading-5 text-slate-300">
      <p>{L("回答がないまま終わった場合に限り、もう1回だけ購入できます。提供・お支払いは TrackTalk の運営者です（回答はコーチに委託します）。")}</p>
    </div>;
  }
  return <div className="space-y-1 text-xs leading-5 text-slate-300">
    <p>{L("このプランの追加相談の契約の相手はコーチで、料金もコーチが決めます。1回の購入で相談できるのは、新しい質問1件とコーチの回答1件の1回限りです（回答への確認は7日以内に1回無料）。さらに相談するときは、改めて購入してください。")}</p>
    <p>{L("代金を請求する権利はコーチにあり、TrackTalk の運営者はコーチから代理受領の権限を受けて代金を受け取ります。運営者へ支払った時点でコーチへの支払いは済み、コーチから同じ代金を重ねて請求されることはありません。")}</p>
  </div>;
}
// 見た目だけのチャット風吹き出し。動画添削のあとの追加質問（review）とサポートプランの追加相談（contract）で
// 表示部品を共有し、デザインが二重定義でずれないようにする。実質（回数・期限・一方通行）は変えない。
// 閲覧者本人の発言は右（bg-blue-500/25・rounded-br-sm）、相手の発言は左（bg-white/10・rounded-bl-sm）。
// 選手（requester）は質問・確認が右、コーチ（coach）は回答・補足が右。保護者（guardian）は質問・確認を右、回答・補足を左のまま。
// 話者ラベルは出さず、吹き出し内の先頭に年なしの日本時間だけを置く。
function ChatBubble({ side, at, children }: { side: "right" | "left"; at?: string | null; children: ReactNode }) {
  return <div className={side === "right" ? "flex justify-end" : "flex justify-start"}>
    <div className={side === "right" ? "max-w-[85%] rounded-xl rounded-br-sm bg-blue-500/25 px-3 py-2" : "max-w-[85%] rounded-xl rounded-bl-sm bg-white/10 px-3 py-2"}>
      {at ? <time dateTime={at} className="block text-xs text-slate-300">{formatChatDateTime(at)}</time> : null}
      {children}
    </div>
  </div>;
}
// 訳があれば訳を主に、原文を直下に小さく併記する（本体 #916）。
// 自動翻訳ラベル・準備中・失敗は吹き出し（ブロック）ごとに1回だけ出す（本体 #1567）。
function Translated({ shown }: { shown: DisplayedText }) {
  return <>
    <p className="whitespace-pre-wrap text-sm">{shown.text}</p>
    {shown.original !== null ? <p lang={shown.originalLang} className={originalTextClass}>{shown.original}</p> : null}
    <TranslationNotices states={[shown.state]} />
  </>;
}
function ConsultationCard({ consultation: c, kind, sendEnabled, salesEnded, role, base, token, guardian, reload, needsDeclaration }: { consultation: Consultation; kind: "review" | "contract"; sendEnabled: boolean; salesEnded: boolean; role: ConsultationRoom["role"]; base: string; token: string | null; guardian: boolean; reload: () => Promise<void>; needsDeclaration: boolean }) {
  // 支払い画面を開き直すときも、未成年（の可能性がある人）は毎回チェックが要る（本体 #1045）。
  const declaration = useMinorDeclaration();
  const declared = declaration.checked;
  const [body, setBody] = useState(""); const [file, setFile] = useState<File | null>(null); const [error, setError] = useState(""); const [reported, setReported] = useState(false);
  const { pending, acquire, release } = useActionLock(); const confirmDialog = useConfirm();
  const guard = useSolicitationGuard();
  async function act(action: string) {
    if (action !== "checkout" && action !== "accept" && action !== "decline" && !guard.allow(body)) return;
    if (!acquire()) return; setError("");
    try {
      const video = action === "answer" && file ? await uploadVideo(file, token) : "";
      const payload = action === "checkout" ? declaration.body(needsDeclaration) : { body, video_public_id: video };
      const result = await apiFetch<{ checkout_url?: string }>(`${base}/consultations/${c.id}/${action}`, { method: "POST", token, body: JSON.stringify(payload) });
      if (result.checkout_url) { window.location.assign(result.checkout_url); return; }
      setBody(""); setFile(null); await reload();
    } catch (e) { setError(apiErrorText(e, L("送信できませんでした"))); } finally { release(); }
  }
  async function report() {
    if (!(await confirmDialog(reportConfirmOptions({ title: L(kind === "review" ? "この追加質問を運営に通報しますか？" : "この追加相談を運営に通報しますか？"), body: L("通報すると、運営がこの相談の内容を確認できます。") }))) || !acquire()) return;
    try {
      await apiFetch(guardian ? `${base}/consultations/${c.id}/report` : "/v1/reports", { method: "POST", token, body: JSON.stringify({ target_type: "coaching_consultation", target_id: c.id, reason: "other", detail: "" }) });
      setReported(true);
    } catch (e) { if (e instanceof ApiRequestError && e.status === 409) setReported(true); else setError(apiErrorText(e, L("通報できませんでした"))); } finally { release(); }
  }
  const reply = role === "coach" && c.status === "in_review";
  // 回答への確認・補足はサポートプランの相談だけ。動画添削のあとの相談は、過去の確認・補足を表示するだけにする。
  const clarify = kind === "contract" && role === "requester" && canClarify(c);
  const clarifyReply = kind === "contract" && role === "coach" && c.status === "answered" && !!c.clarify_body && !c.clarification;
  // 動画添削のあとの追加質問は見た目だけチャット風にする。実質は質問1件・回答1件の一方通行で、往復の会話にはしない。
  // サポートプランの追加相談も同じ吹き出しで見せる（質問・回答・確認・補足）。実質（確認は回答から7日以内に1回無料、部屋に複数の相談が並ぶ形）は変えない。
  const chat = kind === "review";
  const statusText = chat && c.status === "answered" ? L("回答済み・この追加質問は終了しました") : consultationStatus[c.status];
  // コーチが見るときだけ左右を入れ替え、自分の回答・補足を右・青にする。
  const askerSide = role === "coach" ? "left" : "right";
  const coachSide = role === "coach" ? "right" : "left";
  // 選手の質問・確認は選手本人の文、コーチの回答・補足はコーチ本人の文。保護者にとってはどちらも相手の文。
  const question = athleteText(c.question, c.question_en, c.question_ja, { mine: role === "requester", state: c.question_en_translation_state, altState: c.question_ja_translation_state });
  const answer = coachText(c.answer, c.answer_ja, c.answer_en, { mine: role === "coach", state: c.answer_ja_translation_state, altState: c.answer_en_translation_state });
  const clarifyText = athleteText(c.clarify_body ?? "", c.clarify_body_en, c.clarify_body_ja, { mine: role === "requester", state: c.clarify_body_en_translation_state, altState: c.clarify_body_ja_translation_state });
  const clarificationText = coachText(c.clarification ?? "", c.clarification_ja, c.clarification_en, { mine: role === "coach", state: c.clarification_ja_translation_state, altState: c.clarification_en_translation_state });
  return <article className="space-y-3 border-t border-white/20 pt-3">
    <p className="text-sm font-semibold">{statusText} · {consultationPrice(kind, role, c.price_yen)}</p>
    {c.hidden || c.purged ? <p className="text-sm text-slate-300">{c.hidden ? L("運営が確認のため非表示にしています") : L("保存期間が終了しました")}</p> : <>
      <ChatBubble side={askerSide} at={c.created_at}>
        <Translated shown={question} />
        {c.video_url ? <CoachingVideo src={c.video_url} controls playsInline preload="metadata" className="mt-1 w-full max-w-[260px] max-h-[300px] rounded-lg" /> : null}
      </ChatBubble>
      {c.answer ? <ChatBubble side={coachSide} at={c.answered_at}>
        <Translated shown={answer} />
        {c.answer_video_url ? <CoachingVideo src={c.answer_video_url} controls playsInline preload="metadata" className="mt-1 w-full max-w-[260px] max-h-[300px] rounded-lg" /> : null}
      </ChatBubble> : null}
      {c.videos_purged ? <p className="text-xs text-slate-300">{L("動画は保存期間を過ぎたため削除しました（文章は引き続き見られます）。")}</p> : null}
      {kind === "contract" ? <>
        {c.clarify_body ? <ChatBubble side={askerSide} at={c.clarify_requested_at}>
          <Translated shown={clarifyText} />
        </ChatBubble> : null}
        {c.clarification ? <ChatBubble side={coachSide} at={c.clarified_at}>
          <Translated shown={clarificationText} />
        </ChatBubble> : null}
      </> : <>
        {c.clarify_body ? <div className="text-sm"><p className="whitespace-pre-wrap">{L("回答への確認：{clarify_body}", { clarify_body: clarifyText.text })}</p>
          {clarifyText.original !== null ? <p lang={clarifyText.originalLang} className={originalTextClass}>{clarifyText.original}</p> : null}
          <TranslationNotices states={[clarifyText.state]} /></div> : null}
        {c.clarification ? <div className="text-sm"><p className="whitespace-pre-wrap">{L("補足：{clarification}", { clarification: clarificationText.text })}</p>
          {clarificationText.original !== null ? <p lang={clarificationText.originalLang} className={originalTextClass}>{clarificationText.original}</p> : null}
          <TranslationNotices states={[clarificationText.state]} /></div> : null}
      </>}
      {c.status === "offered" && c.respond_by ? <p className="text-xs text-slate-300">{L("受諾期限：{v0}", { v0: formatDateTime(c.respond_by) })}</p> : null}
      {c.status === "in_review" && c.answer_by ? <p className="text-xs text-slate-300">{L("回答期限：{v0}", { v0: formatDateTime(c.answer_by) })}</p> : null}
      {role === "coach" && c.status === "offered" ? <div className="flex gap-3"><Button disabled={pending} onClick={() => void act("accept")}>{L("引き受ける")}</Button><Button disabled={pending} onClick={() => void act("decline")}>{L("辞退する")}</Button></div> : null}
      {sendEnabled && (reply || clarify || clarifyReply) ? <div className="space-y-2">
        <ContactNotice />
        {guard.warning}
        <Textarea aria-label={reply ? L("コーチの回答") : clarify ? L("回答への確認質問") : L("コーチの補足")} charLimit={2000} value={body} onChange={(e) => setBody(e.target.value)} disabled={pending} />
        {reply ? <label className="block rounded-xl border border-white/25 bg-white/10 p-3 text-xs">{L("実践動画（60秒・100MB以内、任意）")}<input type="file" accept="video/*" disabled={pending} onChange={(e) => setFile(e.target.files?.[0] ?? null)} className="mt-2 block w-full text-sm text-slate-300 file:mr-3 file:rounded-full file:border-0 file:bg-white/15 file:px-3 file:py-2 file:text-sm file:font-semibold file:text-slate-100" /></label> : null}
        <Button disabled={pending || !body.trim() && !file} onClickCapture={validateLength} onClick={() => void act(reply ? "answer" : clarify ? "clarify" : "clarification")}>{reply ? L("回答を送る") : clarify ? L("回答について確認する（1回無料）") : L("補足を送る")}</Button>
      </div> : null}
      {/* 追加質問（review）は販売終了なので、支払い前のものは支払いに進めず、取り下げだけができる（本体 #984）。 */}
      {c.status === "awaiting_payment" && role === c.payer && kind === "contract" && !salesEnded ? <>
        {needsDeclaration && role === "requester" ? <MinorPurchaseDeclaration checked={declared} onChange={declaration.setChecked} onShown={declaration.markShown} disabled={pending} /> : null}
        <Button disabled={pending || (needsDeclaration && role === "requester" && !declared)} onClick={() => void act("checkout")}>{L("お支払いへ")}</Button>
      </> : null}
      {c.status === "awaiting_payment" && c.payer === "guardian" && role === "requester" && !salesEnded ? <p className="text-sm">{L("保護者に、この契約のページからお支払いをお願いしてください。保護者リンクはマイコーチングで確認できます。")}</p> : null}
      {c.status === "awaiting_payment" && role === "requester" ? <Button disabled={pending} onClick={() => void act("cancel")}>{L("支払い前の質問を取り下げる")}</Button> : null}
      {((role === "coach" || role === "guardian") && !["draft", "awaiting_payment"].includes(c.status) || role === "requester" && c.answered_at) ? <button disabled={pending || reported} onClick={() => void report()} className="text-xs underline">{reported ? L("通報しました") : L(kind === "review" ? "この追加質問を通報する" : "この追加相談を通報する")}</button> : null}
      {role === "coach" && c.terms && c.status === "offered" ? <WorkOrderTermsView terms={c.terms} offered /> : null}
      {role === "coach" && c.work_order ? <WorkOrderView order={c.work_order} /> : null}
    </>}
    {c.payment_state === "partially_refunded" ? <p className="text-sm text-slate-300">{L("代金の一部を返金済み")}{c.refunded_yen ? L("（{v0}）", { v0: consultationPrice(kind, role, c.refunded_yen) }) : ""}</p> : null}
    {c.payment_state === "refund_pending" || c.payment_state === "refunded" ? <p className="text-sm text-slate-300">{c.payment_state === "refunded" ? L("全額返金済み") : L("全額返金を処理中")}</p> : null}
    {c.funding === "ticket" && ["declined", "expired", "cancelled"].includes(c.status) ? <p className="text-xs text-slate-300">{L("確保したチケットは残高に戻ります。")}</p> : null}
    {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
  </article>;
}

// コーチの対応待ち一覧は動画添削の追加質問とサポートプランの追加相談の両方を出すので、呼び名は共通の「追加相談」のままにする。
export function CoachConsultationQueue({ token }: { token: string | null }) {
  const [rows, setRows] = useState<{ id: string; review_request_id: string | null; contract_id: string | null; status: Consultation["status"] }[]>([]);
  const [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    const refresh = () => { apiFetch<{ consultations: typeof rows }>("/v1/coach/consultations", { token }).then((d) => { if (live) setRows(d.consultations); }).catch(() => { if (live) setError(L("追加相談を読み込めませんでした")); }); };
    refresh(); const t = window.setInterval(refresh, 30000); return () => { live = false; window.clearInterval(t); };
  }, [token]);
  return <section className="space-y-2"><h2 className="font-bold">{L("対応待ちの追加相談")}</h2>{rows.length ? rows.map((r) => <Link key={r.id} href={r.contract_id ? `/coaching/personal/${r.contract_id}` : `/coach/requests/${r.review_request_id}`} className="block text-sm text-blue-300 underline">{L("選手") + " · " + consultationStatus[r.status]}</Link>) : <p className="text-sm text-slate-300">{L("現在はありません")}</p>}{error ? <p className="text-sm text-red-400">{error}</p> : null}</section>;
}
