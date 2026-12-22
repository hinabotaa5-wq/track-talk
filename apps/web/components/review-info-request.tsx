"use client";
import { originalTextClass, type DisplayedText } from "@/lib/coaching-display";
import { TranslationNotices } from "@/components/translation-notice";
import { HealthInfoNotice } from "@/components/health-info-notice";
import { L } from "@/lib/i18n";

import { createPortal } from "react-dom";
import { CircleCheck } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { UploadProgress } from "@/components/upload-progress";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { eagerVideoQuery, uploadVideoToCloudinary, type CloudinarySignature, type CloudinaryUploadProgress } from "@/lib/cloudinary-upload";
import { formatDateTime } from "@/lib/format";
import { maxInfoRequestChars, maxQuestionChars, maxReviewSeconds, minInfoRequestChars, reviewInfoReasonLabels, tooLong, videoDuration } from "@/lib/review";
import { CharLimitCounter } from "@/components/char-limit-counter";
import { charCount, isOverCharLimit } from "@/lib/text-limit";
import type { CoachReviewRequest, ReviewInfoReason, ReviewInfoRequest, ReviewRequest } from "@/lib/types";
import { useActionLock } from "@/lib/use-action-lock";
import { useEffect, useState, type FormEvent } from "react";

// 送信直後の完了表示。チャットの配置・操作を変えず、画面の真ん中のカードで出して3秒で消す（本体 #2095）。
export function SentBanner({ text }: { text: string }) {
  const [visible, setVisible] = useState(true);
  useEffect(() => {
    const timer = setTimeout(() => setVisible(false), 3000);
    return () => clearTimeout(timer);
  }, []);
  if (!visible) return null;
  // space-y の余白や祖先の重なり順に影響しないよう、本文の外に出す。
  // 操作は止めない（pointer-events-none）。カードは画面中央に置く。
  return createPortal(
    <div className="pointer-events-none fixed inset-0 z-50 flex items-center justify-center px-4">
      <div role="status" className="flex w-full max-w-md items-center gap-2 rounded-2xl border border-emerald-500/60 bg-emerald-950/90 p-4 shadow-lg">
        <CircleCheck className="size-5 shrink-0 text-emerald-300" aria-hidden />
        <p className="text-sm font-semibold text-emerald-200">{text}</p>
      </div>
    </div>,
    document.body,
  );
}

// 返却前の「内容確認のための差し戻し」。コーチが1依頼につき1回だけ、質問を付けて依頼を返し、
// 依頼者は24時間以内に相談内容を直して（動画も差し替えられる）再提出する。

const maxBytes = 100 * 1024 * 1024;

// 空白と記号を除いた文字数（サーバーと同じ数え方）。
function meaningfulLength(s: string) {
  return (s.match(/[\p{L}\p{N}]/gu) ?? []).length;
}

// 動画を確認できる場合に、選手に相談内容の補足を求める。
export function CoachInfoRequestForm({
  requestID,
  token,
  onSent,
}: {
  requestID: string;
  token: string | null;
  onSent: (request: CoachReviewRequest) => void;
}) {
  const [body, setBody] = useState("");
  const [reason, setReason] = useState<ReviewInfoReason | "">("");
  const [error, setError] = useState("");
  // 上限超過のエラーは入力を直したら消す（本体 #2289）。
  const [bodyTooLong, setBodyTooLong] = useState(false);
  const { pending, acquire, release } = useActionLock();

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (isOverCharLimit(body, maxInfoRequestChars, { trim: true })) {
      setBodyTooLong(true);
      return;
    }
    if (meaningfulLength(body) < minInfoRequestChars) {
      setError(L("どこが・何が分からないかを具体的に書いてください（{minInfoRequestChars}文字以上）", { minInfoRequestChars }));
      return;
    }
    if (!acquire()) return;
    setError("");
    try {
      onSent(
        await apiFetch<CoachReviewRequest>(`/v1/coach/requests/${requestID}/info-request`, {
          method: "POST",
          token,
          body: JSON.stringify({ body: body.trim(), reason: reason || null }),
        }),
      );
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.fields?.body || err.fields?.reason || err.message : L("送信に失敗しました"));
    } finally {
      release();
    }
  }

  return (
    <details className="rounded-xl border border-white/20 glass bg-white/10 p-3 text-sm">
      <summary className="cursor-pointer font-semibold">{L("内容確認のため差し戻す（1回だけ）")}</summary>
      <form onSubmit={onSubmit} className="mt-3 space-y-3">
        <p className="text-xs text-slate-300">{L("動画を確認でき、相談内容が分かりにくいときに質問できます。動画を確認できない場合は「この依頼を返却する」を使ってください。差し戻しは1つの依頼に1回だけです。依頼者は24時間以内に再提出し、再提出から48時間が新しい返却期限になります。再提出がなければ依頼は終了します。")}</p>
        <label className="block space-y-1">
          <span className="text-xs text-slate-300">{L("分からない点の種類（任意）")}</span>
          <select
            value={reason}
            onChange={(e) => setReason(e.target.value as ReviewInfoReason | "")}
            disabled={pending}
            className="w-full rounded-md border border-white/25 bg-white/10 px-3 py-2 text-base text-slate-100"
          >
            <option value="">{L("選ばない")}</option>
            {(Object.keys(reviewInfoReasonLabels) as ReviewInfoReason[]).filter((r) => r !== "mismatch").map((r) => (
              <option key={r} value={r}>
                {reviewInfoReasonLabels[r]}
              </option>
            ))}
          </select>
        </label>
        <label className="block space-y-1">
          <span className="text-xs text-slate-300">{L("どこが・何が分からないか（必須）")}</span>
          <Textarea
            value={body}
            onChange={(e) => { setBody(e.target.value); setBodyTooLong(false); }}
            rows={4}
            aria-invalid={bodyTooLong || isOverCharLimit(body, maxInfoRequestChars, { trim: true }) || undefined}
            disabled={pending}
            placeholder={L("例：動画のスタートと後半のどちらを見てほしいのかが分かりません。気になっている区間を教えてください。")}
          />
          <CharLimitCounter count={charCount(body.trim())} max={maxInfoRequestChars} />
          {bodyTooLong ? <span role="alert" className="block text-sm text-red-400">{L("1000文字以内で書いてください")}</span> : null}
        </label>
        {error ? <p className="text-sm text-red-400">{error}</p> : null}
        <Button type="submit" className="w-full" disabled={pending}>
          {pending ? L("送っています") : L("質問を付けて差し戻す")}
        </Button>
      </form>
    </details>
  );
}

// 差し戻しの履歴。コーチの質問と、再提出したら直す前の相談内容を出す。
// body は海外コーチの質問の和訳を出すとき（本体 #916）の表示。渡されなければ原文だけ。
export function ReviewInfoHistory({ info, viewer, body }: { info: ReviewInfoRequest; viewer: "coach" | "requester"; body?: DisplayedText }) {
  const shown: DisplayedText = body ?? { text: info.body, original: null, state: "not_applicable" };
  const waiting = !info.resubmitted_at;
  return (
    <section className="space-y-2 rounded-xl border border-amber-400/40 bg-amber-500/15 p-3 text-sm">
      <p className="font-semibold text-white">
        {waiting ? (viewer === "coach" ? L("差し戻し中（依頼者の再提出を待っています）") : L("コーチから依頼内容の確認が届いています")) : L("内容確認の差し戻し（再提出済み）")}
      </p>
      {info.reason ? <p className="text-xs text-slate-200">{L("種類：{v0}", { v0: reviewInfoReasonLabels[info.reason] })}</p> : null}
      <p className="whitespace-pre-wrap break-words">{L("コーチの質問：{body}", { body: shown.text })}</p>
      {shown.original !== null ? <p lang={shown.originalLang} className={originalTextClass}>{shown.original}</p> : null}
      <TranslationNotices states={[shown.state]} />
      {waiting ? (
        <p className="text-xs text-slate-200">{L("再提出の期限：{v0}（過ぎると依頼は終了し、お支払いは取り消し・返金されます）", { v0: formatDateTime(info.resubmit_by) })}</p>
      ) : (
        <>
          {info.original_question ? <p className="whitespace-pre-wrap break-words text-xs text-slate-300">{L("直す前の相談内容：{original_question}", { original_question: info.original_question })}</p> : null}
          <p className="text-xs text-slate-300">{L("再提出：{v0}{v1}", { v0: info.resubmitted_at ? formatDateTime(info.resubmitted_at) : "", v1: info.video_replaced ? L("（動画を差し替えました）") : "" })}</p>
        </>
      )}
    </section>
  );
}

// 依頼者が相談内容を直して再提出するフォーム。動画の差し替えは任意。
export function ResubmitForm({ request, token, onChange }: { request: ReviewRequest; token: string | null; onChange: (r: ReviewRequest) => void }) {
  const [question, setQuestion] = useState(request.question ?? "");
  const [file, setFile] = useState<File | null>(null);
  const [error, setError] = useState("");
  // 上限超過のエラーは入力を直したら消す（本体 #2289）。
  const [questionTooLong, setQuestionTooLong] = useState(false);
  const [upload, setUpload] = useState<CloudinaryUploadProgress | null>(null);
  const [phase, setPhase] = useState<"upload" | "saving">("upload");
  const { pending, acquire, release } = useActionLock();

  async function onPickFile(picked: File | null) {
    setError("");
    setFile(picked);
    if (!picked) return;
    if (tooLong(await videoDuration(picked))) {
      setError(L("動画は{maxReviewSeconds}秒以内にしてください", { maxReviewSeconds }));
      setFile(null);
    }
  }

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (!question.trim()) {
      setError(L("相談内容を記入してください"));
      return;
    }
    if (isOverCharLimit(question, maxQuestionChars, { trim: true })) {
      setQuestionTooLong(true);
      return;
    }
    if (file && file.size > maxBytes) {
      setError(L("100MB以内の動画にしてください"));
      return;
    }
    if (!acquire()) return;
    setError("");
    try {
      let video = "";
      if (file) {
        const signed = await apiFetch<CloudinarySignature>(`/v1/uploads/coaching-video${eagerVideoQuery}`, { method: "POST", token });
        setPhase("upload");
        setUpload({ loaded: 0, total: file.size, percent: 0 });
        const payload = await uploadVideoToCloudinary(file, signed, token, setUpload);
        if (payload.public_id !== signed.public_id) throw new Error(L("アップロードに失敗しました"));
        video = payload.public_id;
        setPhase("saving");
      }
      onChange(
        await apiFetch<ReviewRequest>(`/v1/coaching/requests/${request.id}/resubmit`, {
          method: "POST",
          token,
          body: JSON.stringify({ question: question.trim(), video_public_id: video }),
        }),
      );
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.fields?.question || err.fields?.video_public_id || err.message : err instanceof Error ? err.message : L("送信に失敗しました"));
    } finally {
      setUpload(null);
      release();
    }
  }

  return (
    <form onSubmit={onSubmit} className="space-y-3 rounded-xl border border-white/20 glass bg-white/10 p-3 text-sm">
      <h2 className="font-semibold">{L("相談内容を直して再提出する")}</h2>
      <p className="text-xs text-slate-300">{L("コーチの質問に答えるように相談内容を直してください。再提出すると、返却期限は再提出から48時間後になります。")}</p>
      <HealthInfoNotice />
      <label className="block space-y-1">
        <span className="text-xs text-slate-300">{L("相談内容")}</span>
        <Textarea value={question} onChange={(e) => { setQuestion(e.target.value); setQuestionTooLong(false); }} rows={5} required disabled={pending} aria-invalid={questionTooLong || isOverCharLimit(question, maxQuestionChars, { trim: true }) || undefined} />
        <CharLimitCounter count={charCount(question.trim())} max={maxQuestionChars} />
        {questionTooLong ? <span role="alert" className="block text-sm text-red-400">{L("相談内容は1000文字以内にしてください")}</span> : null}
      </label>
      <label className="block space-y-1">
        <span className="text-xs text-slate-300">{L("動画を差し替える（任意・{maxReviewSeconds}秒まで）", { maxReviewSeconds })}</span>
        <input
          className="block w-full text-sm text-slate-300 file:mr-3 file:rounded-full file:border-0 file:bg-white/15 file:px-3 file:py-2 file:text-sm file:font-semibold file:text-slate-100"
          type="file"
          accept="video/mp4,video/quicktime,video/webm"
          onChange={(e) => void onPickFile(e.target.files?.[0] ?? null)}
          disabled={pending}
        />
      </label>
      {upload ? <UploadProgress noun="動画" phase={phase} progress={upload} fileName={file?.name} fileSize={file?.size} /> : null}
      {error ? <p className="text-sm text-red-400">{error}</p> : null}
      <Button type="submit" className="w-full" disabled={pending}>
        {pending ? L("送っています") : L("再提出する")}
      </Button>
    </form>
  );
}
