"use client";
import { purchaseSourceHeaders } from "@/lib/purchase-source";
import { PurchaseLegalLinks } from "@/components/purchase-legal-links";
import { coachDisplayText } from "@/lib/coach-display";
import { VideoRetentionPurchaseNotice } from "@/components/video-retention";
import { TranslationConsent } from "@/components/translation-consent";
import { isTranslationConsentFieldError, translationConsentBody, translationConsentNeeded } from "@/lib/translation-consent";
import { useHeaderBackOverride } from "@/components/header-back-override";
import { ReferralInput, ReferralResult, checkReferralInput, useReferralCheck, referralWarningOf, type ReferralWarning } from "@/components/coaching-referral";
import { formatQuoteNotice, formatUSDisplayPrice } from "@/lib/base-price";
import { detectBrowserLocale, L } from "@/lib/i18n";
import { EligibilityCardNotice, UsLegalConsentCheckboxes, usConsentBody, useResidence, usOrderingClosed } from "@/components/us-legal-consent";
import { UsOrderingClosedNotice } from "@/components/us-ordering-notice";
import { UsTaxQuoteForm } from "@/components/us-tax-quote";
import { ReviewCouponChoices } from "@/components/review-coupon-choices";
import { usdCheckoutRequest, usQuoteDiscountKind, type UsConfirmedTaxQuote } from "@/lib/us-tax-quote";

import { useSolicitationGuard } from "@/components/contact-notice";
import { PageLoading } from "@/components/page-loading";
import { useAuth } from "@/components/auth-provider";
import { MinorPurchaseDeclaration } from "@/components/minor-purchase-declaration";
import { ForeignCoachConsent } from "@/components/foreign-coach-consent";
import { foreignCoachConsentBody, foreignConsentRequired } from "@/lib/foreign-coach-consent";
import { applicationBlockMessage, applicationBlockReason, coachUnavailableMessage, pickCoachUnavailableReason } from "@/lib/application-eligibility";
import { PurchaseConfirm } from "@/components/purchase-confirm";
import { useConfirm } from "@/components/confirm-dialog";
import { HealthInfoNotice } from "@/components/health-info-notice";
import { Textarea } from "@/components/ui/textarea";
import { Input } from "@/components/ui/input";
import { Button } from "@/components/ui/button";
import { UploadProgress } from "@/components/upload-progress";
import { CharCounter } from "@/components/text-length";
import { pasteCutCount } from "@/lib/text-length";
import { SelectedVideoPreview } from "@/components/selected-video-preview";
import { VideoUploadState, type VideoUploadStatus } from "@/components/video-upload-state";
import { VideoFileInput } from "@/components/video-file-input";
import { scrollToFirstProblem, type ProblemTarget } from "@/lib/form-scroll";
import { apiFetch, apiErrorText, ApiRequestError } from "@/lib/api";
import { loginPathFrom } from "@/lib/safe-next";
import { purchaseNoticeShown, useMinorDeclaration } from "@/lib/minor-purchase";
import { coachEventLabels } from "@/lib/coach-recruit";
import { eagerVideoQuery, needsVideoReadyWait, sendVideoToCloudinary, waitForVideoReady, type CloudinarySignature, type CloudinaryUploadProgress } from "@/lib/cloudinary-upload";
import { isSupportedVideoFile, maxReviewSeconds, reviewEvents, reviewPayMethodLabels, sameVideoFile, videoDuration, videoLimitProblemText, videoLimitProblems } from "@/lib/review";
import { couponCashPrice, couponCount, pricedCouponOptions, type CouponAccount } from "@/lib/coaching-coupons";
import { formatYen, formatDisplayPrice } from "@/lib/format";
import { maxPremiumVideoNoteChars, maxPremiumVideos, premiumVideoInputLimits } from "@/lib/premium";
import { premiumConfirmRows } from "@/lib/premium-confirm";
import type { CoachEvent, ReviewCoachOption, ReviewEstimate, ReviewRequest } from "@/lib/types";
import { looksLikeContact } from "@/lib/solicitation";
import { HealthWarning } from "./health-warning";
import { checkHealthText, type HealthDetection } from "@/lib/health-check";
import { inheritedSubjectDescription, maxSubjectDescriptionChars, subjectDescriptionError, subjectDescriptionErrorText, subjectDescriptionLabel, subjectDescriptionPlaceholder, subjectDescriptionSoloText } from "@/lib/subject-description";
import { useActionLock } from "@/lib/use-action-lock";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useRef, useState, type FormEvent } from "react";

// プレミアムの申込（本体 #1053、#2285 で動画単位）。/coaching/new?plan=premium&coach=… で開く（コーチ一覧のプレミアムタブから）。
// 動画1〜5本を送り、動画ごとに「この動画について見てほしいこと」（500文字まで、必須）と
// 「動画の中でどの選手か」（必須）を書く。テーマ／グループとまとめは新規申込みでは使わない。
// ほかの入力は任意：自己ベスト・目標タイムは申込全体に1回、動画ごとに「この時のタイム・風速」。
// 価格はコーチのプレミアム価格（API の有効価格）。支払いはカード（クーポン併用可）。
// 未成年の宣言・紹介ID・最終確認・カードの仮押さえはスタンダードと同じ流れ。

const chip = (on: boolean) =>
  `rounded-full border px-3 py-1.5 text-sm transition active:scale-[0.98] ${
    on ? "border-blue-400 bg-blue-500/30 text-white" : "border-white/25 bg-white/10 text-slate-200"
  }`;

type DraftVideo = {
  key: number;
  file: File;
  // 動画の中でどの選手か（必須・本体 #1175）。グループの種別を問わず動画1本ごと。
  subject_description: string;
  race_time: string;
  wind_speed: string;
  // 前の動画から引き継いだまま、まだ直していない欄。引き継いだことを欄の近くに出す（レース・練習ごとに違う値なので）。
  inherited_inputs: VideoTextKey[];
  upload_status: VideoUploadStatus;
  upload_progress: CloudinaryUploadProgress;
  public_id: string | null;
  upload_error: string | null;
};

type UploadTask = {
  key: number;
  file: File;
  status: VideoUploadStatus;
  publicId: string | null;
  controller: AbortController | null;
  queued: boolean;
  // 送信枠（署名取得から Cloudinary の応答まで）を持っているか。変換待ちの間は持たない（本体 #2030）。
  slotHeld: boolean;
  promise: Promise<string>;
  resolve: (publicId: string) => void;
  reject: (error: unknown) => void;
};

// 同時に送る動画の本数（本体 #2030）。変換待ちはこの枠を使わず、全本並行で待つ。
const maxConcurrentSends = 2;

// 動画1本と、その動画への記入欄の組（本体 #2285）。動画は組の中で選ぶ。
type DraftUnit = {
  key: number;
  note: string;
  video: DraftVideo | null;
};

type VideoTextKey = "race_time" | "wind_speed";

// 2本目以降の「この時のタイム」「風速」の初期値。「どの選手か」（inheritedSubjectDescription）と同じく、
// 追加の時点でフォーム内の並び順が最後の入力済みの値を1回だけ引き継ぐ。外した組の値は残っていないので引き継がない。
function inheritedVideoText(videosInOrder: readonly Pick<DraftVideo, VideoTextKey>[], key: VideoTextKey): string {
  for (let i = videosInOrder.length - 1; i >= 0; i--) {
    if (videosInOrder[i][key].trim()) return videosInOrder[i][key];
  }
  return "";
}

// 動画ごとに出す任意入力。「その時の体のコンディション」は本体 #1201 で入力をやめた（API・DB・既存表示は休眠で残す）。
function raceInputs(): { key: VideoTextKey; label: string; placeholder: string; multiline?: boolean }[] {
  return [
    // タイムは通常のキーボード（中・長距離の「1:58.30」の「:」を打てるように。差分監査 U-1）。値は自由文のまま。
    { key: "race_time", label: L("この時のタイム"), placeholder: L("例：11.02、2:01.45") },
    { key: "wind_speed", label: L("風速"), placeholder: L("例：-1.2、向かい風で強い") },
  ];
}

// 送る形：動画ごとの記入欄と任意入力だけを送る。空白だけ・未入力の任意入力は null。
function videoBody(unit: DraftUnit, publicID: string) {
  const video = unit.video!;
  const text = (v: string) => v.trim() || null;
  return {
    video_public_id: publicID,
    subject_description: video.subject_description.trim(),
    note: unit.note.trim(),
    race_time: text(video.race_time),
    wind_speed: text(video.wind_speed),
  };
}

export function PremiumRequestForm() {
  const { session, token, loading, profile } = useAuth();
  const router = useRouter();
  const tier = "coach";
  const [requestedCoach, setRequestedCoach] = useState<string | null>(null);
  const [events, setEvents] = useState<CoachEvent[]>([reviewEvents[0]]);
  const event = events[0];
  const [coach, setCoach] = useState<ReviewCoachOption | null>(null);
  const [coachChecked, setCoachChecked] = useState(false);
  // 指定コーチが候補に入らない理由（本体 #2090）。自己申込み・プレミアム未設定などを出し分ける。
  const [coachUnavailableReason, setCoachUnavailableReason] = useState<string | null>(null);
  const [estimate, setEstimate] = useState<ReviewEstimate | null>(null);
  // 本体 #1108：クーポンの残りは「どの利用者の分か」と組で持ち、表示中の利用者と一致するときだけ使う（#1011 の方式に揃える）。
  const userKey = token ? session?.user?.id ?? token : null;
  const [couponLoaded, setCouponLoaded] = useState<{ key: string | null; data: CouponAccount | null }>({ key: null, data: null });
  const [pb, setPb] = useState("");
  const [goalTime, setGoalTime] = useState("");
  const [units, setUnits] = useState<DraftUnit[]>([{ key: 0, note: "", video: null }]);
  const unitsRef = useRef<DraftUnit[]>(units);
  const uploadTasks = useRef(new Map<number, UploadTask>());
  const uploadQueue = useRef<number[]>([]);
  const activeSends = useRef(0);
  // 送信中（送信枠を持っている）動画の key。確認画面の進捗カードは、このうち画面上の並びが先の1本を出す。
  const [sendingKeys, setSendingKeys] = useState<number[]>([]);
  const disposed = useRef(false);
  const nextKey = useRef(1);
  const videos = units.flatMap((unit) => (unit.video ? [unit.video] : []));
  // 同じ動画が複数入っているもの（本体 #2089）。意図して同じ動画を複数回
  // 見てもらう使い方もあるため止めはしないが、無警告で通さず警告を出す。
  const duplicateVideoKeys = new Set(
    videos.filter((video) => videos.some((other) => other.key !== video.key && sameVideoFile(other.file, video.file))).map((video) => video.key),
  );
  const completedVideos = videos.filter((video) => video.upload_status === "complete").length;
  const sendingVideo = videos.find((video) => sendingKeys.includes(video.key));
  const [chosenMethod, setMethod] = useState<"card" | "coupon">("card");
  const [referralCode, setReferralCode] = useState("");
  const [referralWarning, setReferralWarning] = useState<ReferralWarning>(false);
  const [error, setError] = useState("");
  const [healthDetections, setHealthDetections] = useState<HealthDetection[]>([]);
  // 検証エラーは送信を試みた後、現在の入力から導出してその場に出す。直せば自動で消える（本体 #2285）。
  const [attempted, setAttempted] = useState(false);
  // 動画の制限（長さ・容量）や種別で弾いた理由。組ごとにファイル名付きで出す（本体 #2089）。
  const [unitVideoError, setUnitVideoError] = useState<{ unitKey: number; text: string } | null>(null);
  const confirmDialog = useConfirm();
  const formRef = useRef<HTMLFormElement>(null);
  const guard = useSolicitationGuard();
  const declaration = useMinorDeclaration(session?.user?.email);
  const declared = declaration.checked && !declaration.guardian.emailError;
  const [foreignConsent, setForeignConsent] = useState(false);
  // 翻訳同意（本体 #2023）はチェックしたコーチの id で持ち、コーチが変わったら未チェックに戻す。
  const [translationCheckedFor, setTranslationCheckedFor] = useState("");
  // サーバーが翻訳同意の欄エラーを返したら、画面側の言語判定によらず枠を出す。
  const [translationForcedFor, setTranslationForcedFor] = useState("");
  const translationRequired = !!coach && translationConsentNeeded(coach.locale, translationForcedFor === coach.id);
  const translationChecked = !!coach && translationCheckedFor === coach.id;
  const translationReady = !translationRequired || translationChecked;
  // 米国居住の申込では US 規約・プライバシーと CHDPP への同意を確認画面で取る。
  const residence = useResidence(token);
  const residenceCountry = residence.country;
  const [usTaxQuote, setUsTaxQuote] = useState<UsConfirmedTaxQuote | null>(null);
  const usdAttempt = useRef<{ key: string; id: string } | null>(null);
  const [usConsent, setUsConsent] = useState(false);
  const [usHealthConsent, setUsHealthConsent] = useState(false);
  const usConsentReady = residenceCountry !== "US" || (usConsent && usHealthConsent);
  const [confirming, setConfirming] = useState(false);
  useHeaderBackOverride("/coaching/new", confirming ? () => { setConfirming(false); setError(""); } : null);
  const [uploadPhase, setUploadPhase] = useState<"upload" | "saving">("upload");
  const { pending, acquire, release } = useActionLock();

  function updateUnits(updater: (prev: DraftUnit[]) => DraftUnit[]) {
    const next = updater(unitsRef.current);
    unitsRef.current = next;
    setUnits(next);
  }

  function updateVideoUpload(key: number, patch: Partial<Pick<DraftVideo, "upload_status" | "upload_progress" | "public_id" | "upload_error">>) {
    updateUnits((prev) => prev.map((unit) => (
      unit.video?.key === key ? { ...unit, video: { ...unit.video, ...patch } } : unit
    )));
  }

  function makeUploadTask(key: number, file: File): UploadTask {
    let resolve!: (publicId: string) => void;
    let reject!: (error: unknown) => void;
    const promise = new Promise<string>((res, rej) => { resolve = res; reject = rej; });
    void promise.catch(() => {});
    return { key, file, status: "idle", publicId: null, controller: null, queued: false, slotHeld: false, promise, resolve, reject };
  }

  function enqueueUpload(key: number, file: File) {
    const task = makeUploadTask(key, file);
    task.queued = true;
    uploadTasks.current.set(key, task);
    uploadQueue.current.push(key);
    pumpUploadQueue();
  }

  function retryUpload(key: number) {
    const current = uploadTasks.current.get(key);
    if (!current || current.status === "uploading" || current.status === "processing" || current.queued) return;
    const task = makeUploadTask(key, current.file);
    task.queued = true;
    uploadTasks.current.set(key, task);
    uploadQueue.current.push(key);
    updateVideoUpload(key, {
      upload_status: "idle",
      upload_progress: { loaded: 0, total: task.file.size, percent: 0 },
      public_id: null,
      upload_error: null,
    });
    setError("");
    pumpUploadQueue();
  }

  function cancelUpload(key: number) {
    const task = uploadTasks.current.get(key);
    if (!task) return;
    task.controller?.abort();
    task.reject(new DOMException("Aborted", "AbortError"));
    uploadTasks.current.delete(key);
    // 送信中の動画を外したら、応答を待たずに枠を空けて次の動画を始める。
    releaseSendSlot(task);
  }

  function releaseSendSlot(task: UploadTask) {
    if (!task.slotHeld) return;
    task.slotHeld = false;
    activeSends.current = Math.max(0, activeSends.current - 1);
    if (disposed.current) return;
    setSendingKeys((prev) => prev.filter((key) => key !== task.key));
    pumpUploadQueue();
  }

  // 送信枠が空いている間、待ち行列の先頭から動画を始める（同時送信は最大 maxConcurrentSends 本）。
  function pumpUploadQueue() {
    while (!disposed.current && activeSends.current < maxConcurrentSends && uploadQueue.current.length > 0) {
      const key = uploadQueue.current.shift()!;
      const task = uploadTasks.current.get(key);
      if (!task || task.status !== "idle") continue;
      startUpload(task);
    }
  }

  // 1本分：署名取得 → Cloudinary へ送信（ここまで送信枠を使う）→ 応答の public_id を確かめて枠を空ける → 変換待ち。
  function startUpload(task: UploadTask) {
    const key = task.key;
    task.queued = false;
    const controller = new AbortController();
    task.controller = controller;
    task.status = "uploading";
    task.slotHeld = true;
    activeSends.current += 1;
    setSendingKeys((prev) => [...prev, key]);
    const initialProgress = { loaded: 0, total: task.file.size, percent: 0 };
    updateVideoUpload(key, { upload_status: "uploading", upload_progress: initialProgress, upload_error: null });
    const current = () => !disposed.current && !controller.signal.aborted && uploadTasks.current.get(key) === task;
    void (async () => {
      try {
        const signed = await apiFetch<CloudinarySignature>(`/v1/uploads/coaching-video${eagerVideoQuery}`, {
          method: "POST", token, signal: controller.signal,
        });
        if (controller.signal.aborted) throw new DOMException("Aborted", "AbortError");
        const payload = await sendVideoToCloudinary(task.file, signed, (progress) => {
          if (!current()) return;
          const status = progress.total > 0 && progress.loaded >= progress.total ? "processing" : "uploading";
          task.status = status;
          updateVideoUpload(key, { upload_status: status, upload_progress: progress });
        }, controller.signal);
        if (controller.signal.aborted) throw new DOMException("Aborted", "AbortError");
        if (payload.public_id !== signed.public_id) throw new Error(L("アップロードに失敗しました"));
        // 送信は終わった。変換待ちは枠を使わないので、ここで次の動画を始める。
        releaseSendSlot(task);
        if (needsVideoReadyWait(signed)) {
          if (current()) {
            task.status = "processing";
            updateVideoUpload(key, { upload_status: "processing" });
          }
          await waitForVideoReady(payload.public_id, token, controller.signal);
          if (controller.signal.aborted) throw new DOMException("Aborted", "AbortError");
        }
        if (disposed.current || uploadTasks.current.get(key) !== task) return;
        task.status = "complete";
        task.publicId = payload.public_id;
        updateVideoUpload(key, {
          upload_status: "complete",
          upload_progress: { loaded: task.file.size, total: task.file.size, percent: 100 },
          public_id: payload.public_id,
          upload_error: null,
        });
        task.resolve(payload.public_id);
      } catch (err) {
        if (current()) {
          task.status = "failed";
          updateVideoUpload(key, {
            upload_status: "failed",
            upload_error: apiErrorText(err, err instanceof Error ? err.message : L("アップロードに失敗しました")),
          });
        }
        task.reject(err);
      } finally {
        releaseSendSlot(task);
        if (task.controller === controller) task.controller = null;
      }
    })();
  }

  async function ensureUploaded(key: number): Promise<string> {
    const task = uploadTasks.current.get(key);
    if (!task) throw new Error(L("アップロードに失敗しました"));
    if (task.status === "complete" && task.publicId) return task.publicId;
    if (task.status === "uploading" || task.status === "processing" || task.queued) return task.promise;
    retryUpload(key);
    return uploadTasks.current.get(key)!.promise;
  }

  const couponAccount = userKey && couponLoaded.key === userKey ? couponLoaded.data : null;
  const displayBilledPrice = coach?.prices ? formatYen : formatDisplayPrice;
  const priceYen = coach?.premium_price_yen ?? 0;
  const isUS = residenceCountry === "US";
  const displayQuote = coach?.prices?.premium?.[isUS ? "US" : "JP"];
  const rateNotice = formatQuoteNotice(displayQuote);
  const usPricePreview = isUS ? formatUSDisplayPrice(displayQuote) : null;
  const couponsLeft = couponCount(couponAccount);
  const couponsUsable = isUS || couponsLeft >= 1;
  const [couponID, setCouponID] = useState<string | null>(null);
  const couponOptions = pricedCouponOptions(couponAccount?.coupons, priceYen);
  const selectedCoupon = couponOptions.find((option) => option.usable && option.coupon.id === couponID)
    ?? couponOptions.find((option) => option.usable);
  const couponBlocked = !isUS && !!coach && !selectedCoupon;
  const method = chosenMethod === "coupon" && couponBlocked ? "card" : chosenMethod;
  // 割引は、入力した紹介コードが使えると確かめられてから見せる（本番点検 12/22：無効なコードでも −20% が出ていた）。
  const referralStatus = useReferralCheck(referralCode, token, !isUS && !!estimate?.payments && method === "card");
  const referralDiscountYen = !isUS && method !== "coupon" && referralStatus === "ok" ? Math.floor(priceYen * 20 / 100) : 0;
  const couponYen = !isUS && method === "coupon" ? selectedCoupon?.discount ?? 0 : referralDiscountYen;
  const cashPrice = couponCashPrice(priceYen, couponYen);
  const cashPayment = !!estimate?.payments && (isUS || cashPrice > 0);
  // 米国購入は請求先住所で税額・総額が確定するまで確定できない（US配線 A07）。
  const usTaxReady = !isUS || (estimate?.payments && usTaxQuote !== null);
  const usAmounts = isUS && displayQuote?.available && displayQuote.currency === "USD"
    ? {
        priceCents: usTaxQuote?.price_cents ?? displayQuote.amount_minor,
        couponCents: usTaxQuote?.coupon_cents,
        taxCents: usTaxQuote?.tax_cents,
        totalCents: usTaxQuote?.total_cents,
      }
    : undefined;
  // 未成年×海外コーチ・13歳未満は申込み自体ができない（本体 #2090）。
  // 保護者許可チェックを出す前に理由を表示し、確定後の差し戻しにしない。
  const blockReason = applicationBlockReason(profile, coach?.country_code);
  const needsDeclaration = !isUS && cashPayment && purchaseNoticeShown(profile) && !blockReason;
  const referralEligible = cashPayment && method === "card";

  useEffect(() => {
    if (!loading && !session) router.replace(loginPathFrom(window.location));
  }, [loading, session, router]);

  useEffect(() => {
    const tasks = uploadTasks.current;
    const queue = uploadQueue.current;
    disposed.current = false;
    return () => {
      disposed.current = true;
      for (const task of tasks.values()) {
        task.controller?.abort();
        task.reject(new DOMException("Aborted", "AbortError"));
        task.slotHeld = false;
      }
      tasks.clear();
      queue.length = 0;
      activeSends.current = 0;
    };
  }, []);

  useEffect(() => {
    // 静的書き出しのため、URL のクエリは表示後にしか読めない。
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setRequestedCoach(new URLSearchParams(window.location.search).get("coach")?.trim() || "");
  }, []);

  // 指定のコーチがプレミアムを受け付けている種目を探す。担当種目の並びで最初に見つかった種目を初期値にする。
  useEffect(() => {
    if (!token || requestedCoach === null) return;
    if (!requestedCoach) {
      // eslint-disable-next-line react-hooks/set-state-in-effect
      setCoachChecked(true);
      return;
    }
    let cancelled = false;
    void (async () => {
      const lists = await Promise.all(reviewEvents.map(async (reviewEvent) => {
        try {
          const data = await apiFetch<{ coaches: ReviewCoachOption[]; coach_unavailable_reason?: string }>(`/v1/coaching/nominees?event=${encodeURIComponent(reviewEvent)}&plan=premium&coach=${encodeURIComponent(requestedCoach)}`, { token });
          return { event: reviewEvent, coach: data.coaches.find((c) => c.id === requestedCoach) ?? null, reason: data.coach_unavailable_reason ?? null };
        } catch {
          return { event: reviewEvent, coach: null, reason: null };
        }
      }));
      if (cancelled) return;
      const accepting = lists.filter((item) => item.coach);
      const preferred = accepting.find((item) => item.coach?.events[0] === item.event) ?? accepting[0];
      if (preferred) {
        setEvents([preferred.event]);
        setCoach(preferred.coach);
      } else {
        setCoachUnavailableReason(pickCoachUnavailableReason(lists.map((item) => item.reason)));
      }
      setCoachChecked(true);
    })();
    return () => { cancelled = true; };
  }, [token, requestedCoach]);

  // 種目は1つだけ選ぶ（本体 #2271）。別の種目を押したら選択が移り、選択中を押しても外れない。
  // その種目の候補にコーチがいなくても画面ごと「受け付けていません」に置き換えない（本体 #1876）。
  async function pickEvent(next: CoachEvent) {
    if (!requestedCoach || events[0] === next) return;
    setEvents([next]);
    try {
      const data = await apiFetch<{ coaches: ReviewCoachOption[] }>(`/v1/coaching/nominees?event=${encodeURIComponent(next)}&plan=premium&coach=${encodeURIComponent(requestedCoach)}`, { token });
      const found = data.coaches.find((c) => c.id === requestedCoach);
      if (found) setCoach(found);
    } catch {
      // 取得できなくても入力画面は維持する。
    }
  }

  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    apiFetch<ReviewEstimate>(`/v1/coaching/estimate?tier=${tier}&event=${encodeURIComponent(event)}`, { token })
      .then((d) => { if (!cancelled) setEstimate(d); })
      .catch(() => { if (!cancelled) setEstimate(null); });
    return () => { cancelled = true; };
  }, [token, event]);

  useEffect(() => {
    if (!token || !userKey) return;
    let alive = true;
    const load = () => {
      apiFetch<CouponAccount>("/v1/me/coaching/coupons", { token })
        .then((data) => { if (alive) setCouponLoaded({ key: userKey, data }); })
        .catch(() => { if (alive) setCouponLoaded({ key: userKey, data: null }); });
    };
    const refresh = () => { if (document.visibilityState === "visible") load(); };
    // 履歴キャッシュ（bfcache）から戻ったときも取り直す（本体 #1011 と同じ契機）。
    const restored = (event: PageTransitionEvent) => { if (event.persisted) load(); };
    load();
    document.addEventListener("visibilitychange", refresh);
    window.addEventListener("focus", refresh);
    window.addEventListener("pageshow", restored);
    return () => {
      alive = false;
      document.removeEventListener("visibilitychange", refresh);
      window.removeEventListener("focus", refresh);
      window.removeEventListener("pageshow", restored);
    };
  }, [token, userKey]);

  function addUnit() {
    setError("");
    const key = nextKey.current++;
    updateUnits((prev) => (prev.length >= maxPremiumVideos ? prev : [...prev, { key, note: "", video: null }]));
  }

  function updateUnit(key: number, patch: Partial<DraftUnit>) {
    updateUnits((prev) => prev.map((u) => (u.key === key ? { ...u, ...patch } : u)));
  }

  function updateVideo(unitKey: number, patch: Partial<DraftVideo>) {
    updateUnits((prev) => prev.map((u) => (u.key === unitKey && u.video ? { ...u, video: { ...u.video, ...patch } } : u)));
  }

  // タイム・風速を直したら、その欄は引き継ぎの表示をやめる（直した値は次に追加する動画へ引き継がれる）。
  function editRaceInput(unitKey: number, key: VideoTextKey, value: string) {
    updateUnits((prev) => prev.map((u) => (u.key === unitKey && u.video
      ? { ...u, video: { ...u.video, [key]: value, inherited_inputs: u.video.inherited_inputs.filter((k) => k !== key) } }
      : u)));
  }

  // 削除は確認してから（本体 #2285）。動画だけ外すときは記入欄を残す。
  async function removeVideo(unitKey: number) {
    const unit = unitsRef.current.find((item) => item.key === unitKey);
    if (!unit?.video) return;
    if (!(await confirmDialog({ title: L("この動画を外しますか？"), confirmLabel: L("外す"), cancelLabel: L("戻る") }))) return;
    cancelUpload(unit.video.key);
    updateUnits((prev) => prev.map((item) => (item.key === unitKey ? { ...item, video: null } : item)));
  }

  async function removeUnit(unitKey: number) {
    const unit = unitsRef.current.find((item) => item.key === unitKey);
    if (!unit) return;
    const hasContent = !!unit.video || unit.note.trim() !== "";
    if (hasContent && !(await confirmDialog({ title: L("この動画と記入を外しますか？"), confirmLabel: L("外す"), cancelLabel: L("戻る") }))) return;
    if (unit.video) cancelUpload(unit.video.key);
    const removedIndex = unitsRef.current.indexOf(unit);
    setHealthDetections(list => list.flatMap(d => {
      const match = /^videos\.(\d+)\.(.+)$/.exec(d.field);
      if (!match || Number(match[1]) < removedIndex) return [d];
      return Number(match[1]) === removedIndex ? [] : [{ ...d, field: `videos.${Number(match[1])-1}.${match[2]}` }];
    }));
    updateUnits((prev) => {
      const next = prev.filter((item) => item.key !== unitKey);
      // 最後の1組を外したら、空の組を1つ残す。
      return next.length > 0 ? next : [{ key: nextKey.current++, note: "", video: null }];
    });
  }

  async function addVideo(unitKey: number, picked: File | null) {
    setError("");
    if (!picked) return;
    // 種別（MIME）が動画でないファイルは、容量・長さを見る前に知らせる（本体 #1109）。
    // 理由はその組の中にファイル名付きで出し、無言で消えたように見せない（本体 #2089）。
    if (picked.type && !picked.type.startsWith("video/")) {
      setUnitVideoError({ unitKey, text: `${picked.name}${L("：")}${L("動画ファイルを選んでください")}` });
      return;
    }
    // mp4・mov・webm 以外は、アップロード後に弾かれる前に理由を出す（本体 #2280）。
    if (!isSupportedVideoFile(picked)) {
      setUnitVideoError({ unitKey, text: `${picked.name}${L("：")}${L("mp4・mov・webmの動画を選んでください")}` });
      return;
    }
    // 長さと容量の両方を見て、どちらに引っかかったか分かる文言を出す（本体 #2089）。
    const problems = videoLimitProblems(picked, await videoDuration(picked));
    if (problems.length > 0) {
      setUnitVideoError({ unitKey, text: `${picked.name}${L("：")}${videoLimitProblemText(problems)}` });
      return;
    }
    // 他の組の拒否理由は消さない（本体 #2280）。
    setUnitVideoError((prev) => (prev?.unitKey === unitKey ? null : prev));
    const current = unitsRef.current.find((unit) => unit.key === unitKey);
    if (!current || current.video) return;
    const key = nextKey.current++;
    // 2本目以降は、フォーム内で並び順が最後の入力済みの値を初期値にする（本体 #1175 補足1）。
    const existingVideos = unitsRef.current.flatMap((unit) => (unit.video ? [unit.video] : []));
    const inherited = inheritedSubjectDescription(existingVideos);
    const raceTime = inheritedVideoText(existingVideos, "race_time");
    const windSpeed = inheritedVideoText(existingVideos, "wind_speed");
    const inheritedInputs: VideoTextKey[] = [...(raceTime ? ["race_time" as const] : []), ...(windSpeed ? ["wind_speed" as const] : [])];
    updateUnits((prev) => prev.map((unit) => (unit.key === unitKey && !unit.video ? {
      ...unit,
      video: {
        key, file: picked, subject_description: inherited, race_time: raceTime, wind_speed: windSpeed, inherited_inputs: inheritedInputs,
        upload_status: "idle",
        upload_progress: { loaded: 0, total: picked.size, percent: 0 },
        public_id: null,
        upload_error: null,
      },
    } : unit)));
    enqueueUpload(key, picked);
  }

  function texts(): { field: string; value: string }[] {
    const list = [{ field: "pb", value: pb }, { field: "goal_time", value: goalTime }];
    for (const unit of units) {
      list.push({ field: `${unit.key}.note`, value: unit.note });
      if (!unit.video) continue;
      list.push({ field: `${unit.key}.subject_description`, value: unit.video.subject_description });
      for (const input of raceInputs()) list.push({ field: `${unit.key}.${input.key}`, value: unit.video[input.key] });
    }
    return list;
  }

  // 現在の入力から導出する検証エラー（本体 #2285）。送信を試みた後だけ表示し、直せば消える。
  // 一覧の各項目から該当欄へジャンプでき、送信時は最初のエラーへスクロールする。
  type FormProblem = { id: string; label: string; selector: string };
  function formProblems(): FormProblem[] {
    const problems: FormProblem[] = [];
    units.forEach((unit, index) => {
      const n = index + 1;
      if (!unit.video) {
        problems.push({ id: `video-${unit.key}`, label: L("動画{n}：動画を追加してください", { n }), selector: `[data-unit-key="${unit.key}"] input[type="file"]` });
      } else {
        const subject = subjectDescriptionError(unit.video.subject_description);
        if (subject) {
          problems.push({ id: `subject-${unit.key}`, label: L("動画{n}：{message}", { n, message: subjectDescriptionErrorText(subject) }), selector: `[data-subject-key="${unit.video.key}"]` });
        }
      }
      if (!/[\p{L}\p{N}]/u.test(unit.note)) {
        problems.push({ id: `note-${unit.key}`, label: L("動画{n}：この動画について見てほしいことを入力してください", { n }), selector: `[data-note-key="${unit.key}"]` });
      } else if ([...unit.note].length > maxPremiumVideoNoteChars) {
        problems.push({ id: `note-over-${unit.key}`, label: L("動画{n}：{max}文字以内で入力してください", { n, max: maxPremiumVideoNoteChars }), selector: `[data-note-key="${unit.key}"]` });
      }
    });
    for (const contact of texts().filter((t) => looksLikeContact(t.value))) {
      problems.push({ id: `contact-${contact.field}`, label: L("外部の連絡先（URL・メール・SNS IDなど）は送れません。"), selector: `[data-contact-field="${contact.field}"]` });
    }
    return problems;
  }
  const problemsNow = attempted ? formProblems() : [];
  const problemIDs = new Set(problemsNow.map((problem) => problem.id));
  const contactFields = new Set(attempted ? texts().filter((t) => looksLikeContact(t.value)).map((t) => t.field) : []);

  function jumpToProblem(problem: FormProblem) {
    scrollToFirstProblem([{ scroll: formRef.current?.querySelector(problem.selector), focus: formRef.current?.querySelector(problem.selector) }]);
  }

  function validate(): boolean {
    if (!estimate) { setError(L("料金と受付状況を確認してから送信してください。")); return false; }
    if (!coach) { setError(coachUnavailableMessage(coachUnavailableReason, "premium")); return false; }
    if (blockReason) { setError(applicationBlockMessage(blockReason)); return false; }
    if (!guard.allow(texts().map((t) => t.value).join("\n"))) {
      scrollToFirstProblem([formRef.current?.querySelector('[data-problem="guard"]')]);
      return false;
    }
    if (formProblems().length > 0) { setAttempted(true); return false; }
    if (method === "coupon" && !couponsUsable) {
      setError(L("使えるクーポンがありません。別のお支払い方法を選んでください。"));
      scrollToFirstProblem([formRef.current?.querySelector('[data-problem="payment"]')]);
      return false;
    }
    if (needsDeclaration && !declared) { setError(L("購入前の注意事項を確認して、チェックを入れてください。")); return false; }
    if (foreignConsentRequired(residenceCountry, coach.country_code) && !foreignConsent) { setError(L("海外のコーチへデータを渡すことへの同意が必要です。説明を確認して、チェックを入れてください。")); return false; }
    if (!translationReady) { setError(L("言語が異なるコーチへのお申し込みには、翻訳への同意が必要です。説明を確認して、チェックを入れてください")); return false; }
    setError("");
    return true;
  }

  // 記入漏れが複数あるときは全部にエラーを出し、一覧を出して最初の箇所へスクロールする（本体 #2285）。
  function onSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const form = e.currentTarget;
    const area = (name: string) => form.querySelector(`[data-problem="${name}"]`);
    const consentTarget = (name: string): ProblemTarget => {
      const wrapper = area(name);
      return { scroll: wrapper, focus: wrapper?.querySelector('input[type="checkbox"]') };
    };
    setAttempted(true);
    const problems: ProblemTarget[] = formProblems().map((problem) => ({
      scroll: form.querySelector(problem.selector),
      focus: form.querySelector(problem.selector),
    }));
    if (!estimate) problems.push({ scroll: area("estimate"), message: L("料金と受付状況を確認してから送信してください。") });
    if (coach && foreignConsentRequired(residenceCountry, coach.country_code) && !foreignConsent) {
      problems.push({ ...consentTarget("foreign-consent"), message: L("海外のコーチへデータを渡すことへの同意が必要です。説明を確認して、チェックを入れてください。") });
    }
    if (needsDeclaration && !declared) {
      problems.push({ ...consentTarget("minor-declaration"), message: L("購入前の注意事項を確認して、チェックを入れてください。") });
    }
    if (!translationReady) {
      problems.push({ ...consentTarget("translation-consent"), message: L("言語が異なるコーチへのお申し込みには、翻訳への同意が必要です。説明を確認して、チェックを入れてください") });
    }
    if (problems.length > 0) {
      const first = scrollToFirstProblem(problems);
      setError(first?.message ?? "");
      return;
    }
    if (!validate()) return;
    void (async () => {
      try {
        const fields = [{ field: "pb", text: pb }, { field: "goal_time", text: goalTime }];
        units.forEach((unit, i) => {
          fields.push({ field: `videos.${i}.note`, text: unit.note });
          if (!unit.video) return;
          fields.push(
            { field: `videos.${i}.subject_description`, text: unit.video.subject_description },
            { field: `videos.${i}.race_time`, text: unit.video.race_time },
            { field: `videos.${i}.wind_speed`, text: unit.video.wind_speed },
          );
        });
        const detections = await checkHealthText(token, fields);
        setHealthDetections(detections);
        if (detections.length > 0) {
          setError("");
          requestAnimationFrame(() => scrollToFirstProblem([formRef.current?.querySelector("[data-health-field]")]));
          return;
        }
      } catch { /* 事前チェック失敗時はサーバー側の検知に任せる */ }
      setConfirming(true);
    })();
  }

  async function send() {
    if (!usConsentReady) {
      setError(L("米国向けの利用規約・プライバシーポリシーと、消費者健康データプライバシーポリシーへの同意が必要です。説明を確認して、チェックを入れてください。"));
      return;
    }
    if (!usTaxReady) {
      setError(L("請求先住所を入力して、税額と総額を確認してください。"));
      return;
    }
    if (!coach || !validate() || !acquire()) return;
    setError("");
    try {
      const referralCheck = referralEligible ? await checkReferralInput(referralCode, token) : "ok";
      if (referralCheck !== "ok") {
        setReferralCode("");
        setReferralWarning(referralCheck);
        release();
        return;
      }
      // 完了済みは使い、実行中は待ち、失敗した動画だけを再試行する。全本を並行で待ち（本体 #2030）、
      // POST は完了順ではなく Draft の並び順で組み立てる。1本でも失敗したら POST は送らない（他の動画は止めない）。
      const draftUnits = unitsRef.current;
      setUploadPhase("upload");
      const uploaded = await Promise.all(draftUnits.map(async (unit) =>
        videoBody(unit, await ensureUploaded(unit.video!.key))));
      setUploadPhase("saving");
      const body = {
          plan: "premium", tier, event, events, pb: pb.trim() || null, goal_time: goalTime.trim() || null, videos: uploaded,
          method: "card", use_coupon: method === "coupon",
          coupon_id: !isUS && method === "coupon" ? selectedCoupon?.coupon.id ?? undefined : undefined,
          referral_code: referralEligible ? referralCode : undefined,
          referral_discount: referralEligible && !!referralCode.trim(), requested_coach_id: coach.id, ...declaration.reviewBody(needsDeclaration), ...foreignCoachConsentBody(foreignConsentRequired(residenceCountry, coach.country_code), foreignConsent), ...translationConsentBody(translationRequired, translationChecked), ...usConsentBody(residenceCountry, usConsent, usHealthConsent, detectBrowserLocale()),
        };
      let usdCheckout;
      if (isUS) {
        if (!usTaxQuote) throw new Error(L("請求先住所を入力して、税額と総額を確認してください。"));
        const quote = usdCheckoutRequest(usTaxQuote);
        const key = JSON.stringify({ body, quote });
        if (usdAttempt.current?.key !== key) usdAttempt.current = { key, id: crypto.randomUUID() };
        usdCheckout = { ...quote, attempt_id: usdAttempt.current.id };
      }
      const created = await apiFetch<ReviewRequest>("/v1/coaching/requests", {
        method: "POST",
        token,
        headers: purchaseSourceHeaders(),
        body: JSON.stringify({ ...body, usd_checkout: usdCheckout }),
      });
      if (created.checkout_url) {
        window.location.assign(created.checkout_url);
        return;
      }
      router.push(`/coaching/requests/${created.id}`);
    } catch (err) {
      if (err instanceof ApiRequestError && err.detections?.length) {
        setHealthDetections(err.detections);
        setConfirming(false);
        requestAnimationFrame(() => scrollToFirstProblem([formRef.current?.querySelector("[data-health-field]")]));
      }
      setError(apiErrorText(err, err instanceof Error ? err.message : L("送信に失敗しました")));
      if (isTranslationConsentFieldError(err) && coach) setTranslationForcedFor(coach.id);
      if (err instanceof ApiRequestError && err.code === "coupon_unavailable") {
        try { setCouponLoaded({ key: userKey, data: await apiFetch<CouponAccount>("/v1/me/coaching/coupons", { token }) }); } catch { /* 元のエラーを表示する。 */ }
      }
      setConfirming(false);
      release();
    }
  }

  if (loading || !session || !coachChecked) return <PageLoading screen label={L("読み込み中...")} />;

  const heading = (
    <div className="space-y-2">
      {coach ? <p className="text-sm font-semibold text-slate-100">{L("担当：{name}", { name: coachDisplayText(coach.name, coach.name_en) ?? L("名前なし") })}</p> : null}
      <p className="inline-flex rounded-full border border-blue-400/40 bg-blue-500/15 px-2.5 py-0.5 text-xs font-semibold text-blue-300">{L("プレミアム")}</p>
      <h1 className="text-2xl font-bold">{L("プレミアムを申し込む")}</h1>
    </div>
  );

  // 13歳未満・未成年×海外コーチは、入力や保護者許可チェックの前に理由を出す（本体 #2090）。
  if (blockReason) {
    return (
      <div className="mx-auto max-w-md space-y-4">
        {heading}
        <p role="note" className="text-sm text-amber-200">{applicationBlockMessage(blockReason)}</p>
        <Link href="/coaching" className="text-sm text-blue-300 underline">{L("コーチ紹介ページを見る")}</Link>
      </div>
    );
  }

  if (!coach) {
    return (
      <div className="mx-auto max-w-md space-y-4">
        {heading}
        <p role="note" className="text-sm text-amber-200">{coachUnavailableMessage(coachUnavailableReason, "premium")}</p>
        <Link href="/coaching" className="text-sm text-blue-300 underline">{L("コーチ紹介ページを見る")}</Link>
      </div>
    );
  }

  if (confirming) {
    return (
      <div className="mx-auto max-w-md space-y-3">
        {heading}
        <PurchaseConfirm
          rows={premiumConfirmRows({ priceCurrency: coach?.prices ? "JPY" : undefined,
            priceYen, couponYen, discountKind: isUS ? usQuoteDiscountKind(usTaxQuote) : referralDiscountYen > 0 ? "referral" : "coupon", eventLabel: events.map((value) => coachEventLabels[value]).join(L("、")), coachName: coachDisplayText(coach.name, coach.name_en) ?? undefined, pb, goalTime,
            videos: units.map((u) => ({ note: u.note, subject: u.video?.subject_description, fileName: u.video?.file.name, raceTime: u.video?.race_time, windSpeed: u.video?.wind_speed })),
            usAmounts,
          })}
          confirmLabel={method === "coupon" && !cashPayment ? L("確定してクーポンで送る") : L("確定してお支払いへ")}
          onConfirm={() => void send()}
          confirmDisabled={!usConsentReady || !usTaxReady}
          onBack={() => { setConfirming(false); setError(""); }}
          pending={pending}
          pendingLabel={uploadPhase === "upload"
            ? L("動画を読み込んでいます（{done}/{total}本完了）", { done: completedVideos, total: videos.length })
            : cashPayment ? L("お支払い画面へ移動しています") : undefined}
          topContent={(
            <div className="space-y-3">
              {units.map((unit, unitIndex) => unit.video ? (
                <div key={unit.key} className="space-y-2">
                  <p className="text-xs font-semibold text-slate-300">{L("動画{n}", { n: unitIndex + 1 })}</p>
                  <SelectedVideoPreview file={unit.video.file} />
                </div>
              ) : null)}
              {duplicateVideoKeys.size > 0 ? (
                <p role="alert" className="text-sm text-amber-200">{L("同じ動画が複数入っています。意図したものでなければ、どちらかを外してください")}</p>
              ) : null}
            </div>
          )}
        >

          {referralEligible && <ReferralResult warning={referralWarning || referralWarningOf(referralStatus)} checking={referralStatus === "checking"} applied={referralStatus === "ok"} />}
            <EligibilityCardNotice country={residenceCountry} cashPayment={cashPayment} />
          {residenceCountry === "US" ? (
            <UsTaxQuoteForm
              token={token}
              plan="premium"
              coachID={coach.id}
              useCoupon={method === "coupon"}
              referralCode={method === "coupon" ? "" : referralCode}
              initialState={residence.state}
              disabled={pending}
              onQuoteChange={setUsTaxQuote}
            />
          ) : null}
          {residenceCountry === "US" ? (
            <UsLegalConsentCheckboxes
              termsPrivacyChecked={usConsent}
              healthChecked={usHealthConsent}
              onTermsPrivacyChange={setUsConsent}
              onHealthChange={setUsHealthConsent}
              disabled={pending}
            />
          ) : null}
          {/* 米国居住は上の同意欄に米国向け文書のリンクがある。それ以外は規約・プライバシー・特商法を並べる（本番点検 12/22）。 */}
          {residenceCountry !== "US" ? <PurchaseLegalLinks residenceCountry={residenceCountry} /> : null}
        <VideoRetentionPurchaseNotice />
          </PurchaseConfirm>
        {pending && uploadPhase === "upload" && sendingVideo ? <UploadProgress noun="動画" phase={uploadPhase} progress={sendingVideo.upload_progress} fileName={sendingVideo.file.name} fileSize={sendingVideo.file.size} uploadingWording="loading" /> : null}
        {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
      </div>
    );
  }

  const contactError = <span role="alert" className="block text-sm text-red-400">{L("外部の連絡先（URL・メール・SNS IDなど）は送れません。")}</span>;

  return (
    <div data-application="" className="mx-auto max-w-md space-y-6">
      {heading}
      <form onChangeCapture={e => {
          const el = e.target;
          if (!(el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement)) return;
          const field = el.dataset.healthKey ?? el.name;
          if (field) setHealthDetections(old => old.filter(d => d.field !== field));
        }} ref={formRef} noValidate onSubmit={onSubmit} className="space-y-5" data-testid="premium-form">
        {/* #2155: 最終段で止まる理由は、入力を始める前に知らせる（購入スイッチが閉じている告知は従来どおり送信欄だけ）。 */}
        {usOrderingClosed(residence) && residence.purchaseReason !== "us_purchase_disabled" ? <UsOrderingClosedNotice reason={residence.purchaseReason} availableAt={residence.purchaseAvailableAt} /> : null}
        <fieldset disabled={pending} className="space-y-2">
          <legend className="text-sm font-semibold">{L("種目")}</legend>
          <div className="flex flex-wrap gap-2">
            {reviewEvents.map((value) => (
              <button key={value} type="button" aria-pressed={events.includes(value)} onClick={() => void pickEvent(value)} className={chip(events.includes(value))}>
                {coachEventLabels[value]}
              </button>
            ))}
          </div>
        </fieldset>

        <section aria-label={L("動画")} className="space-y-3 text-sm">
          <div className="space-y-1">
            <h2 className="font-semibold">{L("動画（{n}/{max}本・1本{seconds}秒まで）", { n: videos.length, max: maxPremiumVideos, seconds: maxReviewSeconds })}</h2>
            <p className="text-xs text-slate-300">{L("動画ごとに、見てほしいことを書いてください。コーチは動画ごとに回答します。")}</p>
            <HealthInfoNotice />
          </div>
          {problemsNow.length > 0 ? (
            <div role="alert" data-testid="premium-problems" className="space-y-1 rounded-xl border border-red-400/40 bg-red-500/10 p-3">
              <p className="font-semibold text-red-300">{L("入力を確認してください")}</p>
              <ul className="space-y-1">
                {problemsNow.map((problem) => (
                  <li key={problem.id}>
                    <button type="button" className="text-left text-sm text-red-200 underline" onClick={() => jumpToProblem(problem)}>{problem.label}</button>
                  </li>
                ))}
              </ul>
            </div>
          ) : null}
          <ol className="space-y-3" data-testid="premium-units">
            {units.map((unit, unitIndex) => {
              const video = unit.video;
              const noteField = `${unit.key}.note`;
              const noteCount = [...unit.note].length;
              const noteOver = noteCount > maxPremiumVideoNoteChars;
              const subjectProblem = video ? subjectDescriptionError(video.subject_description) : null;
              return (
                <li key={unit.key} data-testid="premium-unit" data-unit-key={unit.key} className="space-y-3 rounded-xl border border-white/20 bg-white/5 p-3">
                  <div className="flex items-center justify-between gap-2">
                    <p className="text-sm font-semibold">{L("動画{n}", { n: unitIndex + 1 })}</p>
                    <button type="button" className="shrink-0 text-xs text-slate-300 underline" disabled={pending}
                      onClick={() => void removeUnit(unit.key)}>{L("この動画を外す")}</button>
                  </div>
                  {video ? (
                    <div className="space-y-2 rounded-lg border border-white/15 bg-white/5 p-2" data-testid="premium-video">
                      <div className="flex items-center justify-between gap-2">
                        <p className="min-w-0 truncate text-xs text-slate-300">{video.file.name}</p>
                        <button type="button" className="shrink-0 text-xs text-slate-300 underline" disabled={pending}
                          onClick={() => void removeVideo(unit.key)}>{L("動画だけ外す")}</button>
                      </div>
                      <SelectedVideoPreview file={video.file} />
                      {duplicateVideoKeys.has(video.key) ? (
                        <p role="alert" className="text-sm text-amber-200">{L("同じ動画が複数入っています。意図したものでなければ、どちらかを外してください")}</p>
                      ) : null}
                      <VideoUploadState status={video.upload_status} percent={video.upload_progress.percent} disabled={pending} onRetry={() => retryUpload(video.key)} testId="premium-video-upload-status" errorText={video.upload_error} />
                      <div className="space-y-1">
                        <label htmlFor={`premium-subject-${video.key}`} className="block text-xs font-semibold text-slate-300">
                          {subjectDescriptionLabel()}
                        </label>
                        <Input
                          id={`premium-subject-${video.key}`}
                          name="subject_description"
                          data-subject-key={video.key}
                          data-health-key={`videos.${unitIndex}.subject_description`} data-contact-field={`${unit.key}.subject_description`}
                          value={video.subject_description}
                          onChange={(e) => updateVideo(unit.key, { subject_description: e.target.value })}
                          placeholder={subjectDescriptionPlaceholder()}
                          maxLength={maxSubjectDescriptionChars}
                          aria-required
                          aria-invalid={Boolean((attempted && subjectProblem) || contactFields.has(`${unit.key}.subject_description`)) || undefined}
                          disabled={pending}
                        />
                        <button type="button" disabled={pending} className={chip(video.subject_description === subjectDescriptionSoloText())}
                          onClick={() => { updateVideo(unit.key, { subject_description: subjectDescriptionSoloText() }); setHealthDetections(old => old.filter(d => d.field !== `videos.${unitIndex}.subject_description`)); }}>
                          {subjectDescriptionSoloText()}
                        </button>
                        {attempted && subjectProblem ? (
                          <span role="alert" className="block text-sm text-red-400">{subjectDescriptionErrorText(subjectProblem)}</span>
                        ) : null}
                        <HealthWarning detections={healthDetections} field={`videos.${unitIndex}.subject_description`} />
{contactFields.has(`${unit.key}.subject_description`) ? contactError : null}
                      </div>
                      {raceInputs().map((input) => {
                        const field = `${unit.key}.${input.key}`;
                        const common = {
                          "data-health-key": `videos.${unitIndex}.${input.key}`,
                          name: input.key,
                          inputMode: input.key === "wind_speed" ? "text" as const : undefined,
                          value: video[input.key],
                          placeholder: input.placeholder,
                          maxLength: premiumVideoInputLimits[input.key],
                          "aria-invalid": contactFields.has(field) || undefined,
                          "data-contact-field": field,
                          disabled: pending,
                        };
                        return (
                          <label key={input.key} className="block space-y-1">
                            <span className="block text-xs font-semibold text-slate-300">{L("{label}（任意）", { label: input.label })}</span>
                            {input.multiline
                              ? <Textarea rows={2} {...common} onChange={(e) => editRaceInput(unit.key, input.key, e.target.value)} />
                              : <Input {...common} onChange={(e) => editRaceInput(unit.key, input.key, e.target.value)} />}
                            {video.inherited_inputs.includes(input.key) && video[input.key] ? (
                              <span data-testid={`premium-inherited-${input.key}`} className="block text-xs text-amber-200">
                                {L("前の動画の値を入れています。この動画と違う場合は直すか、消して空欄にしてください。")}
                              </span>
                            ) : null}
                            <HealthWarning detections={healthDetections} field={`videos.${unitIndex}.${input.key}`} />
{contactFields.has(field) ? contactError : null}
                          </label>
                        );
                      })}
                    </div>
                  ) : (
                    <div className="space-y-1">
                      <VideoFileInput onOpen={() => setUnitVideoError(null)}
                        label={L("動画を追加する")}
                        error={unitVideoError?.unitKey === unit.key ? unitVideoError.text : null}
                        disabled={pending}
                        onPick={(picked) => addVideo(unit.key, picked)}
                      />
                      {problemIDs.has(`video-${unit.key}`) ? <span role="alert" className="block text-sm text-red-400">{L("動画{n}：動画を追加してください", { n: unitIndex + 1 })}</span> : null}
                    </div>
                  )}
                  {unit.video && unitVideoError?.unitKey === unit.key ? <span role="alert" className="block text-sm text-red-400">{unitVideoError.text}</span> : null}
                  <label className="block space-y-1">
                    <span className="block text-xs font-semibold text-slate-300">{L("この動画について見てほしいこと")}</span>
                    <Textarea rows={3} name="note" data-health-key={`videos.${unitIndex}.note`} data-note-key={unit.key} data-contact-field={noteField} value={unit.note}
                      onChange={(e) => updateUnit(unit.key, { note: e.target.value })}
                      placeholder={L("例：加速局面で前傾を保つことを意識している。接地の仕方を見てほしい")}
                      aria-required aria-invalid={contactFields.has(noteField) || problemIDs.has(`note-${unit.key}`) || noteOver || undefined} disabled={pending} />
                    <span className={`block text-right text-xs ${noteOver ? "font-semibold text-red-400" : "text-slate-300"}`}>
                      {L("{count}/{max}文字", { count: noteCount, max: maxPremiumVideoNoteChars })}
                    </span>
                    {noteOver ? <span role="alert" className="block text-sm text-red-400">{L("{max}文字以内で入力してください（{over}文字オーバー）", { max: maxPremiumVideoNoteChars, over: noteCount - maxPremiumVideoNoteChars })}</span> : null}
                    <HealthWarning detections={healthDetections} field={`videos.${unitIndex}.note`} />
                    {contactFields.has(noteField) ? contactError : null}
                    {problemIDs.has(`note-${unit.key}`) ? <span role="alert" className="block text-sm text-red-400">{L("動画{n}：この動画について見てほしいことを入力してください", { n: unitIndex + 1 })}</span> : null}
                  </label>
                </li>
              );
            })}
          </ol>
          {units.length < maxPremiumVideos ? (
            <button type="button" data-testid="premium-add-unit" disabled={pending} onClick={addUnit} className={chip(false)}>
              {L("＋動画を追加する")}
            </button>
          ) : null}
          {/* 差し戻し（内容確認）はプレミアムでも起こり得る（再提出は文章で答える。本体 #1178）。 */}
          <p data-testid="review-info-request-notice" className="text-xs text-slate-300">{L("動画や相談内容だけでは分からない点がある場合、コーチから内容確認の質問が届くことがあります。届いたら24時間以内に答えると、その内容で添削が進みます。期限を過ぎると依頼は終了します。")}</p>
        </section>

        <fieldset className="space-y-3 text-sm">
          <legend className="font-semibold">{L("選手情報")}</legend>
          <div data-problem="guard">{guard.warning}</div>
          <label className="block space-y-1">
            <span className="block text-xs font-semibold text-slate-300">{L("自己ベスト")}</span>
            <Input name="pb" data-contact-field="pb" value={pb} onChange={(e) => setPb(e.target.value)} placeholder={L("例：11.20、1:58.30")} maxLength={100} aria-invalid={contactFields.has("pb") || undefined} disabled={pending} />
            <HealthWarning detections={healthDetections} field={"pb"} />
{contactFields.has("pb") ? contactError : null}
          </label>
          <label className="block space-y-1">
            <span className="block text-xs font-semibold text-slate-300">{L("目標タイム")}</span>
            <Input name="goal_time" data-contact-field="goal_time" value={goalTime} onChange={(e) => setGoalTime(e.target.value)} placeholder={L("例：10.90、1:55.00")} maxLength={100} aria-invalid={contactFields.has("goal_time") || undefined} disabled={pending} />
            <HealthWarning detections={healthDetections} field={"goal_time"} />
{contactFields.has("goal_time") ? contactError : null}
          </label>
        </fieldset>

        {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
          {referralEligible ? <ReferralInput token={token} code={referralCode} warning={referralWarning || referralWarningOf(referralStatus)} checking={referralStatus === "checking"} applied={referralStatus === "ok"} disabled={pending}
            onChange={(code) => { setReferralCode(code); setReferralWarning(false); }} /> : null}
        {usPricePreview ? (
          <p className="text-sm text-slate-300">
            {L("参考価格 {price}", { price: usPricePreview })}
            {rateNotice ? <span className="block text-xs">{rateNotice}</span> : null}
          </p>
        ) : null}
        {!estimate ? <p role="status" data-problem="estimate" className="text-sm text-slate-300">{L("料金と受付状況を確認しています。表示されない場合はページを開き直してください。")}</p> : null}
        {estimate?.payments || couponsUsable ? (
          <fieldset disabled={pending} data-problem="payment" className="space-y-2">
            <legend className="text-sm font-semibold">{L("お支払い方法")}</legend>
            <EligibilityCardNotice country={residenceCountry} cashPayment={cashPayment} />
            <div className="flex flex-wrap gap-2">
              <button type="button" aria-pressed={method === "card"} aria-label={isUS ? undefined : L("カードで払う {v0}／回（税込）", { v0: displayBilledPrice(method === "card" ? cashPrice : priceYen) })} onClick={() => setMethod("card")} className={`${chip(method === "card")} [word-break:keep-all]`}>
                {isUS ? (usPricePreview ?? L("価格未確定のため、このコーチには申し込めません")) : L("{v0}／回（税込）", { v0: displayBilledPrice(method === "card" ? cashPrice : priceYen) })}
                {!isUS && rateNotice ? <span className="block text-xs text-slate-300">{rateNotice}</span> : null}
              </button>
              {couponsUsable ? (
                <button type="button" aria-pressed={method === "coupon"} onClick={() => setMethod("coupon")} disabled={couponBlocked} className={`${chip(method === "coupon")} disabled:cursor-not-allowed disabled:opacity-50`}>
                  {isUS ? L("米ドルクーポンを使う") : L("クーポンを使う（残り {n} 枚）", { n: couponsLeft })}
                </button>
              ) : null}
            </div>
            {!isUS && !!coach && couponOptions.length > 0 ? (
                <ReviewCouponChoices options={couponOptions}
                  selected={method === "coupon" ? selectedCoupon?.coupon.id : undefined}
                  choose={(id) => { setCouponID(id); setMethod("coupon"); }}
                  formatPrice={displayBilledPrice}
                />
              ) : null}
            {method === "card" ? <p className="text-xs text-slate-300">{reviewPayMethodLabels.card}</p> : null}
            {!isUS && referralDiscountYen > 0 ? (
              <div className="space-y-1 text-sm" aria-label={L("紹介コード割引の内訳")}>
                <p>{L("価格 {price}（税込） − 紹介コード割引（20%OFF） {coupon} ＝ お支払い {pay}（税込）", { price: displayBilledPrice(priceYen), coupon: displayBilledPrice(referralDiscountYen), pay: displayBilledPrice(cashPrice) })}</p>
              </div>
            ) : null}
            {!isUS && method === "coupon" ? (
              <div className="space-y-1 text-sm" aria-label={L("クーポンの内訳")}>
                <p>{L("価格 {price}（税込） − クーポン {coupon} ＝ お支払い {pay}（税込）", { price: displayBilledPrice(priceYen), coupon: displayBilledPrice(couponYen), pay: displayBilledPrice(cashPrice) })}</p>
              </div>
            ) : null}
          </fieldset>
        ) : null}
        {estimate ? <p className="text-xs text-slate-300">{L("依頼がコーチに届いた時刻から48時間以内に、回答が届きます。")}</p> : null}
        <p className="text-xs text-slate-300">{L("期限までに回答が届かなかった場合は、お支払いを取り消すか全額を返金します。割引クーポンは返還します。")}</p>
        {coach ? <div data-problem="foreign-consent"><ForeignCoachConsent coachName={coachDisplayText(coach.name, coach.name_en) ?? L("名前なし")} countryCode={coach.country_code} residenceCountry={residenceCountry} kind="premium" checked={foreignConsent} onChange={setForeignConsent} disabled={pending} /></div> : null}
        {needsDeclaration ? <div data-problem="minor-declaration"><MinorPurchaseDeclaration guardian={declaration.guardian} checked={declaration.checked} onChange={declaration.setChecked} onShown={declaration.markShown} disabled={pending} /></div> : null}
        {coach ? <div data-problem="translation-consent"><TranslationConsent show={translationRequired} coachName={coachDisplayText(coach.name, coach.name_en) ?? L("名前なし")} kind="premium" checked={translationChecked} onChange={(next) => setTranslationCheckedFor(next ? coach.id : "")} disabled={pending} /></div> : null}
        {usOrderingClosed(residence) ? (
          <UsOrderingClosedNotice reason={residence.purchaseReason} availableAt={residence.purchaseAvailableAt} />
        ) : (
          <Button type="submit" className="w-full bg-[#0d3d8f] hover:bg-[#0a49c2] active:bg-[#0c2654]" disabled={pending || !estimate || (needsDeclaration && !declared) || (foreignConsentRequired(residenceCountry, coach?.country_code) && !foreignConsent) || !translationReady}>
            {pending ? L("送っています") : L("申込み内容を確認する")}
          </Button>
        )}
        {!pending && (!estimate || (needsDeclaration && !declared) || (foreignConsentRequired(residenceCountry, coach?.country_code) && !foreignConsent) || !translationReady) ? (
          <div role="status" data-testid="submit-disabled-reasons" className="space-y-1 text-xs text-slate-300">
            {!estimate ? <p>{L("料金と受付状況を確認しています。表示されない場合はページを開き直してください。")}</p> : null}
            {coach && foreignConsentRequired(residenceCountry, coach.country_code) && !foreignConsent ? <p data-testid="submit-reason-foreign-consent">{L("海外のコーチへデータを渡すことへの同意が必要です。説明を確認して、チェックを入れてください。")}</p> : null}
            {coach && needsDeclaration && !declaration.checked ? <p data-testid="submit-reason-minor-declaration">{L("購入前の注意事項を確認して、チェックを入れてください。")}</p> : null}
            {coach && !translationReady ? <p data-testid="submit-reason-translation">{L("翻訳への同意にチェックを入れてください。")}</p> : null}
          </div>
        ) : null}
      </form>
    </div>
  );
}
