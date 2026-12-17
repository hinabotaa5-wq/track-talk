"use client";

import { CoachingVideo } from "@/components/coaching-video";
import { useConfirm } from "@/components/confirm-dialog";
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
import { UploadProgress } from "@/components/upload-progress";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { coachEventLabels, coachTierLabels } from "@/lib/coach-recruit";
import { eagerVideoQuery, uploadVideoToCloudinary, type CloudinarySignature, type CloudinaryUploadProgress } from "@/lib/cloudinary-upload";
import { coachingMessagingEnabled } from "@/lib/features";
import { answerMinState } from "@/lib/answer-min-length";
import { athleteText, originalTextClass, type DisplayedText } from "@/lib/coaching-display";
import { TranslationNotices } from "@/components/translation-notice";
import { formatDateTime } from "@/lib/format";
import { supportEmail } from "@/lib/operator";
import { t, type Locale, L } from "@/lib/i18n";
import { useLocale } from "@/components/locale-provider";
import {
  maxResponseChars,
  maxStandardResponseChars,
  maxReviewSeconds,
  reviewQuestionText,
  reviewVideosPurgedNote,
  tooLong,
  videoDuration,
} from "@/lib/review";
import type { CoachReviewRequest } from "@/lib/types";
import { useActionLock } from "@/lib/use-action-lock";
import { useParams, useRouter } from "next/navigation";
import { useEffect, useId, useRef, useState, type FormEvent } from "react";

// 引き受けた依頼に返答を書くコーチの画面。

const maxBytes = 100 * 1024 * 1024;

// コーチの添削回答は、自分のレッスンや公開している SNS・ホームページへの案内を警告しない。私的な誘導だけ初回に止める（本体 #1153）。
const coachResponseGuard = { detect: looksLikePrivateSolicitation, warningText: coachResponseWarningText };

function Field({
  label,
  value,
  onChange,
  error,
  placeholder,
  help,
  maxChars = maxResponseChars,
  minHint,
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
}) {
  const over = value.length > maxChars;
  const helpId = useId();
  return (
    <label className="block space-y-1 text-sm">
      <span className="font-semibold">{label}</span>
      <Textarea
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
      <span className="flex items-baseline justify-between text-xs">
        <span className="text-slate-300">{minHint ?? ""}</span>
        <span className={over ? "text-red-400" : "text-slate-300"}>
          {value.length}/{maxChars}
        </span>
      </span>
      {error ? <span className="block text-sm text-red-400">{error}</span> : null}
    </label>
  );
}

// 見本動画の見どころ（本体 #1177）。見本動画のファイルを選んだときだけ出す必須欄（300字）。翻訳はせず原文のまま選手に出る。
function DemoVideoNoteField({ value, onChange, error }: { value: string; onChange: (v: string) => void; error?: string }) {
  return (
    <Field
      label={L("見本動画の見どころ（必須）")}
      value={value}
      onChange={onChange}
      error={error}
      help={L("動画を付けるときは、どこを見てほしいかを必ず書いてください")}
    />
  );
}

// demoNoteMissing は、動画を付けるのに見どころが空なら、アップロードの前に止めるための指摘を返す（API も同じ検証をする）。
function demoNoteMissing(file: File | null, note: string): Record<string, string> | null {
  return file && note.trim() === "" ? { demo_video_note: L("見本動画の見どころを入力してください") } : null;
}

function fieldErrors(err: unknown, locale: Locale): Record<string, string> {
  if (err instanceof ApiRequestError) return err.fields ?? { form: err.message };
  return { form: err instanceof Error ? err.message : t(locale, "common.sendFailed") };
}

function ResponseForm({ request, token, onSent, locale }: { request: CoachReviewRequest; token: string | null; onSent: (r: CoachReviewRequest) => void; locale: Locale }) {
  const confirmDialog = useConfirm();
  const [good, setGood] = useState("");
  const guard = useSolicitationGuard(coachResponseGuard);
  const [fix1, setFix1] = useState("");
  const [drill, setDrill] = useState("");
  const [hitokoto, setHitokoto] = useState("");
  // 依頼の作成時に固定した追加項目（本体 #1086）。固定の4項目の後に、同じ検証（300字・必須）の欄として出す。
  const offerItems = request.offer_items ?? [];
  const [offerBodies, setOfferBodies] = useState<string[]>(() => offerItems.map(() => ""));
  const [file, setFile] = useState<File | null>(null);
  const uploaded = useRef<{ file: File; id: string } | null>(null);
  const [demoNote, setDemoNote] = useState("");
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [upload, setUpload] = useState<CloudinaryUploadProgress | null>(null);
  const { pending, acquire, release } = useActionLock();
  // 文字数下限（本体 #1924）。版1以上の依頼でだけ表示と送信前チェックを行う。
  const minLengthApplies = (request.answer_min_length_version ?? 0) >= 1;
  const minState = answerMinState(
    [
      { key: "good_point", value: good, minJP: 80, minEN: 45 },
      { key: "fix_points", value: fix1, minJP: 150, minEN: 80 },
      { key: "drill", value: drill, minJP: 80, minEN: 45 },
      { key: "hitokoto", value: hitokoto, minJP: 80, minEN: 45 },
    ],
    500,
    250,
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

  async function onPickFile(picked: File | null) {
    setErrors({});
    setFile(picked);
    if (!picked) return;
    if (picked.size > maxBytes) {
      setErrors({ demo_video_public_id: t(locale, "coach.detail.demoTooBig") });
      setFile(null);
    } else if (tooLong(await videoDuration(picked))) {
      setErrors({ demo_video_public_id: t(locale, "coach.detail.demoTooLong", { seconds: maxReviewSeconds }) });
      setFile(null);
    }
  }

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (minLengthApplies && !minState.ok) {
      const messages = [
        L("良い点は80文字以上、または英語で45 words以上で入力してください"),
        L("改善点は150文字以上、または英語で80 words以上で入力してください"),
        L("ドリルは80文字以上、または英語で45 words以上で入力してください"),
        L("コーチなら明日から何をするかは80文字以上、または英語で45 words以上で入力してください"),
      ];
      const keys = ["good_point", "fix_points", "drill", "hitokoto"];
      const next: Record<string, string> = {};
      minState.remaining.forEach((r, i) => {
        if (r > 0) next[keys[i]] = messages[i];
      });
      if (minState.totalRemaining > 0) next.response_total = L("回答全体で500文字以上、または英語で250 words以上で入力してください");
      setErrors(next);
      return;
    }
    const missing = demoNoteMissing(file, demoNote);
    if (missing) {
      setErrors(missing);
      return;
    }
    if (!guard.allow([good, fix1, drill, hitokoto, ...offerBodies, ...(file ? [demoNote] : [])].join("\n"))) return;
    if (!(await confirmDialog({ title: L("送信しますか？"), body: "", confirmLabel: L("送信する"), cancelLabel: L("戻る") }))) return;
    if (!acquire()) return;
    setErrors({});
    try {
      let demo = "";
      if (file && uploaded.current?.file === file) {
        // 返答がエラーになって直して送り直すときは、上げ済みの動画を使い回す（同じ動画を上げ直して孤児を増やさない）。
        demo = uploaded.current.id;
      } else if (file) {
        const signed = await apiFetch<CloudinarySignature>(`/v1/uploads/coaching-video${eagerVideoQuery}`, { method: "POST", token });
        setUpload({ loaded: 0, total: file.size, percent: 0 });
        const payload = await uploadVideoToCloudinary(file, signed, token, setUpload);
        if (payload.public_id !== signed.public_id) throw new Error(L("アップロードに失敗しました"));
        demo = payload.public_id;
        uploaded.current = { file, id: demo };
      }
      const sent = await apiFetch<CoachReviewRequest>(`/v1/coaching/requests/${request.id}/response`, {
        method: "POST",
        token,
        body: JSON.stringify({
          good_point: good,
          fix_points: [fix1],
          drill,
          hitokoto,
          ...(offerItems.length ? { offer_items: offerBodies } : {}),
          demo_video_public_id: demo,
          // 見どころは動画を送るときだけ付ける（ファイルを取り消したら、欄に残った値は送らない）。
          ...(demo ? { demo_video_note: demoNote } : {}),
        }),
      });
      onSent(sent);
    } catch (err) {
      setErrors(fieldErrors(err, locale));
    } finally {
      setUpload(null);
      release();
    }
  }

  return (
    <form onSubmit={onSubmit} className="space-y-4">
      <h2 className="font-bold">{t(locale, "coach.detail.responseTitle")}</h2>
      <p className="text-xs text-slate-300">
        {t(locale, "coach.detail.contactNote")}
      </p>
      {guard.warning}
      {minLengthApplies ? (
        <p className="text-xs text-slate-300">
          {L("回答は全体で500文字以上（英語は250 words以上）、目安は700文字（350 words）です。各項目の下限も満たしてください。")}
          {minState.totalRemaining > 0
            ? minState.japanese
              ? L("全体であと{v0}字です。", { v0: minState.totalRemaining })
              : L("全体であと{v0} wordsです。", { v0: minState.totalRemaining })
            : null}
        </p>
      ) : null}
      {errors.response_total ? <p className="text-sm text-red-400">{errors.response_total}</p> : null}
      {/* 回答の型（本体 #1067）：良い点→改善点→おすすめのドリル→コーチなら明日から何をするか（hitokoto 列を流用）。 */}
      <Field label={t(locale, "coach.detail.good")} value={good} onChange={setGood} error={errors.good_point} maxChars={maxStandardResponseChars} minHint={minHint(0)} help={minLengthApplies ? L("どこが良くて、なぜ良いかを書いてください") : undefined} />
      <Field label={L("改善点")} value={fix1} onChange={setFix1} error={errors.fix_points} maxChars={maxStandardResponseChars} minHint={minHint(1)} help={minLengthApplies ? L("どこで何が起きていて、なぜ直す必要があるかを書いてください") : undefined} />
      <Field label={t(locale, "coach.detail.drill")} value={drill} onChange={setDrill} error={errors.drill} maxChars={maxStandardResponseChars} minHint={minHint(2)} help={L("ドリル名・意図（どの改善点のためか）・やり方・回数やセット数・意識するポイントを書いてください")} />
      <Field label={L("コーチなら明日から何をするか")} value={hitokoto} onChange={setHitokoto} error={errors.hitokoto} maxChars={maxStandardResponseChars} minHint={minHint(3)} help={minLengthApplies ? L("何を、どのくらい、どう意識してやるかを書いてください") : undefined} />
      {/* 追加項目（本体 #1086）。タイトルはコーチの自由入力なので原文のまま出す。 */}
      {offerItems.map((title, i) => (
        <Field
          key={`${i}-${title}`}
          label={title}
          value={offerBodies[i] ?? ""}
          onChange={(v) => setOfferBodies((prev) => prev.map((b, j) => (j === i ? v : b)))}
          error={errors[`offer_items.${i}`]}
        />
      ))}
      {errors.offer_items ? <p className="text-sm text-red-400">{errors.offer_items}</p> : null}
      <label className="block space-y-1 text-sm">
        <span className="font-semibold">{t(locale, "coach.detail.demoVideo", { seconds: maxReviewSeconds })}</span>
        <input
          className="block w-full text-sm text-slate-300 file:mr-3 file:rounded-full file:border-0 file:bg-white/15 file:px-3 file:py-2 file:text-sm file:font-semibold file:text-slate-100"
          type="file"
          accept="video/mp4,video/quicktime,video/webm"
          onChange={(e) => void onPickFile(e.target.files?.[0] ?? null)}
          disabled={pending}
        />
        {errors.demo_video_public_id ? <span className="block text-sm text-red-400">{errors.demo_video_public_id}</span> : null}
      </label>
      {file ? <DemoVideoNoteField value={demoNote} onChange={setDemoNote} error={errors.demo_video_note} /> : null}
      {upload && file ? <UploadProgress noun="動画" phase="upload" progress={upload} fileName={file.name} fileSize={file.size} /> : null}
      {errors.form ? <p className="text-sm text-red-400">{errors.form}</p> : null}
      <Button type="submit" className="w-full" disabled={pending}>
        {pending ? t(locale, "common.sending") : t(locale, "coach.detail.sendResponse")}
      </Button>
    </form>
  );
}

// プレミアムの返却（本体 #1053 補足）：動画があるグループごとの自由記入（各2000字、項目分けなし）＋最後のまとめ（2000字）＋任意の見本動画。
// 根拠はグループ名（テーマ名）で引用する（依頼内容のグループ表示がそのまま引用になる）。
function PremiumResponseForm({ request, token, onSent, locale }: { request: CoachReviewRequest; token: string | null; onSent: (r: CoachReviewRequest) => void; locale: Locale }) {
  const confirmDialog = useConfirm();
  const groups = request.premium_groups ?? [];
  const guard = useSolicitationGuard(coachResponseGuard);
  const [summary, setSummary] = useState("");
  const [sections, setSections] = useState<Record<number, string>>({});
  const [file, setFile] = useState<File | null>(null);
  const uploaded = useRef<{ file: File; id: string } | null>(null);
  const [demoNote, setDemoNote] = useState("");
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [upload, setUpload] = useState<CloudinaryUploadProgress | null>(null);
  const { pending, acquire, release } = useActionLock();
  // 文字数下限（本体 #1924）。版1以上の依頼でだけ、各グループとまとめに表示と送信前チェックを行う。
  const minLengthApplies = (request.answer_min_length_version ?? 0) >= 1;
  const sectionState = (value: string) =>
    answerMinState([{ key: "section", value, minJP: 300, minEN: 150 }], 0, 0, locale);
  const summaryState = answerMinState([{ key: "summary", value: summary, minJP: 200, minEN: 100 }], 0, 0, locale);
  const remainingHint = (state: ReturnType<typeof answerMinState>) =>
    state.remaining[0] > 0
      ? state.japanese
        ? L("あと{v0}字", { v0: state.remaining[0] })
        : L("あと{v0} words", { v0: state.remaining[0] })
      : L("下限クリア");

  async function onPickFile(picked: File | null) {
    setErrors({});
    setFile(picked);
    if (!picked) return;
    if (picked.size > maxBytes) {
      setErrors({ demo_video_public_id: t(locale, "coach.detail.demoTooBig") });
      setFile(null);
    } else if (tooLong(await videoDuration(picked))) {
      setErrors({ demo_video_public_id: t(locale, "coach.detail.demoTooLong", { seconds: maxReviewSeconds }) });
      setFile(null);
    }
  }

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    if (minLengthApplies) {
      const next: Record<string, string> = {};
      for (const group of groups) {
        if (!sectionState(sections[group.position] ?? "").ok) {
          next[`sections.${group.position}`] = L("このグループは300文字以上、または英語で150 words以上で入力してください");
        }
      }
      if (summary.trim() !== "" && !summaryState.ok) {
        next.summary = L("まとめは200文字以上、または英語で100 words以上で入力してください");
      }
      if (Object.keys(next).length > 0) {
        setErrors(next);
        return;
      }
    }
    const missing = demoNoteMissing(file, demoNote);
    if (missing) {
      setErrors(missing);
      return;
    }
    if (!guard.allow([...groups.map((group) => sections[group.position] ?? ""), summary, ...(file ? [demoNote] : [])].join("\n"))) return;
    if (!(await confirmDialog({ title: L("送信しますか？"), body: "", confirmLabel: L("送信する"), cancelLabel: L("戻る") }))) return;
    if (!acquire()) return;
    setErrors({});
    try {
      let demo = "";
      if (file && uploaded.current?.file === file) {
        demo = uploaded.current.id;
      } else if (file) {
        const signed = await apiFetch<CloudinarySignature>(`/v1/uploads/coaching-video${eagerVideoQuery}`, { method: "POST", token });
        setUpload({ loaded: 0, total: file.size, percent: 0 });
        const payload = await uploadVideoToCloudinary(file, signed, token, setUpload);
        if (payload.public_id !== signed.public_id) throw new Error(L("アップロードに失敗しました"));
        demo = payload.public_id;
        uploaded.current = { file, id: demo };
      }
      const sent = await apiFetch<CoachReviewRequest>(`/v1/coaching/requests/${request.id}/response`, {
        method: "POST",
        token,
        body: JSON.stringify({ sections: groups.map((group) => ({ group_position: group.position, body: sections[group.position] ?? "" })), summary, demo_video_public_id: demo, ...(demo ? { demo_video_note: demoNote } : {}) }),
      });
      onSent(sent);
    } catch (err) {
      setErrors(fieldErrors(err, locale));
    } finally {
      setUpload(null);
      release();
    }
  }

  return (
    <form onSubmit={onSubmit} className="space-y-4" data-testid="premium-response-form">
      <h2 className="font-bold">{L("回答を書く")}</h2>
      <p className="text-xs text-slate-300">{t(locale, "coach.detail.contactNote")}</p>
      <p className="text-xs text-slate-300">{L("動画のグループごとに自由に書き、最後にまとめを書きます。根拠はグループ名で示してください（例：「スタートの動画2で…」）。")}</p>
      {minLengthApplies ? (
        <p className="text-xs text-slate-300">{L("各グループは300文字以上（英語は150 words以上）、まとめは200文字以上（英語は100 words以上）で書いてください。")}</p>
      ) : null}
      {guard.warning}
      {groups.map((group) => {
        const value = sections[group.position] ?? "";
        const over = value.length > maxPremiumSectionChars;
        const error = errors[`sections.${group.position}`];
        return (
          <label key={group.position} className="block space-y-1 text-sm">
            <span className="block break-words font-semibold">{group.title}</span>
            <Textarea rows={6} value={value} onChange={(e) => setSections((prev) => ({ ...prev, [group.position]: e.target.value }))} aria-invalid={Boolean(error) || over} />
            <span className="flex items-baseline justify-between text-xs">
              <span className="text-slate-300">{minLengthApplies ? remainingHint(sectionState(value)) : ""}</span>
              <span className={over ? "text-red-400" : "text-slate-300"}>{value.length}/{maxPremiumSectionChars}</span>
            </span>
            {error ? <span className="block text-sm text-red-400">{error}</span> : null}
          </label>
        );
      })}
      <label className="block space-y-1 text-sm">
        <span className="font-semibold">{L("まとめ")}</span>
        <Textarea rows={5} value={summary} onChange={(e) => setSummary(e.target.value)} aria-invalid={Boolean(errors.summary) || summary.length > maxPremiumSummaryChars} />
        <span className="flex items-baseline justify-between text-xs">
          <span className="text-slate-300">{minLengthApplies ? remainingHint(summaryState) : ""}</span>
          <span className={summary.length > maxPremiumSummaryChars ? "text-red-400" : "text-slate-300"}>{summary.length}/{maxPremiumSummaryChars}</span>
        </span>
        {errors.summary ? <span className="block text-sm text-red-400">{errors.summary}</span> : null}
      </label>
      <label className="block space-y-1 text-sm">
        <span className="font-semibold">{t(locale, "coach.detail.demoVideo", { seconds: maxReviewSeconds })}</span>
        <input
          className="block w-full text-sm text-slate-300 file:mr-3 file:rounded-full file:border-0 file:bg-white/15 file:px-3 file:py-2 file:text-sm file:font-semibold file:text-slate-100"
          type="file"
          accept="video/mp4,video/quicktime,video/webm"
          onChange={(e) => void onPickFile(e.target.files?.[0] ?? null)}
          disabled={pending}
        />
        {errors.demo_video_public_id ? <span className="block text-sm text-red-400">{errors.demo_video_public_id}</span> : null}
      </label>
      {file ? <DemoVideoNoteField value={demoNote} onChange={setDemoNote} error={errors.demo_video_note} /> : null}
      {upload && file ? <UploadProgress noun="動画" phase="upload" progress={upload} fileName={file.name} fileSize={file.size} /> : null}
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
    <details aria-label={L("児童安全に関する運営への連絡")} className="space-y-2 rounded-2xl border border-white/20 bg-white/5 p-4">
      <summary className="cursor-pointer text-sm font-semibold">{L("児童安全に関する運営への連絡")}</summary>
      <p className="text-xs leading-6 text-slate-200">
        {L("未成年への虐待・ネグレクト・性的被害の疑いを知った場合は、当局へ直接通報し、運営へは並行して知らせてください（運営の返信を待たないでください）。未成年が関わる性的内容は、閲覧を止め、ダウンロード・スクリーンショット・保存・転送をしないでください。")}
      </p>
      <a href={href} className="inline-block rounded-full border border-white/25 px-4 py-2 text-sm font-semibold text-slate-100 underline">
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
  // 直前に送った種類。完了バナーを画面上部に重ねて表示し、部品内のタイマーで3秒後に消す。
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
          <span>{coachEventLabels[request.event]} · {coachTierLabels[request.tier]}</span>
          {isPremium(request) ? <PremiumBadge /> : null}
        </h1>
        {request.status === "in_review" ? (
          <p className="text-sm text-slate-300">{t(locale, "coach.detail.due", { date: formatDateTime(request.due_at) })}</p>
        ) : null}
      </div>

      <section aria-label={L("依頼内容")} className="space-y-3 rounded-2xl border border-white/20 glass bg-white/5 p-4">
        <h2 className="text-sm font-semibold text-slate-300">{L("依頼内容")}</h2>
        {/* プレミアム（本体 #1053 補足）は、動画をグループごとにまとめ、各グループの意識・目的と、レース全体のグループの動画のタイム・風速・コンディションを併記する。 */}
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
            className="mx-auto w-full max-w-[260px] max-h-[300px] rounded-xl bg-black"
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
        <CoachWithdrawForm requestID={request.id} token={token} onWithdrawn={() => router.push("/coach/reviewing")} />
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
