"use client";

import { CoachingVideo } from "@/components/coaching-video";
import { AnnotationPhotoPicker } from "@/components/annotation-photos";
import { useConfirm } from "@/components/confirm-dialog";
import { useLeaveGuardOptional } from "@/components/leave-guard";
import { clearCoachAnswerDraft, loadCoachAnswerDraft, saveCoachAnswerDraft, type PremiumAnswerDraft, type StandardAnswerDraft } from "@/lib/coach-answer-draft";
import { useSolicitationGuard } from "@/components/contact-notice";
import { coachResponseWarningText, looksLikePrivateSolicitation } from "@/lib/solicitation";
import { WorkOrderView } from "@/components/work-order-terms";
import { PageLoading } from "@/components/page-loading";

import { useAuth } from "@/components/auth-provider";
import { CoachInfoRequestForm, ReviewInfoHistory, SentBanner } from "@/components/review-info-request";
import { ReviewResponseView } from "@/components/review-response";
import { ReviewClarificationForm } from "@/components/review-clarify";
import { PremiumBadge, PremiumVideoGroups } from "@/components/premium-review";
import { isPremium, maxPremiumSectionChars, maxPremiumSummaryChars } from "@/lib/premium";
import { CoachWithdrawForm } from "@/components/review-withdraw";
import { CoachingConsultations } from "@/components/coaching-consultations";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { charLimitCounterText } from "@/components/char-limit-counter";
import { charCount, charLimitLevel, formatCount } from "@/lib/text-limit";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { coachEventLabels } from "@/lib/coach-recruit";
import { coachingMessagingEnabled } from "@/lib/features";
import {
  answerIsJapanese,
  answerMinState,
  answerWordCount,
  premiumSectionMinEN,
  premiumSectionMinJP,
  premiumSummaryMinEN,
  premiumSummaryMinJP,
  standardFieldMins,
  standardTotalMinEN,
  standardTotalMinJP,
} from "@/lib/answer-min-length";
import { athleteText, originalTextClass, type DisplayedText } from "@/lib/coaching-display";
import { TranslationNotices } from "@/components/translation-notice";
import { formatDateTime } from "@/lib/format";
import { supportEmail } from "@/lib/operator";
import { t, type Locale, L, translateStoredText } from "@/lib/i18n";
import { useLocale } from "@/components/locale-provider";
import {
  maxResponseChars,
  maxStandardResponseChars,
  reviewQuestionText,
  reviewVideosPurgedNote,
} from "@/lib/review";
import type { CoachReviewRequest, ReviewAnnotationPhoto } from "@/lib/types";
import { useActionLock } from "@/lib/use-action-lock";
import { useParams, useRouter } from "next/navigation";
import { useEffect, useId, useRef, useState, type FormEvent } from "react";

// 引き受けた依頼に返答を書くコーチの画面。

// コーチの添削回答は、自分のレッスンや公開している SNS・ホームページへの案内を警告しない。私的な誘導だけ初回に止める（本体 #1153）。
const coachResponseGuard = { detect: looksLikePrivateSolicitation, warningText: coachResponseWarningText };

// 入力欄のカウンタ（本体 #2093、#2289 で改訂）。上限は文字数で判定する（API と同じくコードポイント）ので、
// 表示言語にかかわらず「文字数/上限」を常に出す。語数は本文が英語のときだけ前に並べる。
// 語数か文字数かは表示言語ではなく本文の言語で決める（下限判定 answerIsJapanese と同じ）。
// 日本語の回答を英語表示で書いたときに「4 words」と出ていた（12/22 録画）のを直す。
function counterText(value: string, maxChars: number, locale: Locale, japanese?: boolean): string {
  const chars = charLimitCounterText(charCount(value), maxChars);
  const isJapanese = japanese ?? answerIsJapanese([value], locale);
  if (isJapanese || value.trim() === "") return chars;
  return `${L("{v0} words", { v0: formatCount(answerWordCount(value)) })} · ${chars}`;
}

const counterColor = { ok: "text-slate-300", near: "text-amber-300", over: "text-red-400" } as const;

function Field({
  label,
  value,
  onChange,
  error,
  placeholder,
  help,
  maxChars = maxResponseChars,
  minHint,
  locale,
  fieldKey,
  japanese,
}: {
  label: string;
  value: string;
  onChange: (v: string) => void;
  error?: string;
  placeholder?: string;
  // 欄の直下に常時出す書き方の補助文。textarea と aria-describedby で紐付ける（本体 #1176）。
  help?: string;
  maxChars?: number;
  // 文字数下限の残り表示（本体 #1924）。下限対象の依頼でだけ渡す。
  minHint?: string;
  locale: Locale;
  // 記入漏れ時にスクロールする先の目印（本体 #2092）。
  fieldKey?: string;
  // 本文の言語（下限判定と同じ判定結果）。渡さなければこの欄の本文だけで決める。
  japanese?: boolean;
}) {
  const count = charCount(value);
  const level = charLimitLevel(count, maxChars);
  const over = level === "over";
  const helpId = useId();
  return (
    <label className="block space-y-1 text-sm">
      <span className="font-semibold">{label}</span>
      <Textarea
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
      <span className="flex items-baseline justify-between gap-2 text-xs">
        <span className="text-slate-300">{minHint ?? ""}</span>
        <span aria-live="polite" data-char-limit={level} className={`text-right ${counterColor[level]}`}>{counterText(value, maxChars, locale, japanese)}</span>
      </span>
      {/* 赤字の意味を文で示す（12/22 録画：下限は満たしているのに語数が赤字で、理由が分からなかった）。 */}
      {over ? <span className="block text-xs text-red-400">{L("上限を{over}文字超えています。送信前に短くしてください", { over: formatCount(count - maxChars) })}</span> : null}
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
  const guard = useSolicitationGuard(coachResponseGuard);
  const [fix1, setFix1] = useState(() => draftString(draft?.fix1));
  const [drill, setDrill] = useState(() => draftString(draft?.drill));
  const [hitokoto, setHitokoto] = useState(() => draftString(draft?.hitokoto));
  // 依頼の作成時に固定した追加項目（本体 #1086）。固定の4項目の後に、同じ検証（300字・必須）の欄として出す。
  const offerItems = request.offer_items ?? [];
  const [offerBodies, setOfferBodies] = useState<string[]>(() => offerItems.map((_, i) => draftString(draft?.offerBodies?.[i])));
  // 注釈写真（本体 #2052）。回答の見本動画・見どころの代わり。任意・2枚まで。
  const [photos, setPhotos] = useState<ReviewAnnotationPhoto[]>(() => draftPhotos(draft?.photos));
  const formRef = useRef<HTMLFormElement>(null);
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
  // 欄を直したら、その欄のエラーと全体の下限エラーを消す（本体 #2289。再送信まで赤字が残っていた）。
  const edited = (key: string, set: (v: string) => void) => (v: string) => {
    set(v);
    setErrors((prev) => {
      if (!prev[key] && !prev.response_total && !prev.form) return prev;
      const next = { ...prev };
      delete next[key];
      delete next.response_total;
      delete next.form;
      return next;
    });
  };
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
  const minHint = (i: number) =>
    minLengthApplies
      ? minState.remaining[i] > 0
        ? minState.japanese
          ? L("あと{v0}字", { v0: minState.remaining[i] })
          : L("あと{v0} words", { v0: minState.remaining[i] })
        : L("下限クリア")
      : undefined;

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    // 上限超過は送信前に止める（本体 #2289。送信後のエラーで初めて分かっていた）。文言は API と同じ。
    const overLimit: Record<string, string> = {};
    const standardFields: [string, string, string][] = [
      ["good_point", good, L("良い点は1000文字以内で入力してください")],
      ["fix_points", fix1, L("改善点は1000文字以内で入力してください")],
      ["drill", drill, L("ドリルは1000文字以内で入力してください")],
      ["hitokoto", hitokoto, L("コーチなら明日から何をするかは1000文字以内で入力してください")],
    ];
    for (const [key, value, message] of standardFields) {
      if (charCount(value) > maxStandardResponseChars) overLimit[key] = message;
    }
    offerItems.forEach((title, i) => {
      if (charCount(offerBodies[i] ?? "") > maxResponseChars) overLimit[`offer_items.${i}`] = L("{title}は{max}文字以内で入力してください", { title, max: maxResponseChars });
    });
    if (Object.keys(overLimit).length > 0) {
      setErrors(overLimit);
      scrollToAnswerField(formRef.current, firstErrorField(overLimit, ["good_point", "fix_points", "drill", "hitokoto", ...offerItems.map((_, i) => `offer_items.${i}`)]));
      return;
    }
    if (minLengthApplies && !minState.ok) {
      // 案内は表示言語で分ける（本体 #2093）：日本語表示は文字数だけ、英語表示は単語数だけ（辞書で訳し分ける）。
      const messages = [
        L("良い点は50文字以上で入力してください"),
        L("改善点は100文字以上で入力してください"),
        L("ドリルは50文字以上で入力してください"),
        L("コーチなら明日から何をするかは50文字以上で入力してください"),
      ];
      const keys = ["good_point", "fix_points", "drill", "hitokoto"];
      const next: Record<string, string> = {};
      minState.remaining.forEach((r, i) => {
        if (r > 0) next[keys[i]] = messages[i];
      });
      if (minState.totalRemaining > 0) next.response_total = L("回答全体で330文字以上で入力してください");
      setErrors(next);
      scrollToAnswerField(formRef.current, firstErrorField(next, keys) ?? "good_point");
      return;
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
    <form ref={formRef} onSubmit={onSubmit} className="space-y-4">
      <h2 className="font-bold">{t(locale, "coach.detail.responseTitle")}</h2>
      <p className="text-xs text-slate-300">
        {t(locale, "coach.detail.contactNote")}
      </p>
      <p className="text-xs text-slate-300">{L("入力中の回答は、この端末に下書きとして自動保存されます。")}</p>
      {guard.warning}
      {minLengthApplies ? (
        <>
          <p className="text-xs text-slate-300">
            {L("回答は全体で330文字以上、目安は470文字です。各項目の下限も満たしてください。")}
            {/* 英語は文の間に空白が要る（12/22 録画で「minimum.170」とつながっていた）。 */}
            {locale === "en" ? " " : ""}
            {L("各項目は1000文字までです。各欄の下の文字数を見てください。")}
          </p>
          {/* 合計を常に出す（本体 #2289）。数え方は本文の言語で決める（下限判定と同じ）。 */}
          <p data-testid="answer-total" className="text-xs text-slate-300">
            {minState.japanese ? L("合計{v0}字", { v0: formatCount(minState.total) }) : L("合計 {v0} words", { v0: formatCount(minState.total) })}
            {minState.totalRemaining > 0 ? (locale === "en" ? " · " : "・") : null}
            {minState.totalRemaining > 0
              ? minState.japanese
                ? L("全体であと{v0}字です。", { v0: minState.totalRemaining })
                : L("全体であと{v0} wordsです。", { v0: minState.totalRemaining })
              : null}
          </p>
        </>
      ) : null}
      {errors.response_total ? <p className="text-sm text-red-400">{errors.response_total}</p> : null}
      {/* 回答の型（本体 #1067）：良い点→改善点→おすすめのドリル→コーチなら明日から何をするか（hitokoto 列を流用）。 */}
      <Field fieldKey="good_point" label={t(locale, "coach.detail.good")} value={good} onChange={edited("good_point", setGood)} error={errors.good_point} maxChars={maxStandardResponseChars} japanese={minState.japanese} minHint={minHint(0)} locale={locale} help={minLengthApplies ? L("どこが良くて、なぜ良いかを書いてください") : undefined} />
      <Field fieldKey="fix_points" label={L("改善点")} value={fix1} onChange={edited("fix_points", setFix1)} error={errors.fix_points} maxChars={maxStandardResponseChars} japanese={minState.japanese} minHint={minHint(1)} locale={locale} help={minLengthApplies ? L("どこで何が起きていて、なぜ直す必要があるかを書いてください") : undefined} />
      <Field fieldKey="drill" label={t(locale, "coach.detail.drill")} value={drill} onChange={edited("drill", setDrill)} error={errors.drill} maxChars={maxStandardResponseChars} japanese={minState.japanese} minHint={minHint(2)} locale={locale} help={L("ドリル名・意図（どの改善点のためか）・やり方・回数やセット数・意識するポイントを書いてください")} />
      <Field fieldKey="hitokoto" label={L("コーチなら明日から何をするか")} value={hitokoto} onChange={edited("hitokoto", setHitokoto)} error={errors.hitokoto} maxChars={maxStandardResponseChars} japanese={minState.japanese} minHint={minHint(3)} locale={locale} help={minLengthApplies ? L("何を、どのくらい、どう意識してやるかを書いてください") : undefined} />
      {/* 追加項目（本体 #1086）。タイトルはコーチの自由入力なので原文のまま出す。 */}
      {offerItems.map((title, i) => (
        <Field
          fieldKey={`offer_items.${i}`}
          key={`${i}-${title}`}
          label={title}
          value={offerBodies[i] ?? ""}
          onChange={edited(`offer_items.${i}`, (v) => setOfferBodies((prev) => prev.map((b, j) => (j === i ? v : b))))}
          error={errors[`offer_items.${i}`]}
          locale={locale}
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
      <Button type="submit" className="w-full" disabled={pending}>
        {pending ? t(locale, "common.sending") : t(locale, "coach.detail.sendResponse")}
      </Button>
    </form>
  );
}

// プレミアムの返却（本体 #1053 補足）：動画があるグループごとの自由記入（各2000字、項目分けなし）＋グループごとの任意の注釈写真（本体 #2052、各2枚まで）＋最後のまとめ（2000字）。
// 根拠はグループ名（テーマ名）で引用する（依頼内容のグループ表示がそのまま引用になる）。
function PremiumResponseForm({ request, token, onSent, locale }: { request: CoachReviewRequest; token: string | null; onSent: (r: CoachReviewRequest) => void; locale: Locale }) {
  const confirmDialog = useConfirm();
  const groups = request.premium_groups ?? [];
  const guard = useSolicitationGuard(coachResponseGuard);
  // 下書き（本体 #2092）。この端末の localStorage から復元し、入力のたびに保存する。送信成功で破棄する。
  const [draft] = useState(() => loadCoachAnswerDraft<PremiumAnswerDraft>(request.id, "premium"));
  const [summary, setSummary] = useState(() => draftString(draft?.summary));
  const [sections, setSections] = useState<Record<number, string>>(() =>
    Object.fromEntries(groups.flatMap((group) => {
      const value = draftString(draft?.sections?.[group.position]);
      return value ? [[group.position, value]] : [];
    })));
  // グループごとの注釈写真（本体 #2052）。各2枚まで、まとめには付けない。
  const [photos, setPhotos] = useState<Record<number, ReviewAnnotationPhoto[]>>(() =>
    Object.fromEntries(groups.flatMap((group) => {
      const list = draftPhotos(draft?.photos?.[group.position]);
      return list.length ? [[group.position, list]] : [];
    })));
  const formRef = useRef<HTMLFormElement>(null);
  const dirty = summary !== "" || Object.values(sections).some((value) => value !== "")
    || Object.values(photos).some((list) => list.length > 0);
  const leaveGuard = useAnswerLeaveGuard(dirty, locale);
  useEffect(() => {
    if (!dirty) {
      clearCoachAnswerDraft(request.id, "premium");
      return;
    }
    saveCoachAnswerDraft<PremiumAnswerDraft>(request.id, "premium", { sections, summary, photos });
  }, [dirty, sections, summary, photos, request.id]);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const { pending, acquire, release } = useActionLock();
  // 文字数下限（本体 #1924）。版1以上の依頼でだけ、各グループとまとめに表示と送信前チェックを行う。
  const minLengthApplies = (request.answer_min_length_version ?? 0) >= 1;
  const sectionState = (value: string) =>
    answerMinState([{ key: "section", value, minJP: premiumSectionMinJP, minEN: premiumSectionMinEN }], 0, 0, locale);
  const summaryState = answerMinState([{ key: "summary", value: summary, minJP: premiumSummaryMinJP, minEN: premiumSummaryMinEN }], 0, 0, locale);
  const remainingHint = (state: ReturnType<typeof answerMinState>) =>
    state.remaining[0] > 0
      ? state.japanese
        ? L("あと{v0}字", { v0: state.remaining[0] })
        : L("あと{v0} words", { v0: state.remaining[0] })
      : L("下限クリア");

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    const next: Record<string, string> = {};
    if (minLengthApplies) {
      for (const group of groups) {
        if (!sectionState(sections[group.position] ?? "").ok) {
          next[`sections.${group.position}`] = L("このグループは200文字以上で入力してください");
        }
      }
    }
    // まとめは必須で空欄不可（本体 #2093）。APIも空欄を弾くため、送信前に同じ判定で止める。
    if (summary.trim() === "") {
      next.summary = minLengthApplies ? L("まとめは100文字以上で入力してください") : L("まとめを入力してください");
    } else if (minLengthApplies && !summaryState.ok) {
      next.summary = L("まとめは100文字以上で入力してください");
    }
    if (Object.keys(next).length > 0) {
      setErrors(next);
      scrollToAnswerField(formRef.current, firstErrorField(next, [...groups.map((group) => `sections.${group.position}`), "summary"]));
      return;
    }
    if (!guard.allow([...groups.map((group) => sections[group.position] ?? ""), summary].join("\n"))) return;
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
          summary,
        }),
      });
      clearCoachAnswerDraft(request.id, "premium");
      leaveGuard?.setDirty(false);
      onSent(sent);
    } catch (err) {
      const next = fieldErrors(err, locale);
      setErrors(next);
      scrollToAnswerField(formRef.current, firstErrorField(next, [...groups.map((group) => `sections.${group.position}`), "summary"]));
    } finally {
      release();
    }
  }

  return (
    <form ref={formRef} onSubmit={onSubmit} className="space-y-4" data-testid="premium-response-form">
      <h2 className="font-bold">{L("回答を書く")}</h2>
      <p className="text-xs text-slate-300">{t(locale, "coach.detail.contactNote")}</p>
      <p className="text-xs text-slate-300">{L("入力中の回答は、この端末に下書きとして自動保存されます。")}</p>
      {minLengthApplies ? (
        <p className="text-xs text-slate-300">{L("各グループは200文字以上で、まとめは空欄にできず100文字以上で書いてください。")}</p>
      ) : null}
      {guard.warning}
      {groups.map((group) => {
        const value = sections[group.position] ?? "";
        const over = value.length > maxPremiumSectionChars;
        const error = errors[`sections.${group.position}`];
        const focus = group.focus_note
          ? athleteText(group.focus_note, group.focus_note_en, group.focus_note_ja, { mine: false, locale, state: group.focus_note_en_translation_state, altState: group.focus_note_ja_translation_state })
          : null;
        const groupVideos = group.videos.flatMap((video, i) => (video.video_url ? [{ video, index: i }] : []));
        return (
          <div key={group.position} className="space-y-2">
          {/* 記入欄の上に、そのグループの質問文と小さい動画を付ける（本体 #2092）。 */}
          {focus || groupVideos.length > 0 ? (
            <div data-testid={`premium-form-context-${group.position}`} className="space-y-2 rounded-xl border border-white/15 bg-white/5 p-3">
              {focus ? (
                <div className="space-y-0.5">
                  <p className="text-xs font-semibold text-slate-300">{L("意識していること・目的・見てほしいこと")}</p>
                  <p className="whitespace-pre-wrap break-words text-sm">{focus.text}</p>
                  {focus.original != null ? <p lang={focus.originalLang} className={originalTextClass}>{focus.original}</p> : null}
                  <TranslationNotices states={[focus.state]} />
                </div>
              ) : null}
              {groupVideos.length > 0 ? (
                <ul className="flex flex-wrap gap-2">
                  {groupVideos.map(({ video, index }) => (
                    <li key={video.position} className="space-y-1">
                      <p className="break-words text-xs font-semibold text-slate-300">{L("{slot}の動画{n}", { slot: group.title, n: index + 1 })}</p>
                      <CoachingVideo
                        src={video.video_url ?? undefined}
                        poster={video.thumbnail_url || undefined}
                        controls
                        playsInline
                        preload="metadata"
                        className="w-[150px] max-w-full max-h-[190px] rounded-lg bg-black object-contain"
                      />
                    </li>
                  ))}
                </ul>
              ) : null}
            </div>
          ) : null}
          <label className="block space-y-1 text-sm">
            <span className="block break-words font-semibold">{translateStoredText(group.title)}</span>
            <Textarea data-answer-field={`sections.${group.position}`} rows={6} value={value} onChange={(e) => setSections((prev) => ({ ...prev, [group.position]: e.target.value }))} aria-invalid={Boolean(error) || over} />
            <span className="flex items-baseline justify-between text-xs">
              <span className="text-slate-300">{minLengthApplies ? remainingHint(sectionState(value)) : ""}</span>
              <span className={over ? "text-red-400" : "text-slate-300"}>{counterText(value, maxPremiumSectionChars, locale)}</span>
            </span>
            {error ? <span className="block text-sm text-red-400">{error}</span> : null}
            </label>
            <AnnotationPhotoPicker
              requestId={request.id}
              videos={group.videos.flatMap((video, i) => (video.video_url ? [{ label: L("{title} 動画{n}", { title: translateStoredText(group.title), n: i + 1 }), url: video.video_url }] : []))}
              token={token}
              photos={photos[group.position] ?? []}
              onChange={(next) => setPhotos((prev) => ({ ...prev, [group.position]: next }))}
              error={errors[`sections.${group.position}.annotation_photo_ids`]}
              disabled={pending}
              label={L("「{title}」の注釈写真（任意・{max}枚まで）", { title: translateStoredText(group.title), max: 2 })}
            />
          </div>
        );
      })}
      <label className="block space-y-1 text-sm">
        <span className="font-semibold">{L("まとめ")}</span>
        <Textarea data-answer-field="summary" rows={5} value={summary} onChange={(e) => setSummary(e.target.value)} aria-invalid={Boolean(errors.summary) || summary.length > maxPremiumSummaryChars} />
        <span className="flex items-baseline justify-between text-xs">
          <span className="text-slate-300">{minLengthApplies ? remainingHint(summaryState) : ""}</span>
          <span className={summary.length > maxPremiumSummaryChars ? "text-red-400" : "text-slate-300"}>{counterText(summary, maxPremiumSummaryChars, locale)}</span>
        </span>
        {errors.summary ? <span className="block text-sm text-red-400">{errors.summary}</span> : null}
      </label>
      {errors.annotation_photo_ids ? <p className="text-sm text-red-400">{errors.annotation_photo_ids}</p> : null}
      {errors.sections ? <p className="text-sm text-red-400">{errors.sections}</p> : null}
      {errors.form ? <p className="text-sm text-red-400">{errors.form}</p> : null}
      <Button type="submit" className="w-full" disabled={pending}>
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
            {row.shown ? row.shown.text : row.value}
            {row.shown?.original != null ? <span lang={row.shown.originalLang} className={`block ${originalTextClass}`}>{row.shown.original}</span> : null}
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
  // 直前に送った種類。完了バナーを画面中央のカードで表示し、部品内のタイマーで3秒後に消す。
  const [sent, setSent] = useState<"response" | "info" | "clarification" | null>(null);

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

  const response = request.response;
  // コーチ向けに、選手の相談文の訳があれば表示言語の訳を主に・原文を直下に併記する（本体 #916・#1912）。
  const question = request.question ? athleteText(request.question, request.question_en, request.question_ja, { mine: false, locale, state: request.question_en_translation_state, altState: request.question_ja_translation_state }) : null;

  return (
    <div className="mx-auto max-w-md space-y-6">
      <div className="space-y-1">
        <h1 className="flex flex-wrap items-center gap-2 text-2xl font-bold">
          <span>{coachEventLabels[request.event]}</span>
          {isPremium(request) ? <PremiumBadge /> : null}
        </h1>
        {request.status === "in_review" ? (
          <p className="text-sm text-slate-300">{t(locale, "coach.detail.due", { date: formatDateTime(request.due_at) })}</p>
        ) : null}
      </div>

      <section aria-label={L("依頼内容")} className="space-y-3 rounded-2xl border border-white/20 glass bg-white/5 p-4">
        <h2 className="text-sm font-semibold text-slate-300">{L("依頼内容")}</h2>
        {/* プレミアム（本体 #1053 補足）は、動画をグループごとにまとめ、各グループの意識・目的と、レースのグループの動画のタイム・風速・コンディションを併記する。 */}
        {isPremium(request) ? (
          <>
            <AthleteInfo request={request} />
            <PremiumVideoGroups groups={request.premium_groups ?? []} viewer="coach" />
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
          <p className="whitespace-pre-wrap break-words text-sm">{question ? question.text : reviewQuestionText(request)}</p>
          {question?.original != null ? <p lang={question.originalLang} className={originalTextClass}>{question.original}</p> : null}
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
          ? <PremiumResponseForm request={request} token={token} onSent={(r) => { setSent("response"); setRequest(r); }} locale={locale} />
          : <ResponseForm request={request} token={token} onSent={(r) => { setSent("response"); setRequest(r); }} locale={locale} />
      ) : null}

      {request.status === "in_review" && !request.info_request && coachingMessagingEnabled ? (
        <CoachInfoRequestForm requestID={request.id} token={token} onSent={(r) => { setSent("info"); setRequest(r); }} />
      ) : null}

      {request.status === "in_review" || (request.status === "needs_info" && request.info_request?.from_status === "in_review") ? (
        <CoachWithdrawForm requestID={request.id} token={token} onWithdrawn={() => { clearCoachAnswerDraft(request.id); router.push("/coach/reviewing"); }} />
      ) : null}

      {sent === "response" && response ? <SentBanner text={t(locale, "coach.detail.responseSent")} /> : null}

      {response ? <ReviewResponseView response={response} viewer="coach" premiumGroups={isPremium(request) ? request.premium_groups ?? [] : undefined} premiumVideosPurgedNote={request.videos_purged ? reviewVideosPurgedNote() : null} /> : null}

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
