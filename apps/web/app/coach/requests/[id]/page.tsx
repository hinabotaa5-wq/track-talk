"use client";

import { reviewPlainText } from "@/lib/review-plain-text";
import { CoachingVideo } from "@/components/coaching-video";
import { AnnotationPhotoPicker } from "@/components/annotation-photos";
import { useConfirm } from "@/components/confirm-dialog";
import { useLeaveGuardOptional } from "@/components/leave-guard";
import { clearCoachAnswerDraft, loadCoachAnswerDraft, saveCoachAnswerDraft, type PremiumAnswerDraft, type StandardAnswerDraft } from "@/lib/coach-answer-draft";
import { useAnswerSafety } from "./medical-notice";
import { WorkOrderView } from "@/components/work-order-terms";
import { PageLoading } from "@/components/page-loading";

import { useAuth } from "@/components/auth-provider";
import { CoachInfoRequestForm, ReviewInfoHistory, SentBanner } from "@/components/review-info-request";
import { ReviewResponseView } from "@/components/review-response";
import { ReviewClarificationForm } from "@/components/review-clarify";
import { PremiumBadge, PremiumVideoGroups } from "@/components/premium-review";
import { isPremium, isPremiumVideoFormat, maxPremiumSectionChars, maxPremiumSummaryChars } from "@/lib/premium";
import { CoachWithdrawForm } from "@/components/review-withdraw";
import { AnswerLengthCounter } from "@/components/text-length";
import { CoachingConsultations } from "@/components/coaching-consultations";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { coachEventLabels } from "@/lib/coach-recruit";
import { coachingMessagingEnabled } from "@/lib/features";
import {
  answerIsJapanese,
  answerMinState,
  premiumSectionMinEN,
  premiumSectionMinJP,
  premiumVideoMinEN,
  premiumVideoMinJP,
  premiumSummaryMinEN,
  premiumSummaryMinJP,
  standardFieldMins,
  standardTotalMinEN,
  standardTotalMinJP,
} from "@/lib/answer-min-length";
import { athleteText, originalTextClass, type DisplayedText } from "@/lib/coaching-display";
import { TranslationNotices } from "@/components/translation-notice";
import { formatDateTime, formatLocalDateTime, formatTimeLeft, formatYen } from "@/lib/format";
import { supportEmail } from "@/lib/operator";
import { t, type Locale, L, translateStoredText } from "@/lib/i18n";
import { useLocale } from "@/components/locale-provider";
import {
  coachReviewStatusLabel,
  maxResponseChars,
  maxStandardResponseChars,
  reviewQuestionText,
  reviewVideosPurgedNote,
} from "@/lib/review";
import type { CoachReviewRequest, ReviewAnnotationPhoto } from "@/lib/types";
import { useActionLock } from "@/lib/use-action-lock";
import { useParams, useRouter } from "next/navigation";
import { useEffect, useId, useRef, useState, type FormEvent, type TextareaHTMLAttributes } from "react";

// 引き受けた依頼に返答を書くコーチの画面。

// 長さ起因の赤字エラー文（下限未達・上限超過・空欄）。直したら入力中に消す対象（本体 #2287）。
// 連絡先など長さ以外のエラーはここに入れず、入力では消さない。
function lengthErrorTexts(extra: string[] = []): Set<string> {
  return new Set([
    L("良い点は50文字以上で入力してください"),
    L("良い点は30 words以上で入力してください"),
    L("改善点は100文字以上で入力してください"),
    L("改善点は55 words以上で入力してください"),
    L("ドリルは50文字以上で入力してください"),
    L("ドリルは30 words以上で入力してください"),
    L("コーチなら明日から何をするかは50文字以上で入力してください"),
    L("コーチなら明日から何をするかは30 words以上で入力してください"),
    L("回答全体で330文字以上で入力してください"),
    L("回答全体で170 words以上で入力してください"),
    L("このグループは200文字以上で入力してください"),
    L("このグループは100 words以上で入力してください"),
    L("この動画は100文字以上で入力してください"),
    L("この動画は50 words以上で入力してください"),
    L("まとめは100文字以上で入力してください"),
    L("まとめは50 words以上で入力してください"),
    L("まとめを入力してください"),
    L("良い点は1000文字以内で入力してください"),
    L("改善点は1000文字以内で入力してください"),
    L("ドリルは1000文字以内で入力してください"),
    L("コーチなら明日から何をするかは1000文字以内で入力してください"),
    L("この項目は300文字以内で入力してください"),
    L("まとめは2000文字以内で入力してください"),
    ...extra,
  ]);
}

function clearLengthError(errors: Record<string, string>, key: string, extra: string[] = []): Record<string, string> {
  if (!errors[key] || !lengthErrorTexts(extra).has(errors[key])) return errors;
  const next = { ...errors };
  delete next[key];
  return next;
}

// 入力量に応じて高さが伸びる回答欄（本体 #2286）。下書き復元・貼り付けでも伸びるよう value の変化で測り直す。
// 上限を超えた分は欄内スクロールにする。
function AutoGrowTextarea(props: TextareaHTMLAttributes<HTMLTextAreaElement>) {
  const ref = useRef<HTMLTextAreaElement>(null);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    el.style.height = "auto";
    // border-box の高さには scrollHeight に含まれない上下の枠線も足す。
    const borders = el.offsetHeight - el.clientHeight;
    el.style.height = `${el.scrollHeight + borders}px`;
  }, [props.value]);
  return <Textarea ref={ref} {...props} className="max-h-[50vh] resize-none overflow-y-auto" />;
}

function Field({
  label,
  value,
  onChange,
  error,
  placeholder,
  help,
  maxChars = maxResponseChars,
  japanese,
  minCount,
  min,
  minRemaining,
  fieldKey,
}: {
  label: string;
  value: string;
  onChange: (v: string) => void;
  error?: string;
  placeholder?: string;
  // 欄の直下に常時出す書き方の補助文。textarea と aria-describedby で紐付ける（本体 #1176）。
  help?: string;
  maxChars?: number;
  // 本文の言語判定（本体 #2287）。日本語本文は文字数、英語本文は単語数で表示する。
  japanese: boolean;
  // 文字数下限の現在数・下限・不足（本体 #1924）。下限対象の依頼でだけ渡す。
  minCount?: number;
  min?: number;
  minRemaining?: number;
  // 記入漏れ時にスクロールする先の目印（本体 #2092）。
  fieldKey?: string;
}) {
  const over = [...value.trim()].length > maxChars;
  const helpId = useId();
  return (
    <label className="block space-y-1 text-sm">
      <span className="font-semibold">{label}</span>
      <AutoGrowTextarea
        name={fieldKey}
        data-answer-field={fieldKey}
        rows={3}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={placeholder}
        aria-invalid={Boolean(error) || over}
        aria-describedby={help ? helpId : undefined}
      />
      {help ? (
        <span id={helpId} className="block text-xs text-slate-300">
          {help}
        </span>
      ) : null}
      <AnswerLengthCounter value={value} maxChars={maxChars} japanese={japanese} minCount={minCount} min={min} minRemaining={minRemaining} />
      {error ? <span className="block text-sm text-red-400">{error}</span> : null}
    </label>
  );
}

function fieldErrors(err: unknown, locale: Locale): Record<string, string> {
  if (err instanceof ApiRequestError) return err.fields ?? { form: err.message };
  return { form: err instanceof Error ? err.message : t(locale, "common.sendFailed") };
}

// 下書き（本体 #2092）の復元値の形を確かめる。壊れた保存値は空として扱う。
function draftString(value: unknown): string {
  return typeof value === "string" ? value : "";
}
function draftPhotos(value: unknown): ReviewAnnotationPhoto[] {
  if (!Array.isArray(value)) return [];
  return value.flatMap((photo) => {
    if (!photo || typeof photo !== "object") return [];
    const p = photo as Record<string, unknown>;
    if (typeof p.id !== "string") return [];
    return [{
      id: p.id,
      url: typeof p.url === "string" ? p.url : null,
      group_position: typeof p.group_position === "number" ? p.group_position : null,
      expired: p.expired === true,
      width: typeof p.width === "number" ? p.width : undefined,
      height: typeof p.height === "number" ? p.height : undefined,
    } as ReviewAnnotationPhoto];
  });
}

// 記入中に画面を離れようとしたら「本当に離れますか？」と確認する（本体 #2092）。
// 下書きは端末に残るので、既定の「データが消えます」ではなく下書き保存を伝える。
function useAnswerLeaveGuard(dirty: boolean, locale: Locale) {
  const guard = useLeaveGuardOptional();
  useEffect(() => {
    guard?.setLeaveMessage({
      title: L("本当に離れますか？"),
      body: L("入力中の回答は、この端末に下書きとして自動保存されます。"),
    });
    return () => guard?.setLeaveMessage(null);
    // locale が変わったら文言も作り直す。
  }, [guard, locale]);
  useEffect(() => {
    guard?.setDirty(dirty);
    return () => guard?.setDirty(false);
  }, [guard, dirty]);
  return guard;
}

// 「回答を送る」で記入漏れ・文字数不足の欄へスクロールしてフォーカスする（本体 #2092）。
function scrollToAnswerField(form: HTMLFormElement | null, key: string | null) {
  if (!form || !key) return;
  const el = form.querySelector<HTMLTextAreaElement>(`textarea[data-answer-field="${key}"]`);
  if (!el) return;
  el.scrollIntoView({ behavior: "smooth", block: "center" });
  el.focus({ preventScroll: true });
}
function firstErrorField(errors: Record<string, string>, orderedKeys: string[]): string | null {
  for (const key of orderedKeys) if (errors[key]) return key;
  for (const key of Object.keys(errors)) {
    const match = /^(sections\.\d+)\.annotation_photo_ids$/.exec(key);
    if (match) return match[1];
  }
  return null;
}

function ResponseForm({ request, token, onSent, locale }: { request: CoachReviewRequest; token: string | null; onSent: (r: CoachReviewRequest) => void; locale: Locale }) {
  const confirmDialog = useConfirm();
  // 下書き（本体 #2092）。この端末の localStorage から復元し、入力のたびに保存する。送信成功で破棄する。
  const [draft] = useState(() => loadCoachAnswerDraft<StandardAnswerDraft>(request.id, "standard"));
  const [good, setGood] = useState(() => draftString(draft?.good));
  const [fix1, setFix1] = useState(() => draftString(draft?.fix1));
  const [drill, setDrill] = useState(() => draftString(draft?.drill));
  const [hitokoto, setHitokoto] = useState(() => draftString(draft?.hitokoto));
  // 依頼の作成時に固定した追加項目（本体 #1086）。固定の4項目の後に、同じ検証（300字・必須）の欄として出す。
  const offerItems = request.offer_items ?? [];
  const [offerBodies, setOfferBodies] = useState<string[]>(() => offerItems.map((_, i) => draftString(draft?.offerBodies?.[i])));
  // 注釈写真（本体 #2052）。回答の見本動画・見どころの代わり。任意・2枚まで。
  const [photos, setPhotos] = useState<ReviewAnnotationPhoto[]>(() => draftPhotos(draft?.photos));
  const formRef = useRef<HTMLFormElement>(null);
  const guard = useAnswerSafety(locale, formRef);
  const dirty = [good, fix1, drill, hitokoto, ...offerBodies].some((value) => value !== "") || photos.length > 0;
  const leaveGuard = useAnswerLeaveGuard(dirty, locale);
  useEffect(() => {
    if (!dirty) {
      clearCoachAnswerDraft(request.id, "standard");
      return;
    }
    saveCoachAnswerDraft<StandardAnswerDraft>(request.id, "standard", { good, fix1, drill, hitokoto, offerBodies, photos });
  }, [dirty, good, fix1, drill, hitokoto, offerBodies, photos, request.id]);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const { pending, acquire, release } = useActionLock();
  // 文字数下限（本体 #1924）。版1以上の依頼でだけ表示と送信前チェックを行う。
  const minLengthApplies = (request.answer_min_length_version ?? 0) >= 1;
  const minState = answerMinState(
    [
      { key: "good_point", value: good, ...standardFieldMins[0] },
      { key: "fix_points", value: fix1, ...standardFieldMins[1] },
      { key: "drill", value: drill, ...standardFieldMins[2] },
      { key: "hitokoto", value: hitokoto, ...standardFieldMins[3] },
    ],
    standardTotalMinJP,
    standardTotalMinEN,
    locale,
  );
  const standardKeys = ["good_point", "fix_points", "drill", "hitokoto"];
  const standardValues = [good, fix1, drill, hitokoto];
  const standardSetters = [setGood, setFix1, setDrill, setHitokoto];
  // 入力のたびに再判定し、直った欄の長さ起因の赤字エラーを消す（本体 #2287）。
  const updateStandard = (i: number, value: string) => {
    standardSetters[i](value);
    const nextValues = standardValues.map((v, j) => (j === i ? value : v));
    const nextState = answerMinState(
      nextValues.map((v, j) => ({ key: standardKeys[j], value: v, ...standardFieldMins[j] })),
      standardTotalMinJP,
      standardTotalMinEN,
      locale,
    );
    setErrors((prev) => {
      let next = prev;
      if ((!minLengthApplies || nextState.remaining[i] === 0) && [...value.trim()].length <= maxStandardResponseChars) {
        next = clearLengthError(next, standardKeys[i]);
      }
      if (!minLengthApplies || nextState.totalRemaining === 0) {
        next = clearLengthError(next, "response_total");
      }
      return next;
    });
  };
  const updateOffer = (i: number, value: string) => {
    setOfferBodies((prev) => prev.map((b, j) => (j === i ? value : b)));
    if ([...value.trim()].length <= maxResponseChars) {
      setErrors((prev) => clearLengthError(prev, `offer_items.${i}`, [`${offerItems[i]}は300文字以内で入力してください`])); // i18n-data: APIのエラー文との照合用
    }
  };
  const minProps = (i: number) =>
    minLengthApplies
      ? { minCount: minState.counts[i], min: minState.mins[i], minRemaining: minState.remaining[i] }
      : {};

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    {
      // 下限未達と上限超過を送信前にまとめて出す（本体 #2287）。文面の単位は本文の言語判定に合わせる。
      const messages = minState.japanese
        ? [
            L("良い点は50文字以上で入力してください"),
            L("改善点は100文字以上で入力してください"),
            L("ドリルは50文字以上で入力してください"),
            L("コーチなら明日から何をするかは50文字以上で入力してください"),
          ]
        : [
            L("良い点は30 words以上で入力してください"),
            L("改善点は55 words以上で入力してください"),
            L("ドリルは30 words以上で入力してください"),
            L("コーチなら明日から何をするかは30 words以上で入力してください"),
          ];
      const overMessages = [
        L("良い点は1000文字以内で入力してください"),
        L("改善点は1000文字以内で入力してください"),
        L("ドリルは1000文字以内で入力してください"),
        L("コーチなら明日から何をするかは1000文字以内で入力してください"),
      ];
      const next: Record<string, string> = {};
      standardValues.forEach((value, i) => {
        if ([...value.trim()].length > maxStandardResponseChars) next[standardKeys[i]] = overMessages[i];
        else if (minLengthApplies && minState.remaining[i] > 0) next[standardKeys[i]] = messages[i];
      });
      offerBodies.forEach((value, i) => {
        if ([...value.trim()].length > maxResponseChars) next[`offer_items.${i}`] = L("この項目は300文字以内で入力してください");
      });
      if (minLengthApplies && minState.totalRemaining > 0) {
        next.response_total = minState.japanese
          ? L("回答全体で330文字以上で入力してください")
          : L("回答全体で170 words以上で入力してください");
      }
      if (Object.keys(next).length > 0) {
        setErrors(next);
        scrollToAnswerField(
          formRef.current,
          firstErrorField(next, [...standardKeys, ...offerItems.map((_, i) => `offer_items.${i}`)]) ?? "good_point",
        );
        return;
      }
    }
    if (!guard.allow([good, fix1, drill, hitokoto, ...offerBodies].join("\n"))) return;
    if (!(await confirmDialog({ title: L("送信しますか？"), body: "", confirmLabel: L("送信する"), cancelLabel: L("戻る") }))) return;
    if (!acquire()) return;
    setErrors({});
    try {
      const sent = await apiFetch<CoachReviewRequest>(`/v1/coaching/requests/${request.id}/response`, {
        method: "POST",
        token,
        body: JSON.stringify({
          good_point: good,
          fix_points: [fix1],
          drill,
          hitokoto,
          ...(offerItems.length ? { offer_items: offerBodies } : {}),
          annotation_photo_ids: photos.map((photo) => photo.id),
        }),
      });
      clearCoachAnswerDraft(request.id, "standard");
      leaveGuard?.setDirty(false);
      onSent(sent);
    } catch (err) {
      const next = fieldErrors(err, locale);
      setErrors(next);
      scrollToAnswerField(formRef.current, firstErrorField(next, ["good_point", "fix_points", "drill", "hitokoto", ...offerItems.map((_, i) => `offer_items.${i}`)]));
    } finally {
      release();
    }
  }

  return (
    <form ref={formRef} onFocus={guard.onFocus} onInput={guard.onInput} onSubmit={onSubmit} className="space-y-4">
      <h2 className="font-bold">{t(locale, "coach.detail.responseTitle")}</h2>
      <p className="text-xs text-slate-300">
        {t(locale, "coach.detail.contactNote")}
      </p>
      {guard.notice([
        ...standardKeys.map((key, i) => ({
          key, value: standardValues[i], limit: maxStandardResponseChars, update: (value: string) => updateStandard(i, value),
        })),
        ...offerBodies.map((value, i) => ({
          key: `offer_items.${i}`, value, limit: maxResponseChars, update: (next: string) => updateOffer(i, next),
        })),
      ], 1)}
      <p className="text-xs text-slate-300">{L("入力中の回答は、この端末に下書きとして自動保存されます。")}</p>
      {guard.warning}
      {minLengthApplies ? (
        <>
          <p className="text-xs text-slate-300">
            {minState.japanese
              ? L("回答は全体で330文字以上、目安は470文字です。各項目の下限も満たしてください。日本語の回答は文字数で数えます。")
              : L("回答は全体で170 words以上、目安は230 wordsです。各項目の下限も満たしてください。英語の回答は単語数で数えます。")}
          </p>
          <p data-testid="answer-total-count" className="text-xs text-slate-300">
            {minState.japanese
              ? L("合計{total}/{min}字", { total: minState.total, min: minState.totalMin })
              : L("合計{total}/{min} words", { total: minState.total, min: minState.totalMin })}
            {minState.totalRemaining > 0
              ? " " +
                (minState.japanese
                  ? L("全体であと{v0}字です。", { v0: minState.totalRemaining })
                  : L("全体であと{v0} wordsです。", { v0: minState.totalRemaining }))
              : null}
          </p>
        </>
      ) : null}
      {errors.response_total ? <p className="text-sm text-red-400">{errors.response_total}</p> : null}
      {/* 回答の型（本体 #1067）：良い点→改善点→おすすめのドリル→コーチなら明日から何をするか（hitokoto 列を流用）。 */}
      <Field fieldKey="good_point" label={t(locale, "coach.detail.good")} value={good} onChange={(v) => updateStandard(0, v)} error={errors.good_point} maxChars={maxStandardResponseChars} japanese={minState.japanese} {...minProps(0)} help={minLengthApplies ? L("どこが良くて、なぜ良いかを書いてください") : undefined} />
      <Field fieldKey="fix_points" label={L("改善点")} value={fix1} onChange={(v) => updateStandard(1, v)} error={errors.fix_points} maxChars={maxStandardResponseChars} japanese={minState.japanese} {...minProps(1)} help={minLengthApplies ? L("どこで何が起きていて、なぜ直す必要があるかを書いてください") : undefined} />
      <Field fieldKey="drill" label={t(locale, "coach.detail.drill")} value={drill} onChange={(v) => updateStandard(2, v)} error={errors.drill} maxChars={maxStandardResponseChars} japanese={minState.japanese} {...minProps(2)} help={L("ドリル名・意図（どの改善点のためか）・やり方・回数やセット数・意識するポイントを書いてください")} />
      <Field fieldKey="hitokoto" label={L("コーチなら明日から何をするか")} value={hitokoto} onChange={(v) => updateStandard(3, v)} error={errors.hitokoto} maxChars={maxStandardResponseChars} japanese={minState.japanese} {...minProps(3)} help={minLengthApplies ? L("何を、どのくらい、どう意識してやるかを書いてください") : undefined} />
      {/* 追加項目（本体 #1086）。タイトルはコーチの自由入力なので原文のまま出す。 */}
      {offerItems.map((title, i) => (
        <Field
          fieldKey={`offer_items.${i}`}
          key={`${i}-${title}`}
          label={title}
          value={offerBodies[i] ?? ""}
          onChange={(v) => updateOffer(i, v)}
          error={errors[`offer_items.${i}`]}
          japanese={answerIsJapanese([offerBodies[i] ?? ""], locale)}
        />
      ))}
      {errors.offer_items ? <p className="text-sm text-red-400">{errors.offer_items}</p> : null}
      <AnnotationPhotoPicker
        requestId={request.id}
        videos={request.video_url ? [{ label: L("選手の動画"), url: request.video_url }] : []}
        token={token}
        photos={photos}
        onChange={setPhotos}
        error={errors.annotation_photo_ids}
        disabled={pending}
      />
      {errors.form ? <p className="text-sm text-red-400">{errors.form}</p> : null}
      <Button type="submit" className="w-full" disabled={pending || standardValues.some((v,i) => !v.trim() || [...v.trim()].length > maxStandardResponseChars || (minLengthApplies && minState.remaining[i] > 0))
        || (minLengthApplies && minState.totalRemaining > 0) || offerBodies.some(v => [...v.trim()].length > maxResponseChars)}>
        {pending ? t(locale, "common.sending") : t(locale, "coach.detail.sendResponse")}
      </Button>
    </form>
  );
}

// プレミアムの返却（本体 #1053、#2285 で動画単位）：動画ごとの自由記入（各2000字、項目分けなし）＋動画ごとの任意の注釈写真（本体 #2052、各2枚まで）。
// 既存の旧依頼だけグループごとの記入＋最後のまとめ（2000字）で、根拠はテーマ名で引用する。
function PremiumResponseForm({ request, token, onSent, locale }: { request: CoachReviewRequest; token: string | null; onSent: (r: CoachReviewRequest) => void; locale: Locale }) {
  const confirmDialog = useConfirm();
  const groups = request.premium_groups ?? [];
  const videoFormat = isPremiumVideoFormat(request);
  // 下書き（本体 #2092）。この端末の localStorage から復元し、入力のたびに保存する。送信成功で破棄する。
  const [draft] = useState(() => loadCoachAnswerDraft<PremiumAnswerDraft>(request.id, "premium"));
  const [summary, setSummary] = useState(() => draftString(draft?.summary));
  const [sections, setSections] = useState<Record<number, string>>(() =>
    Object.fromEntries(groups.flatMap((group) => {
      const value = draftString(draft?.sections?.[group.position]);
      return value ? [[group.position, value]] : [];
    })));
  // 注釈写真（本体 #2052）。動画単位では動画ごと、旧依頼ではグループごとに各2枚まで。
  const [photos, setPhotos] = useState<Record<number, ReviewAnnotationPhoto[]>>(() =>
    Object.fromEntries(groups.flatMap((group) => {
      const list = draftPhotos(draft?.photos?.[group.position]);
      return list.length ? [[group.position, list]] : [];
    })));
  const formRef = useRef<HTMLFormElement>(null);
  const guard = useAnswerSafety(locale, formRef);
  const dirty = (!videoFormat && summary !== "") || Object.values(sections).some((value) => value !== "")
    || Object.values(photos).some((list) => list.length > 0);
  const leaveGuard = useAnswerLeaveGuard(dirty, locale);
  useEffect(() => {
    if (!dirty) {
      clearCoachAnswerDraft(request.id, "premium");
      return;
    }
    saveCoachAnswerDraft<PremiumAnswerDraft>(request.id, "premium", { sections, summary: videoFormat ? "" : summary, photos });
  }, [dirty, sections, summary, photos, request.id, videoFormat]);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const { pending, acquire, release } = useActionLock();
  // 文字数下限（本体 #1924、#2285）。動画単位は動画ごと100文字／50 words。
  // 旧依頼は版1以上でだけ、各グループ200文字／100 wordsとまとめに表示と送信前チェックを行う。
  const minLengthApplies = videoFormat || (request.answer_min_length_version ?? 0) >= 1;
  const sectionState = (value: string) =>
    answerMinState([{ key: "section", value, minJP: videoFormat ? premiumVideoMinJP : premiumSectionMinJP, minEN: videoFormat ? premiumVideoMinEN : premiumSectionMinEN }], 0, 0, locale);
  const summaryState = answerMinState([{ key: "summary", value: summary, minJP: premiumSummaryMinJP, minEN: premiumSummaryMinEN }], 0, 0, locale);
  // 合計表示用（本体 #2287）。各欄の下限判定は欄ごとの言語判定のままで、合計は全体の判定の単位で出す。
  const combinedState = answerMinState(
    [
      ...groups.map((group) => ({
        key: `sections.${group.position}`,
        value: sections[group.position] ?? "",
        minJP: premiumSectionMinJP,
        minEN: premiumSectionMinEN,
      })),
      { key: "summary", value: summary, minJP: premiumSummaryMinJP, minEN: premiumSummaryMinEN },
    ],
    groups.length * premiumSectionMinJP + premiumSummaryMinJP,
    groups.length * premiumSectionMinEN + premiumSummaryMinEN,
    locale,
  );
  const sectionOverText = (title: string) =>
    L("「{title}」は{max}文字以内で入力してください", { title: translateStoredText(title), max: maxPremiumSectionChars });
  // 入力のたびに再判定し、直った欄の長さ起因の赤字エラーを消す（本体 #2287）。
  const updateSection = (group: (typeof groups)[number], value: string) => {
    setSections((prev) => ({ ...prev, [group.position]: value }));
    if ((!minLengthApplies || sectionState(value).ok) && [...value.trim()].length <= maxPremiumSectionChars) {
      setErrors((prev) =>
        clearLengthError(prev, `sections.${group.position}`, [
          sectionOverText(group.title),
          `「${group.title}」を入力してください`, // i18n-data: APIのエラー文との照合用
          L("「{title}」を入力してください", { title: translateStoredText(group.title) }),
        ]),
      );
    }
  };
  const updateSummary = (value: string) => {
    setSummary(value);
    const state = answerMinState([{ key: "summary", value, minJP: premiumSummaryMinJP, minEN: premiumSummaryMinEN }], 0, 0, locale);
    if (value.trim() !== "" && (!minLengthApplies || state.ok) && [...value.trim()].length <= maxPremiumSummaryChars) {
      setErrors((prev) => clearLengthError(prev, "summary"));
    }
  };

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    const next: Record<string, string> = {};
    for (const group of groups) {
      const value = sections[group.position] ?? "";
      const state = sectionState(value);
      if ([...value.trim()].length > maxPremiumSectionChars) {
        next[`sections.${group.position}`] = sectionOverText(group.title);
      } else if (minLengthApplies && !state.ok) {
        // 動画単位は動画ごと100文字／50 words、旧依頼はグループごと200文字／100 words（本体 #2285・#2287）。
        next[`sections.${group.position}`] = videoFormat
          ? state.japanese
            ? L("この動画は100文字以上で入力してください")
            : L("この動画は50 words以上で入力してください")
          : state.japanese
            ? L("このグループは200文字以上で入力してください")
            : L("このグループは100 words以上で入力してください");
      }
    }
    // まとめは旧依頼だけ必須で空欄不可（本体 #2093）。動画単位ではまとめ欄自体が無い（本体 #2285）。
    if (!videoFormat && [...summary.trim()].length > maxPremiumSummaryChars) {
      next.summary = L("まとめは2000文字以内で入力してください");
    } else if (!videoFormat && summary.trim() === "") {
      next.summary = minLengthApplies
        ? summaryState.japanese
          ? L("まとめは100文字以上で入力してください")
          : L("まとめは50 words以上で入力してください")
        : L("まとめを入力してください");
    } else if (!videoFormat && minLengthApplies && !summaryState.ok) {
      next.summary = summaryState.japanese
        ? L("まとめは100文字以上で入力してください")
        : L("まとめは50 words以上で入力してください");
    }
    if (Object.keys(next).length > 0) {
      setErrors(next);
      scrollToAnswerField(formRef.current, firstErrorField(next, [...groups.map((group) => `sections.${group.position}`), ...(videoFormat ? [] : ["summary"])]));
      return;
    }
    if (!guard.allow([...groups.map((group) => sections[group.position] ?? ""), ...(videoFormat ? [] : [summary])].join("\n"))) return;
    if (!(await confirmDialog({ title: L("送信しますか？"), body: "", confirmLabel: L("送信する"), cancelLabel: L("戻る") }))) return;
    if (!acquire()) return;
    setErrors({});
    try {
      const sent = await apiFetch<CoachReviewRequest>(`/v1/coaching/requests/${request.id}/response`, {
        method: "POST",
        token,
        body: JSON.stringify({
          sections: groups.map((group) => ({
            group_position: group.position,
            body: sections[group.position] ?? "",
            annotation_photo_ids: (photos[group.position] ?? []).map((photo) => photo.id),
          })),
          ...(videoFormat ? {} : { summary }),
        }),
      });
      clearCoachAnswerDraft(request.id, "premium");
      leaveGuard?.setDirty(false);
      onSent(sent);
    } catch (err) {
      const next = fieldErrors(err, locale);
      setErrors(next);
      scrollToAnswerField(formRef.current, firstErrorField(next, [...groups.map((group) => `sections.${group.position}`), ...(videoFormat ? [] : ["summary"])]));
    } finally {
      release();
    }
  }

  return (
    <form ref={formRef} onFocus={guard.onFocus} onInput={guard.onInput} onSubmit={onSubmit} className="space-y-4" data-testid="premium-response-form">
      <h2 className="font-bold">{L("回答を書く")}</h2>
      <p className="text-xs text-slate-300">{t(locale, "coach.detail.contactNote")}</p>
      {guard.notice([
        ...groups.map((group) => ({
          key: `sections.${group.position}`, value: sections[group.position] ?? "",
          limit: maxPremiumSectionChars, update: (value: string) => updateSection(group, value),
        })),
        ...(videoFormat ? [] : [{ key: "summary", value: summary, limit: maxPremiumSummaryChars, update: updateSummary }]),
      ])}
      <p className="text-xs text-slate-300">{L("入力中の回答は、この端末に下書きとして自動保存されます。")}</p>
      {videoFormat ? (
        <p className="text-xs text-slate-300">
          {combinedState.japanese ? L("動画ごとに100文字以上で書いてください。") : L("動画ごとに50 words以上で書いてください。")}
        </p>
      ) : minLengthApplies ? (
        <>
          <p className="text-xs text-slate-300">
            {combinedState.japanese
              ? L("各グループは200文字以上で、まとめは空欄にできず100文字以上で書いてください。日本語の回答は文字数で数えます。")
              : L("各グループは100 words以上で、まとめは空欄にできず50 words以上で書いてください。英語の回答は単語数で数えます。")}
          </p>
          <p data-testid="answer-total-count" className="text-xs text-slate-300">
            {combinedState.japanese
              ? L("合計{total}/{min}字", { total: combinedState.total, min: combinedState.totalMin })
              : L("合計{total}/{min} words", { total: combinedState.total, min: combinedState.totalMin })}
            {combinedState.totalRemaining > 0
              ? " " +
                (combinedState.japanese
                  ? L("全体であと{v0}字です。", { v0: combinedState.totalRemaining })
                  : L("全体であと{v0} wordsです。", { v0: combinedState.totalRemaining }))
              : null}
          </p>
        </>
      ) : null}
      {guard.warning}
      {groups.map((group) => {
        const value = sections[group.position] ?? "";
        const over = [...value.trim()].length > maxPremiumSectionChars;
        const state = sectionState(value);
        const error = errors[`sections.${group.position}`];
        const focus = group.focus_note
          ? athleteText(group.focus_note, group.focus_note_en, group.focus_note_ja, { mine: false, locale, state: group.focus_note_en_translation_state, altState: group.focus_note_ja_translation_state })
          : null;
        const groupVideos = group.videos.flatMap((video, i) => (video.video_url ? [{ video, index: i }] : []));
        return (
          <div key={group.position} className="space-y-2">
          {/* 記入欄の上に、その動画（旧依頼ではグループ）の質問文と小さい動画を付ける（本体 #2092）。 */}
          {/* 動画の大きさは、同じ画面の依頼詳細の動画（幅180px・高さ220pxまで・object-contain）に揃える。 */}
          {focus || groupVideos.length > 0 ? (
            <div data-testid={`premium-form-context-${group.position}`} className="space-y-2 rounded-xl border border-white/15 bg-white/5 p-3">
              {focus ? (
                <div className="space-y-0.5">
                  <p className="text-xs font-semibold text-slate-300">{videoFormat ? L("この動画について見てほしいこと") : L("意識していること・目的・見てほしいこと")}</p>
                  <p className="whitespace-pre-wrap break-words text-sm">{reviewPlainText(focus.text)}</p>
                  {focus.original != null ? <p lang={focus.originalLang} className={originalTextClass}>{L("原文")}: {reviewPlainText(focus.original)}</p> : null}
                  <TranslationNotices states={[focus.state]} />
                </div>
              ) : null}
              {groupVideos.length > 0 ? (
                <ul className="flex flex-wrap gap-2">
                  {groupVideos.map(({ video, index }) => (
                    <li key={video.position} className="space-y-1">
                      {videoFormat ? null : <p className="break-words text-xs font-semibold text-slate-300">{L("{slot}の動画{n}", { slot: group.title, n: index + 1 })}</p>}
                      <CoachingVideo
                        src={video.video_url ?? undefined}
                        poster={video.thumbnail_url || undefined}
                        controls
                        playsInline
                        preload="metadata"
                        className="w-[180px] max-w-full max-h-[220px] rounded-xl bg-black object-contain"
                      />
                    </li>
                  ))}
                </ul>
              ) : null}
            </div>
          ) : null}
          <label className="block space-y-1 text-sm">
            <span className="block break-words font-semibold">{videoFormat ? L("動画{n}への回答", { n: group.position }) : translateStoredText(group.title)}</span>
            <AutoGrowTextarea name={`sections.${group.position}`} data-answer-field={`sections.${group.position}`} rows={6} value={value} onChange={(e) => updateSection(group, e.target.value)} aria-invalid={Boolean(error) || over} />
            <AnswerLengthCounter
              value={value}
              maxChars={maxPremiumSectionChars}
              japanese={state.japanese}
              {...(minLengthApplies ? { minCount: state.counts[0], min: state.mins[0], minRemaining: state.remaining[0] } : {})}
            />
            {error ? <span className="block text-sm text-red-400">{error}</span> : null}
            </label>
            <AnnotationPhotoPicker
              requestId={request.id}
              videos={group.videos.flatMap((video, i) => (video.video_url ? [{ label: videoFormat ? L("動画{n}", { n: group.position }) : L("{title} 動画{n}", { title: translateStoredText(group.title), n: i + 1 }), url: video.video_url }] : []))}
              token={token}
              photos={photos[group.position] ?? []}
              onChange={(next) => setPhotos((prev) => ({ ...prev, [group.position]: next }))}
              error={errors[`sections.${group.position}.annotation_photo_ids`]}
              disabled={pending}
              label={videoFormat ? L("動画{n}の注釈写真（任意・{max}枚まで）", { n: group.position, max: 2 }) : L("「{title}」の注釈写真（任意・{max}枚まで）", { title: translateStoredText(group.title), max: 2 })}
            />
          </div>
        );
      })}
      {videoFormat ? null : (
      <label className="block space-y-1 text-sm">
        <span className="font-semibold">{L("まとめ")}</span>
        <AutoGrowTextarea name="summary" data-answer-field="summary" rows={5} value={summary} onChange={(e) => updateSummary(e.target.value)} aria-invalid={Boolean(errors.summary) || [...summary.trim()].length > maxPremiumSummaryChars} />
        <AnswerLengthCounter
          value={summary}
          maxChars={maxPremiumSummaryChars}
          japanese={summaryState.japanese}
          {...(minLengthApplies ? { minCount: summaryState.counts[0], min: summaryState.mins[0], minRemaining: summaryState.remaining[0] } : {})}
        />
        {errors.summary ? <span className="block text-sm text-red-400">{errors.summary}</span> : null}
      </label>
      )}
      {errors.annotation_photo_ids ? <p className="text-sm text-red-400">{errors.annotation_photo_ids}</p> : null}
      {errors.sections ? <p className="text-sm text-red-400">{errors.sections}</p> : null}
      {errors.form ? <p className="text-sm text-red-400">{errors.form}</p> : null}
      <Button type="submit" className="w-full" disabled={pending || groups.some(group => {
        const value = sections[group.position] ?? "";
        return !value.trim() || [...value.trim()].length > maxPremiumSectionChars || (minLengthApplies && !sectionState(value).ok);
      }) || (!videoFormat && (!summary.trim() || [...summary.trim()].length > maxPremiumSummaryChars || (minLengthApplies && !summaryState.ok)))}>
        {pending ? t(locale, "common.sending") : L("回答を送る")}
      </Button>
    </form>
  );
}


// 児童安全の保護事案を運営へ知らせる導線（本体 #1597）。依頼ID入りの mailto を最低限とし、当局への直接通報が先・並行であることを添える。
function ChildSafetyContact({ requestID }: { requestID: string }) {
  const subject = L("児童安全に関する連絡（依頼ID: {id}）", { id: requestID });
  const body = L("依頼ID: {id}\n日時:\n見聞きした内容（本人の言葉のまま）:\n通報した当局と日時:\n\nファイルを添付しないでください。", { id: requestID });
  const href = `mailto:${supportEmail}?subject=${encodeURIComponent(subject)}&body=${encodeURIComponent(body)}`;
  return (
    <details aria-label={L("児童安全に関する運営への連絡")} className="rounded-2xl border border-white/20 bg-white/5 p-4 text-sm">
      <summary className="flex min-h-11 cursor-pointer items-center text-sm font-semibold">{L("児童安全に関する運営への連絡")}</summary>
      <p className="mt-2 text-xs leading-6 text-slate-200">
        {L("未成年への虐待・ネグレクト・性的被害の疑いを知った場合は、当局へ直接通報し、運営へは並行して知らせてください（運営の返信を待たないでください）。未成年が関わる性的内容は、閲覧を止め、ダウンロード・スクリーンショット・保存・転送をしないでください。")}
      </p>
      <a href={href} className="mt-3 inline-block rounded-full border border-white/25 px-4 py-2 text-sm font-semibold text-slate-100 underline">
        {L("依頼IDを入れて運営へメールする")}
      </a>
    </details>
  );
}

// 翻訳準備中（pending）の項目が残っているか。入れ子（グループ・回答）も含めて探す（本体 #2286）。
function hasPendingTranslation(value: unknown): boolean {
  if (Array.isArray(value)) return value.some(hasPendingTranslation);
  if (!value || typeof value !== "object") return false;
  return Object.entries(value).some(([key, v]) =>
    (key.endsWith("_translation_state") && v === "pending") || hasPendingTranslation(v));
}

// 期限の行。日本時間に加え、現地時刻（異なる場合）と残り時間を出す（本体 #2286）。
// 回答後も消さない。残り時間は回答前だけ出す。
function DueLine({ request, locale }: { request: CoachReviewRequest; locale: Locale }) {
  const local = formatLocalDateTime(request.due_at);
  const answered = request.status === "returned" || request.status === "clarifying";
  return (
    <p className="text-sm text-slate-300">
      {t(locale, "coach.detail.due", { date: formatDateTime(request.due_at) })}
      {local ? <> · {L("あなたの現地時刻")}: {local}</> : null}
      {!answered ? <> · {formatTimeLeft(request.due_at)}</> : null}
    </p>
  );
}

// 申込で選手が任意で書いた選手情報（本体 #1013 補足）。値のある項目だけを、相談内容と並べて出す。
function AthleteInfo({ request }: { request: CoachReviewRequest }) {
  // 選手が書いた欄は、コーチ画面では表示言語の訳があれば訳を主に・原文を併記する（本体 #1567・#1912）。
  const shown = (value: string | null | undefined, en: string | null | undefined, ja: string | null | undefined,
    state: CoachReviewRequest["subject_description_en_translation_state"],
    altState: CoachReviewRequest["subject_description_ja_translation_state"]): DisplayedText | null =>
    value ? athleteText(value, en, ja, { mine: false, state, altState }) : null;
  const rows: { label: string; value?: string; shown?: DisplayedText }[] = [
    // 動画の中でどの選手か（本体 #1175）。動画そのものの特定情報なので、意識していることより上の先頭に出す。
    { label: L("動画の中でどの選手か"), shown: shown(request.subject_description, request.subject_description_en, request.subject_description_ja, request.subject_description_en_translation_state, request.subject_description_ja_translation_state) ?? undefined },
    // 以降は申込フォームと同じ並び（本体 #1201）：自己ベスト → 風速 → 目標タイム → 意識していること。
    { label: L("自己ベスト"), value: request.pb ?? undefined },
    { label: L("風速"), value: request.wind_speed ?? undefined },
    { label: L("目標タイム"), value: request.goal_time ?? undefined },
    { label: L("意識していること"), shown: shown(request.focus_note, request.focus_note_en, request.focus_note_ja, request.focus_note_en_translation_state, request.focus_note_ja_translation_state) ?? undefined },
    // その時の体のコンディション：#1201 で入力をやめた。値のある既存依頼でだけ、従来どおり最後に出す。
    { label: L("その時の体のコンディション"), shown: shown(request.body_condition, request.body_condition_en, request.body_condition_ja, request.body_condition_en_translation_state, request.body_condition_ja_translation_state) ?? undefined },
  ].filter((row) => Boolean(row.value || row.shown));
  if (rows.length === 0) return null;
  return (
    <dl aria-label={L("選手情報")} className="space-y-2">
      {rows.map((row) => (
        <div key={row.label} className="space-y-0.5">
          <dt className="text-xs font-semibold text-slate-300">{row.label}</dt>
          <dd className="whitespace-pre-wrap break-words text-sm">
            {reviewPlainText(row.shown ? row.shown.text : row.value)}
            {row.shown?.original != null ? <span lang={row.shown.originalLang} className={`block ${originalTextClass}`}>{L("原文")}: {reviewPlainText(row.shown.original)}</span> : null}
          </dd>
        </div>
      ))}
      <TranslationNotices states={rows.flatMap((row) => (row.shown ? [row.shown.state] : []))} />
    </dl>
  );
}

export default function CoachReviewRequestPage() {
  const { session, token, loading } = useAuth();
  const locale = useLocale();
  const router = useRouter();
  const { id } = useParams<{ id: string }>();
  const [request, setRequest] = useState<CoachReviewRequest | null>(null);
  const [error, setError] = useState("");
  const [startError, setStartError] = useState("");
  const { pending: starting, acquire: acquireStart, release: releaseStart } = useActionLock();
  // 直前に送った種類。返答の完了表示は送信ボタンの下に消さずに出し、差し戻し・補足は画面中央のカードで3秒後に消す。
  const [withdrawn, setWithdrawn] = useState(false);
  const [sent, setSent] = useState<"response" | "info" | "clarification" | null>(null);
  const answerRef = useRef<HTMLDivElement>(null);
  const sentBannerRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!loading && !session) {
      router.replace(`/login?next=${encodeURIComponent(window.location.pathname)}`);
    }
  }, [loading, session, router]);

  useEffect(() => {
    if (!token || !id) return;
    let cancelled = false;
    apiFetch<CoachReviewRequest>(`/v1/coach/requests/${id}`, { token })
      .then((d) => {
        if (!cancelled) setRequest(d);
      })
      .catch((err) => {
        if (!cancelled) setError(err instanceof ApiRequestError && err.status === 404 ? t(locale, "coach.detail.notFound") : t(locale, "coach.detail.loadError"));
      });
    return () => {
      cancelled = true;
    };
  }, [token, id, locale ]);

  // 翻訳準備中は開き直しなしで訳に切り替わるよう自動で再取得する（本体 #2286）。
  // 画面が見えていない間は取得せず、失敗しても既存表示を保つ。
  const translationPending = request ? hasPendingTranslation(request) : false;
  useEffect(() => {
    if (!token || !id || !translationPending) return;
    const timer = window.setInterval(() => {
      if (document.visibilityState !== "visible") return;
      apiFetch<CoachReviewRequest>(`/v1/coach/requests/${id}`, { token })
        .then((d) => setRequest((prev) => (prev && !d.health_hold && prev.id === d.id ? { ...prev, ...d } : d)))
        .catch(() => undefined);
    }, 5000);
    return () => window.clearInterval(timer);
  }, [token, id, translationPending]);

  // 回答送信後は、送信ボタンの下の完了表示が見える位置へ着地させる（その下に「あなたの回答」が続く）。
  useEffect(() => {
    if (sent === "response") sentBannerRef.current?.scrollIntoView({ behavior: "smooth", block: "start" });
  }, [sent, request?.response]);

  async function start() {
    if (!acquireStart()) return;
    setStartError("");
    try {
      setRequest(await apiFetch<CoachReviewRequest>(`/v1/coach/requests/${id}/start`, { method: "POST", token }));
    } catch (err) {
      setStartError(err instanceof ApiRequestError ? err.message : L("添削を開始できませんでした"));
    } finally {
      releaseStart();
    }
  }

  if (error) return <p className="text-sm text-red-400">{error}</p>;
  if (loading || !session || !request) return <PageLoading screen label={t(locale, "common.loading")} />;
  if (withdrawn) return <div className="space-y-4">
    <p role="status">{L("返却しました。選手に通知し、支払いは取り消し・返金されます。")}</p>
    <button type="button" className="underline" onClick={() => router.push("/coach/reviewing")}>{L("一覧に戻る")}</button>
  </div>;
  if (request.health_hold) return <p role="status" className="mx-auto max-w-md rounded-xl border p-4">{L("運営が内容を確認しています")}</p>;

  const response = request.response;
  // コーチ向けに、選手の相談文の訳があれば表示言語の訳を主に・原文を直下に併記する（本体 #916・#1912）。
  const question = request.question ? athleteText(request.question, request.question_en, request.question_ja, { mine: false, locale, state: request.question_en_translation_state, altState: request.question_ja_translation_state }) : null;

  return (
    <div className="mx-auto max-w-md space-y-6">
      {sent === "response" && response ? (
        <div ref={sentBannerRef} className="scroll-mt-20">
          <SentBanner inline text={t(locale, "coach.detail.responseSent")} />
        </div>
      ) : null}

      {request.health_masked ? <p role="status" className="rounded-xl border p-3 text-sm">{L("依頼の記入内容は運営により削除されました。")}</p> : null}
      <div className="space-y-1">
        <h1 className="flex flex-wrap items-center gap-2 text-2xl font-bold">
          <span>{coachEventLabels[request.event]}</span>
          {isPremium(request) ? <PremiumBadge /> : null}
        </h1>
        <p className="text-sm text-slate-300">{L("状態")}: {coachReviewStatusLabel(request)}</p>
        <DueLine request={request} locale={locale} />
        {typeof request.coach_reward_yen === "number" ? (
          <p className="text-sm text-slate-300">{L("この依頼の報酬")}: {formatYen(request.coach_reward_yen)}</p>
        ) : null}
      </div>

      <section aria-label={L("選手の依頼")} className="space-y-3 rounded-2xl border border-white/20 glass bg-white/5 p-4">
        <h2 className="text-sm font-semibold text-slate-300">{L("選手の依頼")}</h2>
        {request.athlete_minor ? <p className="font-semibold text-amber-200">{L("選手（未成年）")}</p> : null}
        {/* プレミアムは動画ごとに記入欄とタイム・風速を併記する（旧依頼はグループごと。本体 #2285）。 */}
        {isPremium(request) ? (
          <>
            <AthleteInfo request={request} />
            <PremiumVideoGroups groups={request.premium_groups ?? []} viewer="coach" format={isPremiumVideoFormat(request) ? "video" : "group"} />
            <p className="text-xs text-slate-300"><time dateTime={request.created_at}>{formatDateTime(request.created_at)}</time></p>
          </>
        ) : null}
        {isPremium(request) ? null : request.video_url ? (
          <CoachingVideo
            src={request.video_url}
            poster={request.thumbnail_url || undefined}
            controls
            playsInline
            preload="metadata"
            className="mx-auto w-full max-w-[180px] max-h-[220px] rounded-xl bg-black object-contain"
          />
        ) : null}
        {isPremium(request) ? null : (<>
        <div className="space-y-1">
          <p className="whitespace-pre-wrap break-words text-sm">{reviewPlainText(question ? question.text : reviewQuestionText(request))}</p>
          {question?.original != null ? <p lang={question.originalLang} className={originalTextClass}>{L("原文")}: {reviewPlainText(question.original)}</p> : null}
          {question ? <TranslationNotices states={[question.state]} /> : null}
          <p className="text-xs text-slate-300"><time dateTime={request.created_at}>{formatDateTime(request.created_at)}</time></p>
        </div>
        <AthleteInfo request={request} />
        </>)}
      </section>


      {sent === "info" && request.info_request ? <SentBanner text={t(locale, "coach.detail.infoSent")} /> : null}

      {request.info_request ? <ReviewInfoHistory info={request.info_request} viewer="coach" /> : null}

      {request.status === "in_review" && !request.started_at ? (
        <div className="space-y-2">
          <Button type="button" className="w-full" disabled={starting} onClick={() => void start()}>{L("添削をはじめる")}</Button>
          {startError ? <p role="alert" className="text-sm text-red-400">{startError}</p> : null}
        </div>
      ) : null}

      {request.status === "in_review" && request.started_at ? (
        isPremium(request)
          ? <PremiumResponseForm request={request} token={token} onSent={(r) => { setSent("response"); setRequest((prev) => (prev ? { ...prev, ...r } : r)); }} locale={locale} />
          : <ResponseForm request={request} token={token} onSent={(r) => { setSent("response"); setRequest((prev) => (prev ? { ...prev, ...r } : r)); }} locale={locale} />
      ) : null}

      {request.status === "in_review" && !request.info_request && coachingMessagingEnabled ? (
        <CoachInfoRequestForm requestID={request.id} token={token} onSent={(r) => { setSent("info"); setRequest(r); }} />
      ) : null}

      {request.status === "in_review" || (request.status === "needs_info" && request.info_request?.from_status === "in_review") ? (
        <CoachWithdrawForm requestID={request.id} token={token} onWithdrawn={() => { clearCoachAnswerDraft(request.id); setWithdrawn(true); }} />
      ) : null}

      {response ? (
        <div ref={answerRef} className="scroll-mt-4">
          <ReviewResponseView response={response} viewer="coach" premiumGroups={isPremium(request) ? request.premium_groups ?? [] : undefined} premiumVideosPurgedNote={request.videos_purged ? reviewVideosPurgedNote() : null} premiumFormat={isPremiumVideoFormat(request) ? "video" : "group"} />
        </div>
      ) : null}
      {sent === "response" ? (
        <p className="text-xs text-slate-300">{L("報酬は、未払い額へ反映されるまで少し時間がかかる場合があります。反映されていないときは、少し待ってからコーチホームを開き直してください。")}</p>
      ) : null}

      {/* 選手の確認質問への補足（本体 #1181、1回だけ）。送ると状態が返却済みに戻ってフォームが消え、補足は回答の最後に出る。
          応答には取引条件が無いので、手元の依頼に重ねて残す。 */}
      {request.status === "clarifying" && response && !response.hidden && coachingMessagingEnabled ? (
        <ReviewClarificationForm<CoachReviewRequest>
          requestID={request.id}
          token={token}
          onSent={(r) => { setSent("clarification"); setRequest((prev) => (prev ? { ...prev, ...r } : r)); }}
        />
      ) : null}
      {sent === "clarification" ? <SentBanner text={L("補足を送りました")} /> : null}

      {/* 追加質問は販売を終了した（本体 #984）。販売終了前に購入された分だけ、受諾・回答のために出る。 */}
      {response && id ? <CoachingConsultations rootID={id} kind="review" token={token} /> : null}

      {request.work_order ? <WorkOrderView order={request.work_order} /> : null}
      <ChildSafetyContact requestID={request.id} />
    </div>
  );
}
