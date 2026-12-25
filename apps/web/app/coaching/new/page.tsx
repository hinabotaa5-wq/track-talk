"use client";
import { purchaseSourceHeaders } from "@/lib/purchase-source";
import { PurchaseLegalLinks } from "@/components/purchase-legal-links";
import { coachDisplayText } from "@/lib/coach-display";
import { VideoRetentionPurchaseNotice } from "@/components/video-retention";
import { TranslationConsent } from "@/components/translation-consent";
import { isTranslationConsentFieldError, translationConsentBody, translationConsentNeeded } from "@/lib/translation-consent";
import { ReferralInput, ReferralResult, checkReferralInput, useReferralCheck, referralWarningOf, type ReferralWarning } from "@/components/coaching-referral";
import { formatQuoteNotice, formatUSDisplayPrice } from "@/lib/base-price";
import { detectBrowserLocale, L } from "@/lib/i18n";
import { EligibilityCardNotice, UsLegalConsentCheckboxes, usConsentBody, useResidence, usOrderingClosed } from "@/components/us-legal-consent";
import { UsOrderingClosedNotice } from "@/components/us-ordering-notice";
import { UsTaxQuoteForm } from "@/components/us-tax-quote";
import { ReviewCouponChoices } from "@/components/review-coupon-choices";
import { usdCheckoutRequest, usQuoteDiscountKind, type UsConfirmedTaxQuote } from "@/lib/us-tax-quote";

import { useSolicitationGuard } from "@/components/contact-notice";
import { FormError } from "@/components/form-error";
import { PageLoading } from "@/components/page-loading";

import { useAuth } from "@/components/auth-provider";
import { MinorPurchaseDeclaration } from "@/components/minor-purchase-declaration";
import { ForeignCoachConsent } from "@/components/foreign-coach-consent";
import { foreignCoachConsentBody, foreignConsentRequired } from "@/lib/foreign-coach-consent";
import { applicationBlockMessage, applicationBlockReason, coachUnavailableMessage, pickCoachUnavailableReason } from "@/lib/application-eligibility";
import { PurchaseConfirm } from "@/components/purchase-confirm";
import { HealthInfoNotice } from "@/components/health-info-notice";
import { Textarea } from "@/components/ui/textarea";
import { Input } from "@/components/ui/input";
import { Button } from "@/components/ui/button";
import { VideoUploadState } from "@/components/video-upload-state";
import { CharCounter, useTruncationNotice } from "@/components/text-length";
import { VideoFileInput } from "@/components/video-file-input";
import { SelectedVideoPreview } from "@/components/selected-video-preview";
import { useHeaderBackOverride } from "@/components/header-back-override";
import { scrollToFirstProblem, type ProblemTarget } from "@/lib/form-scroll";
import { apiFetch, apiErrorText, ApiRequestError } from "@/lib/api";
import { loginPathFrom } from "@/lib/safe-next";
import { purchaseNoticeShown, useMinorDeclaration } from "@/lib/minor-purchase";
import { coachEventLabels } from "@/lib/coach-recruit";
import { eagerVideoQuery, uploadVideoToCloudinary, type CloudinarySignature, type CloudinaryUploadProgress } from "@/lib/cloudinary-upload";
import {
  isSupportedVideoFile,
  maxReviewSeconds,
  maxVideoBytes,
  reviewEvents,
  reviewPayMethodLabels,
  videoDuration,
  videoLimitProblemText,
  videoLimitProblems,
} from "@/lib/review";
import { couponCashPrice, couponCount, pricedCouponOptions, initialReviewPayment, parseReviewPayParam, type CouponAccount } from "@/lib/coaching-coupons";
import { formatYen, formatDisplayPrice } from "@/lib/format";
import { reviewPriceYen } from "@/lib/review-pricing";
import { coachOfferExtrasHidden, offerTitles } from "@/lib/coach-offer";
import { reviewAthleteInfoKeys, reviewAthleteInfoLabel, reviewAthleteInfoMultilineKeys, reviewConfirmRows, type ReviewAthleteInfo, type ReviewAthleteInfoKey } from "@/lib/purchase-confirm";
import type { CoachEvent, CoachingMe, ReviewCoachOption, ReviewEstimate, ReviewPayMethod, ReviewRequest } from "@/lib/types";
import { looksLikeContact } from "@/lib/solicitation";
import { HealthWarning } from "./health-warning";
import { checkHealthText, type HealthDetection } from "@/lib/health-check";
import { maxSubjectDescriptionChars, subjectDescriptionError, subjectDescriptionErrorText, subjectDescriptionLabel, subjectDescriptionPlaceholder, subjectDescriptionSoloText, type SubjectDescriptionError } from "@/lib/subject-description";
import { useActionLock } from "@/lib/use-action-lock";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { PremiumRequestForm } from "./premium-form";

// フォーム添削の依頼を送る。支払いのある環境では誰でも申し込める（招待コードのゲートは外した。本体 #569）。
// 依頼するコーチは選手が選ぶ（運営からの割り当てはしない）。料金はどのコーチでも同じ。
// 送る前に最終確認（内容・回答期限・お支払い／総額・キャンセルと戻り／返金の条件）を出し、
// 動画は選んだ時点で上げ始め、相談内容の入力中に並行して進める。確定後はその結果で申し込む。
// Stripe の鍵がない検証用の環境では申し込めない（デモ招待コードは本体 #1546 で撤去）。
// 未ログインでもフォームを最後まで入力でき、ログインは送信の直前にだけ求める（本体 #1182）。
// ゲストが読むのは指名候補と目安（どちらも公開の範囲）だけで、入力はこの端末の下書きにだけ残す。

type VideoUploadResult = Awaited<ReturnType<typeof uploadVideoToCloudinary>>;
type PreparedVideoUpload = {
  file: File;
  controller: AbortController;
  promise: Promise<VideoUploadResult>;
  status: "uploading" | "ready" | "failed";
};

function isAbortError(err: unknown): boolean {
  return err instanceof Error && err.name === "AbortError";
}

const chip = (on: boolean) =>
  `rounded-full border px-3 py-1.5 text-sm transition active:scale-[0.98] ${
    on ? "border-blue-400 bg-blue-500/30 text-white" : "border-white/25 bg-white/10 text-slate-200"
  }`;

// 相談内容の上限（本体 #2287）。サーバーの上限と同じ。
const maxQuestionChars = 1000;
// 選手情報（任意）の上限と入力例（本体 #1013 補足）。サーバーの上限と同じ。
const athleteInfoLimits: Record<ReviewAthleteInfoKey, number> = { focus_note: 300, pb: 100, goal_time: 100, wind_speed: 50 };
function athleteInfoPlaceholder(key: ReviewAthleteInfoKey): string {
  switch (key) {
    case "focus_note": return L("例：接地で地面を押すこと");
    // 短距離（11.20）と中・長距離（1:58.30）の両方の書き方を示す。「:」を打てるよう、欄は通常のキーボードにする（差分監査 U-1）。
    case "pb": return L("例：11.20、1:58.30");
    case "goal_time": return L("例：10.90、1:55.00");
    case "wind_speed": return L("例：-1.2");
  }
}

// 送る形：空白だけ・未入力は null（サーバーも NULL で保存する）。
function athleteInfoBody(info: ReviewAthleteInfo): Record<ReviewAthleteInfoKey, string | null> {
  return Object.fromEntries(reviewAthleteInfoKeys.map((key) => [key, info[key]?.trim() || null])) as Record<ReviewAthleteInfoKey, string | null>;
}

// プレミアム（本体 #1053）は ?plan=premium で別のフォームを出す。スタンダードのフォームはそのまま。
export default function NewReviewRequestPage() {
  const [plan, setPlan] = useState<"standard" | "premium" | null>(null);
  useEffect(() => {
    // 静的書き出しのため、URL のクエリは表示後にしか読めない。
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setPlan(new URLSearchParams(window.location.search).get("plan") === "premium" ? "premium" : "standard");
  }, []);
  if (plan === null) return <PageLoading screen label={L("読み込み中...")} />;
  return plan === "premium" ? <PremiumRequestForm /> : <StandardRequestPage />;
}

// 入力の下書き（本体 #1876）：「クーポン」等へ移動して戻っても入力が消えないよう sessionStorage に保持する。
function readCoachingDraft(): Record<string, unknown> {
  try {
    if (sessionStorage.getItem("coaching-new-draft-restore") !== "1") return {};
    sessionStorage.removeItem("coaching-new-draft-restore");
    const raw = sessionStorage.getItem("coaching-new-draft");
    return raw ? (JSON.parse(raw) as Record<string, unknown>) : {};
  } catch { return {}; }
}

function StandardRequestPage() {
  const { session, token, loading, profile } = useAuth();
  const router = useRouter();
  const [me, setMe] = useState<CoachingMe | null>(null);
  const [loadError, setLoadError] = useState("");
  const tier = "coach";
  const [draft] = useState(readCoachingDraft);
  const [event, setEvent] = useState<CoachEvent>(typeof draft.event === "string" && (reviewEvents as readonly string[]).includes(draft.event) ? draft.event as CoachEvent : reviewEvents[0]);
  const [question, setQuestion] = useState(typeof draft.question === "string" ? draft.question : "");
  const [athleteInfo, setAthleteInfo] = useState<ReviewAthleteInfo>(draft.athleteInfo && typeof draft.athleteInfo === "object" ? draft.athleteInfo as ReviewAthleteInfo : {});
  const [athleteInfoContact, setAthleteInfoContact] = useState<ReviewAthleteInfoKey | null>(null);
  // 動画の中でどの選手か（必須・本体 #1175）。誤りは欄の下に出す。
  const [subjectDescription, setSubjectDescription] = useState(typeof draft.subjectDescription === "string" ? draft.subjectDescription : "");
  const [subjectError, setSubjectError] = useState<SubjectDescriptionError>(null);
  const [referralCode, setReferralCode] = useState(typeof draft.referralCode === "string" ? draft.referralCode : "");
  const [referralWarning, setReferralWarning] = useState<ReferralWarning>(false);
  const [contactBlocked, setContactBlocked] = useState(false);
  const [questionEmpty, setQuestionEmpty] = useState(false);
  // 貼り付け超過で切れた分の通知（本体 #2287）。相談内容と「意識していること」で使う。
  const { attach: attachQuestionTruncation, ...questionTruncation } = useTruncationNotice(maxQuestionChars);
  const { attach: attachFocusTruncation, ...focusTruncation } = useTruncationNotice(athleteInfoLimits.focus_note);
  const guard = useSolicitationGuard();
  const [file, setFile] = useState<File | null>(null);
  const [error, setError] = useState("");
  const [healthDetections, setHealthDetections] = useState<HealthDetection[]>([]);
  // 100MB超過は動画選択欄の下に出す（本体 #1876）。共通エラー表示には出さない。
  const [videoError, setVideoError] = useState("");
  // 18歳未満の購入のたびの宣言。毎回チェックなしから始める。
  const declaration = useMinorDeclaration(session?.user?.email);
  const declared = declaration.checked && !declaration.guardian.emailError;
  // 海外コーチ指名の特定同意（本体 #1557）。コーチを変えたらチェックは外す。
  const [foreignConsent, setForeignConsent] = useState(false);
  // 翻訳同意（本体 #2023）はチェックしたコーチの id で持ち、コーチを選び直したら未チェックに戻す。
  const [translationCheckedFor, setTranslationCheckedFor] = useState("");
  // サーバーが翻訳同意の欄エラーを返したら、画面側の言語判定によらず枠を出す。
  const [translationForcedFor, setTranslationForcedFor] = useState("");
  // 米国居住の申込では US 規約・プライバシーと CHDPP への同意を確認画面で取る。
  const residence = useResidence(token);
  const residenceCountry = residence.country;
  const [usTaxQuote, setUsTaxQuote] = useState<UsConfirmedTaxQuote | null>(null);
  const usdAttempt = useRef<{ key: string; id: string } | null>(null);
  const [usConsent, setUsConsent] = useState(false);
  const [usHealthConsent, setUsHealthConsent] = useState(false);
  const usConsentReady = residenceCountry !== "US" || (usConsent && usHealthConsent);
  const [completedFile, setCompletedFile] = useState<File | null>(null);
  const [upload, setUpload] = useState<CloudinaryUploadProgress | null>(null);
  const [estimate, setEstimate] = useState<ReviewEstimate | null>(null);
  const [couponAccount, setCouponAccount] = useState<CouponAccount | null>(null);
  // coupon は紹介特典のクーポンを使ってカードで差額を払う（本体 #1031）。
  const [chosenMethod, setMethod] = useState<ReviewPayMethod | "coupon">("card");
  const { pending, acquire, release } = useActionLock();
  const [coaches, setCoaches] = useState<ReviewCoachOption[]>([]);
  const [coachID, setCoachID] = useState(typeof draft.coachID === "string" ? draft.coachID : "");
  const [coachesLoading, setCoachesLoading] = useState(true);
  const [coachesError, setCoachesError] = useState("");
  // コーチ詳細からの指定（?coach=）。受付中なら初期選択し、受付中でなければ明示を出す（指定は捨てない）。
  const [coachNotice, setCoachNotice] = useState("");
  // 指定コーチが候補に入らない理由（本体 #2090）。自己申込み・プラン未設定などを出し分ける。
  const [coachUnavailableReason, setCoachUnavailableReason] = useState<string | null>(null);
  const appliedCoachRef = useRef("");
  const coach = coaches.find((c) => c.id === coachID);
  const translationRequired = !!coach && translationConsentNeeded(coach.locale, translationForcedFor === coach.id);
  const translationChecked = !!coach && translationCheckedFor === coach.id;
  const translationReady = !translationRequired || translationChecked;
  // 料金は選んだコーチのいま有効な価格（本体 #1052）。コーチを選ぶ前・古い API では共通の価格。
  const displayBilledPrice = coach?.prices ? formatYen : formatDisplayPrice;
  const totalPrice = coach?.price_yen ?? estimate?.price_yen ?? reviewPriceYen;
  const isUS = residenceCountry === "US";
  const displayQuote = coach?.prices?.standard?.[isUS ? "US" : "JP"];
  const rateNotice = formatQuoteNotice(displayQuote);
  const usPricePreview = isUS ? formatUSDisplayPrice(displayQuote) : null;
  // 使えるクーポンがある人にだけ、クーポンの選択肢を出す（本体 #1031）。
  const couponsLeft = couponCount(couponAccount);
  const couponsUsable = isUS || couponsLeft >= 1;
  const [couponID, setCouponID] = useState<string | null>(null);
  const couponOptions = pricedCouponOptions(couponAccount?.coupons, totalPrice);
  const selectedCoupon = couponOptions.find((option) => option.usable && option.coupon.id === couponID)
    ?? couponOptions.find((option) => option.usable);
  const couponBlocked = !isUS && !!coach && !selectedCoupon;
  const method = chosenMethod === "coupon" && couponBlocked ? "card" : chosenMethod;
  // 割引は1種類だけ：クーポン選択時は紹介割引なし、カード＋紹介コード入力時は初回20%割引を表示する。
  // 割引は、入力した紹介コードが使えると確かめられてから見せる（本番点検 12/22：無効なコードでも −20% が出ていた）。
  const referralStatus = useReferralCheck(referralCode, token, !isUS && !!estimate?.payments && method !== "coupon");
  const referralDiscountYen = !isUS && method !== "coupon" && referralStatus === "ok" ? Math.floor(totalPrice * 20 / 100) : 0;
  const couponYen = !isUS && method === "coupon" ? selectedCoupon?.discount ?? 0 : referralDiscountYen;
  const cashPrice = couponCashPrice(totalPrice, couponYen);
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
  // 未成年（の可能性がある人）が自分で払うときだけ、宣言のチェックを出して必須にする（本体 #1045）。
  // 未成年×海外コーチ・13歳未満は申込み自体ができない（本体 #2090）。
  // 保護者許可チェックを出す前に理由を表示し、確定後の差し戻しにしない。
  const blockReason = applicationBlockReason(profile, coach?.country_code);
  const needsDeclaration = !isUS && cashPayment && purchaseNoticeShown(profile) && !blockReason;
  // 申し込めるか（支払いのある環境では誰でも。本体 #569、#1546）。
  const reviewOpen = !!me?.review_open;
  const fetchReady = !!token && reviewOpen;
  // 最終確認を出しているか。お金が動く申込みだけ確認を挟む（デモ版はそのまま送る）。
  const [confirming, setConfirming] = useState(false);
  const formRef = useRef<HTMLFormElement>(null);
  // 確認画面の「戻る」（ヘッダー含む）は記入欄へ戻り、入力を保持する（本体 #2089）。
  useHeaderBackOverride("/coaching/new", confirming ? () => { setConfirming(false); setError(""); } : null);
  const needsConfirm = isUS || cashPayment || method === "coupon";
  // 紹介IDは、定価で払う申込みにだけ入れられる（クーポンを使った申込みは紹介の対象外）。
  const referralEligible = cashPayment && method !== "coupon";
  // 選んだ動画のアップロード結果。File と紐付けて持ち、選び直し・離脱時は古い通信を止める。
  const preparedVideoUpload = useRef<PreparedVideoUpload | null>(null);
  const fileSelection = useRef(0);
  // 入力の下書き保持（本体 #1876）：「クーポン」等へ移動して戻っても入力が消えないよう
  // sessionStorage に保存して復元する。動画ファイル自体は保持できないため対象外。
  useEffect(() => {
    try {
      sessionStorage.setItem("coaching-new-draft", JSON.stringify({ event, question, subjectDescription, athleteInfo, referralCode, coachID }));
    } catch { /* 保存できなくても申込みは妨げない */ }
  }, [event, question, subjectDescription, athleteInfo, referralCode, coachID]);

  useEffect(() => () => {
    fileSelection.current += 1;
    preparedVideoUpload.current?.controller.abort();
    preparedVideoUpload.current = null;
  }, []);

  function startVideoUpload(video: File): PreparedVideoUpload {
    preparedVideoUpload.current?.controller.abort();
    const controller = new AbortController();
    const job: PreparedVideoUpload = {
      file: video,
      controller,
      status: "uploading",
      promise: apiFetch<CloudinarySignature>(`/v1/uploads/coaching-video${eagerVideoQuery}`, {
        method: "POST",
        token,
        signal: controller.signal,
      }).then(async (signed) => {
        const payload = await uploadVideoToCloudinary(video, signed, token, (progress) => {
          if (preparedVideoUpload.current === job) setUpload(progress);
        }, controller.signal);
        if (payload.public_id !== signed.public_id) throw new Error(L("アップロードに失敗しました"));
        job.status = "ready";
        if (preparedVideoUpload.current === job) setCompletedFile(video);
        if (preparedVideoUpload.current === job) setUpload(null);
        return payload;
      }).catch((err: unknown) => {
        job.status = "failed";
        if (preparedVideoUpload.current === job) {
          setUpload(null);
          if (!isAbortError(err)) {
            // 失敗理由は動画欄の直下に出す（フォーム上部の汎用エラーでは気づけない。本体 #2280）。
            setVideoError(`${video.name}${L("：")}${apiErrorText(err, err instanceof Error ? err.message : L("アップロードに失敗しました"))}`);
          }
        }
        throw err;
      }),
    };
    preparedVideoUpload.current = job;
    setUpload({ loaded: 0, total: video.size, percent: 0 });
    void job.promise.catch(() => undefined);
    return job;
  }

  useEffect(() => {
    if (!loading && !session) router.replace(loginPathFrom(window.location));
  }, [loading, session, router]);

  useEffect(() => {
    if (!fetchReady) return;
    let cancelled = false;
    apiFetch<{ coaches: ReviewCoachOption[]; coach_unavailable_reason?: string }>(`/v1/coaching/nominees?event=${encodeURIComponent(event)}${coachID ? `&coach=${encodeURIComponent(coachID)}` : ""}`, { token })
      .then((data) => {
        if (cancelled) return;
        setCoaches(data.coaches);
        setCoachUnavailableReason(data.coach_unavailable_reason ?? null);
      })
      .catch(() => { if (!cancelled) setCoachesError(L("コーチの一覧を読み込めませんでした。ページを開き直してください。")); })
      .finally(() => { if (!cancelled) setCoachesLoading(false); });
    return () => { cancelled = true; };
  }, [event, token, fetchReady, coachID]);

  // コーチ詳細からの ?coach= の引き継ぎ。受付中（いずれかの担当種目で nominees に含まれる）なら
  // そのコーチを初期選択し、初期の種目はコーチの担当種目の並び順を優先する。
  // 受付中でない場合は明示を出し、他のコーチを選べる状態にする。coach 指定なしの従来動作は変えない。
  useEffect(() => {
    const requested = new URLSearchParams(window.location.search).get("coach")?.trim() ?? "";
    if (!fetchReady || !requested || appliedCoachRef.current === requested) return;
    let cancelled = false;
    void (async () => {
      const lists = await Promise.all(reviewEvents.map(async (reviewEvent) => {
        try {
          const data = await apiFetch<{ coaches: ReviewCoachOption[]; coach_unavailable_reason?: string }>(`/v1/coaching/nominees?event=${encodeURIComponent(reviewEvent)}&coach=${encodeURIComponent(requested)}`, { token });
          return { event: reviewEvent, coaches: data.coaches as ReviewCoachOption[] | null, reason: data.coach_unavailable_reason ?? null };
        } catch {
          // 取得に失敗した種目は判定に使わない。全種目で失敗したら何もしない。
          return { event: reviewEvent, coaches: null as ReviewCoachOption[] | null, reason: null };
        }
      }));
      if (cancelled) return;
      if (lists.every(({ coaches: list }) => list === null)) return;
      appliedCoachRef.current = requested;
      const accepting = lists.filter(({ coaches: list }) => (list ?? []).some((c) => c.id === requested));
      if (accepting.length === 0) {
        const reason = pickCoachUnavailableReason(lists.map((item) => item.reason));
        setCoachUnavailableReason(reason);
        setCoachNotice(coachUnavailableMessage(reason, "standard"));
        return;
      }
      const record = accepting.flatMap(({ coaches: list }) => list ?? []).find((c) => c.id === requested);
      const acceptingEvents = new Set(accepting.map(({ event: reviewEvent }) => reviewEvent));
      const preferred = record?.events.find((e) => acceptingEvents.has(e)) ?? accepting[0].event;
      setEvent(preferred);
      setCoaches(lists.find(({ event: reviewEvent }) => reviewEvent === preferred)?.coaches ?? []);
      setCoachesLoading(false);
      setCoachesError("");
      setCoachID(requested);
      setCoachNotice("");
    })();
    return () => { cancelled = true; };
  }, [token, fetchReady]);

  // 種目切替時の整合：指定コーチが今の種目で受付中にいない（切替後など）ときも、
  // 送信を止めて枠なしの注意で分かるようにする（state を増やさず描画時に判定する）。
  const coachInactiveForEvent = !!coachID && !coachesLoading && !coachesError && !coaches.some((c) => c.id === coachID);
  const visibleCoachNotice = coachNotice || (coachInactiveForEvent ? coachUnavailableMessage(coachUnavailableReason, "standard") : "");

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

  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    apiFetch<CouponAccount>("/v1/me/coaching/coupons", { token }).then((data) => {
      if (cancelled) return;
      setCouponAccount(data);
      // コーチ詳細の入口（?pay=card|coupon）を初期値にする。クーポンが使えなければカードに直す。
      setMethod(initialReviewPayment(data, parseReviewPayParam(new URLSearchParams(window.location.search).get("pay"))));
    }).catch(() => { if (!cancelled) setCouponAccount(null); });
    return () => { cancelled = true; };
  }, [token]);

  // 枠と種目に対応する料金・支払い情報を取得する。
  useEffect(() => {
    if (!fetchReady) return;
    let cancelled = false;
    apiFetch<ReviewEstimate>(`/v1/coaching/estimate?tier=${tier}&event=${encodeURIComponent(event)}`, { token })
      .then((d) => {
        if (!cancelled) setEstimate(d);
      })
      .catch(() => {
        if (!cancelled) setEstimate(null);
      });
    return () => {
      cancelled = true;
    };
  }, [token, tier, event, fetchReady]);

  async function onPickFile(picked: File | null) {
    const selection = ++fileSelection.current;
    const current = preparedVideoUpload.current;
    if (picked && current?.file === picked && current.status !== "failed") {
      setError("");
      setVideoError("");
      return;
    }
    if (!picked) {
      // 選択解除は進行中のアップロードを止めて結果を破棄する（従来どおり）。
      current?.controller.abort();
      preparedVideoUpload.current = null;
      setError("");
      setVideoError("");
      setFile(null);
      setUpload(null);
      return;
    }
    // 種別（MIME）が動画でないファイルは、長さを見る前に知らせる（本体 #1109）。
    // 弾くときは前に選んだ動画を消さず、理由を動画欄の直下にファイル名付きで出す（本体 #2089）。
    if (picked.type && !picked.type.startsWith("video/")) {
      setError("");
      setVideoError(`${picked.name}${L("：")}${L("動画ファイルを選んでください")}`);
      return;
    }
    // mp4・mov・webm 以外は、アップロード後に弾かれる前に理由を出す（本体 #2280）。
    if (!isSupportedVideoFile(picked)) {
      setError("");
      setVideoError(`${picked.name}${L("：")}${L("mp4・mov・webmの動画を選んでください")}`);
      return;
    }
    // 長さと容量の両方を見て、どちらに引っかかったか分かる文言を出す（本体 #2089）。
    // 容量だけを先に見ると、長さ超過でも「100MB」とだけ出て理由が分からなくなる。
    const problems = videoLimitProblems(picked, await videoDuration(picked));
    if (selection !== fileSelection.current) return;
    if (problems.length > 0) {
      setError("");
      setVideoError(`${picked.name}${L("：")}${videoLimitProblemText(problems)}`);
      return;
    }
    current?.controller.abort();
    preparedVideoUpload.current = null;
    setError("");
    setVideoError("");
    setUpload(null);
    setFile(picked);
    startVideoUpload(picked);
  }

  // 入力を確かめて、最終確認を出す（確認のいらないデモ版はそのまま送る）。
  // 記入漏れが複数あるときは全部にエラーを出し、画面の上から順に最初の箇所へ
  // スクロールする（本体 #2089）。
  function onSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    const form = e.currentTarget;
    const field = (name: string) => {
      const el = form.elements.namedItem(name);
      return el instanceof HTMLElement ? el : null;
    };
    const area = (name: string) => form.querySelector(`[data-problem="${name}"]`);
    const consentTarget = (name: string): ProblemTarget => {
      const wrapper = area(name);
      return { scroll: wrapper, focus: wrapper?.querySelector('input[type="checkbox"]') };
    };
    const problems: ProblemTarget[] = [];

    // 動画・相談内容の不足は、その欄のすぐ下に出す（本番点検 12/22：動画の不足が相談内容の下に出ていた）。
    setQuestionEmpty(false);
    if (!file) {
      setVideoError(L("動画を選んでください"));
      problems.push({ scroll: form.querySelector('input[type="file"]') });
    } else if (file.size > maxVideoBytes) {
      setVideoError(`${file.name}${L("：")}${L("100MB以内の動画にしてください")}`);
      problems.push({ scroll: form.querySelector('input[type="file"]') });
    }
    // 動画の中でどの選手か（本体 #1175）。未入力・記号だけ・連絡先らしき文字列では確認へ進めない。
    const subjectProblem = subjectDescriptionError(subjectDescription);
    if (subjectProblem) {
      setSubjectError(subjectProblem);
      problems.push({ scroll: field("subject_description") });
    }
    const contactKeys = reviewAthleteInfoKeys.filter((key) => looksLikeContact(athleteInfo[key] ?? ""));
    if (contactKeys.length > 0) {
      setAthleteInfoContact(contactKeys[0]);
      for (const key of contactKeys) problems.push({ scroll: field(key) });
    }
    if (!coach) problems.push({ scroll: area("coach"), message: L("コーチを選んでください。") });
    if (looksLikeContact(question)) {
      setContactBlocked(true);
      problems.push({ scroll: field("question") });
    } else if (!question.trim()) {
      setQuestionEmpty(true);
      problems.push({ scroll: field("question") });
    }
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
        const detections = await checkHealthText(token, [
          { field: "question", text: question },
          { field: "subject_description", text: subjectDescription },
          ...reviewAthleteInfoKeys.map((key) => ({ field: key, text: athleteInfo[key] ?? "" })),
        ]);
        setHealthDetections(detections);
        if (detections.length > 0) {
          setError("");
          // 検知の表示が出たあと、その箇所へ移動する（本体 #2089）。
          requestAnimationFrame(() => scrollToFirstProblem([formRef.current?.querySelector("[data-health-field]")]));
          return;
        }
      } catch { /* 事前チェック失敗時はサーバー側の検知に任せる */ }
      if (needsConfirm) { setConfirming(true); return; }
      void send();
    })();
  }

  function validate(): boolean {
    if (!estimate) { setError(L("料金と受付状況を確認してから送信してください。")); return false; }
    if (!coach) { setError(L("コーチを選んでください。")); return false; }
    if (blockReason) { setError(applicationBlockMessage(blockReason)); return false; }
    if (subjectDescriptionError(subjectDescription)) { setError(L("動画の中でどの選手かを記入してください")); return false; }
    if (question.trim() && !guard.allow([question, subjectDescription, ...reviewAthleteInfoKeys.map((key) => athleteInfo[key] ?? "")].join("\n"))) {
      scrollToFirstProblem([formRef.current?.querySelector('[data-problem="guard"]')]);
      return false;
    }
    if (!question.trim()) {
      setError(L("相談内容を記入してください"));
      return false;
    }
    if (!file) {
      setError(L("動画を選んでください"));
      return false;
    }
    if (file.size > maxVideoBytes) {
      setError(""); setVideoError(`${file.name}${L("：")}${L("100MB以内の動画にしてください")}`);
      return false;
    }
    if (method === "coupon" && !couponsUsable) {
      setError(L("使えるクーポンがありません。別のお支払い方法を選んでください。"));
      scrollToFirstProblem([formRef.current?.querySelector('[data-problem="payment"]')]);
      return false;
    }

    if (needsDeclaration && !declared) {
      setError(L("購入前の注意事項を確認して、チェックを入れてください。"));
      return false;
    }
    if (foreignConsentRequired(residenceCountry, coach.country_code) && !foreignConsent) {
      setError(L("海外のコーチへデータを渡すことへの同意が必要です。説明を確認して、チェックを入れてください。"));
      return false;
    }
    if (!translationReady) {
      setError(L("言語が異なるコーチへのお申し込みには、翻訳への同意が必要です。説明を確認して、チェックを入れてください"));
      return false;
    }
    setError("");
    return true;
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
      let videoPublicID: string | undefined;
      if (file) {
        let job = preparedVideoUpload.current;
        if (!job || job.file !== file || job.status === "failed") job = startVideoUpload(file);
        const payload = await job.promise;
        videoPublicID = payload.public_id;
      }
      const body = { tier, event, question: question.trim(), subject_description: subjectDescription.trim(), ...athleteInfoBody(athleteInfo), video_public_id: videoPublicID,
          method: method === "coupon" ? "card" : method, use_coupon: method === "coupon",
          coupon_id: !isUS && method === "coupon" ? selectedCoupon?.coupon.id ?? undefined : undefined,
          referral_code: referralEligible ? referralCode : undefined,
          referral_discount: referralEligible && !!referralCode.trim(), requested_coach_id: coach.id, ...declaration.reviewBody(needsDeclaration), ...foreignCoachConsentBody(foreignConsentRequired(residenceCountry, coach.country_code), foreignConsent), ...translationConsentBody(translationRequired, translationChecked), ...usConsentBody(residenceCountry, usConsent, usHealthConsent, detectBrowserLocale()) };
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
      try { sessionStorage.removeItem("coaching-new-draft"); } catch { /* 消せなくても遷移する */ }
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
        // クーポンの残りを読み直す。
        try { setCouponAccount(await apiFetch<CouponAccount>("/v1/me/coaching/coupons", { token })); } catch { /* 元のエラーを表示する。 */ }
      }
      if (err instanceof ApiRequestError && ["nomination_changed", "validation_error"].includes(err.code)) {
        try { const data = await apiFetch<{ coaches: ReviewCoachOption[] }>(`/v1/coaching/nominees?event=${encodeURIComponent(event)}`, { token }); setCoaches(data.coaches); } catch { /* 元のエラーを表示して再読込を促す。 */ }
      }
      setUpload(null);
      setConfirming(false);
      release();
    }
  }

  if (loading || !session || (!me && !loadError)) {
    return <PageLoading screen label={L("読み込み中...")} />;
  }
  if (!me) {
    return <FormError message={loadError} />;
  }

  return (
    <div data-application="" className="mx-auto max-w-md space-y-6">
      <div className="space-y-2">
        {!reviewOpen || !estimate || estimate.payments ? null : (
          <p className="inline-flex rounded-full border border-blue-400/40 bg-blue-500/15 px-2.5 py-0.5 text-xs font-semibold text-blue-300">{L("デモ版")}</p>
        )}
      </div>

      {!reviewOpen ? (
        <p className="text-sm text-slate-200" data-testid="review-closed">{L("この環境では支払いを受け付けていないため、申し込めません。")}</p>
      ) : blockReason ? (
        <div className="space-y-4">
          <p role="note" className="text-sm text-amber-200">{applicationBlockMessage(blockReason)}</p>
          <Link href="/coaching" className="text-sm text-blue-300 underline">{L("コーチ紹介ページを見る")}</Link>
        </div>
      ) : confirming ? (
        <div className="space-y-3">
          <PurchaseConfirm
            rows={reviewConfirmRows({ priceCurrency: coach?.prices ? "JPY" : undefined, method: method === "coupon" ? "card" : method, priceYen: totalPrice, couponYen, discountKind: isUS ? usQuoteDiscountKind(usTaxQuote) : referralDiscountYen > 0 ? "referral" : "coupon", hasVideo: !!file, question, subjectDescription, eventLabel: coachEventLabels[event], videoFileName: file?.name ?? null, videoFileSizeBytes: file?.size ?? null, coachName: coachDisplayText(coach?.name, coach?.name_en) ?? undefined, athleteInfo, offerTitles: coach ? offerTitles(coachOfferExtrasHidden ? undefined : coach.offer_items) : undefined, usAmounts })}
            confirmLabel={method === "coupon" && !cashPayment ? L("確定してクーポンで送る") : L("確定してお支払いへ")}
            onConfirm={() => void send()}
            confirmDisabled={!usConsentReady || !usTaxReady}
            onBack={() => { setConfirming(false); setError(""); }}
            pending={pending}
            pendingLabel={cashPayment ? L("お支払い画面へ移動しています") : undefined}
            topContent={file ? <SelectedVideoPreview file={file} /> : null}
          >

            {referralEligible && <ReferralResult warning={referralWarning || referralWarningOf(referralStatus)} checking={referralStatus === "checking"} applied={referralStatus === "ok"} />}
            <EligibilityCardNotice country={residenceCountry} cashPayment={cashPayment} />
            {residenceCountry === "US" && coach ? (
              <UsTaxQuoteForm
                token={token}
                plan="standard"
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
          {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
        </div>
      ) : (
        <form onChangeCapture={e => {
          const el = e.target;
          if (!(el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement)) return;
          const field = el.dataset.healthKey ?? el.name;
          if (field) setHealthDetections(old => old.filter(d => d.field !== field));
        }} ref={formRef} noValidate onSubmit={onSubmit} className="space-y-5">
          {coach ? <p className="text-sm font-semibold text-slate-100">{L("担当：{name}", { name: coachDisplayText(coach.name, coach.name_en) ?? L("名前なし") })}</p> : null}
          {/* プランと金額も入力を始める前に分かるようにする（本体 #2282。コーチ名は #2274）。 */}
          <p data-testid="standard-plan-price" className="text-sm text-slate-300">
            {L("スタンダード")}
            {coach && isUS && usPricePreview ? <span className="whitespace-nowrap"> {usPricePreview}</span> : null}
            {coach && !isUS ? <span className="whitespace-nowrap"> {L("{v0}／回（税込）", { v0: displayBilledPrice(totalPrice) })}</span> : null}
          </p>
          {/* #2155: 最終段で止まる理由は、入力を始める前に知らせる（購入スイッチが閉じている告知は従来どおり送信欄だけ）。 */}
          {usOrderingClosed(residence) && residence.purchaseReason !== "us_purchase_disabled" ? <UsOrderingClosedNotice reason={residence.purchaseReason} availableAt={residence.purchaseAvailableAt} /> : null}
          <fieldset disabled={pending} className="space-y-2">
            <legend className="text-sm font-semibold">{L("種目")}</legend>
            <div className="flex flex-wrap gap-2">
              {reviewEvents.map((value) => (
                <button key={value} type="button" aria-pressed={event === value} onClick={() => { if (value !== event) { setEvent(value); setCoachesLoading(true); setCoachesError(""); setCoaches([]); } }} className={chip(event === value)}>
                  {coachEventLabels[value]}
                </button>
              ))}
            </div>
          </fieldset>

          <div className="text-sm">
            <VideoFileInput onOpen={() => setVideoError("")}
              label={L("動画（{maxReviewSeconds}秒まで）", { maxReviewSeconds })}
              error={videoError || null}
              disabled={pending}
              onPick={(picked) => onPickFile(picked)}
            />
          </div>
          {file ? <SelectedVideoPreview file={file} /> : null}
          {file && completedFile === file && !upload && <VideoUploadState status="complete" percent={100} />}
          {upload ? (
            <VideoUploadState status={upload.total > 0 && upload.loaded >= upload.total ? "processing" : "uploading"} percent={upload.percent} testId="standard-video-upload-status" />
          ) : null}

          {/* 動画の中でどの選手か（必須・本体 #1175）。動画の直後・相談内容の前に独立して置く（「選手情報（任意）」には入れない）。 */}
          <div className="space-y-2 text-sm">
            <label htmlFor="review-subject-description" className="block font-semibold">
              {subjectDescriptionLabel()}
            </label>
            <Input
              id="review-subject-description"
              name="subject_description"
              value={subjectDescription}
              onChange={(e) => { setSubjectDescription(e.target.value); setSubjectError(null); }}
              placeholder={subjectDescriptionPlaceholder()}
              maxLength={maxSubjectDescriptionChars}
              aria-required
              aria-invalid={subjectError ? true : undefined}
              aria-describedby={subjectError ? "review-subject-description-error" : undefined}
              disabled={pending}
            />
            <HealthWarning detections={healthDetections} field={"subject_description"} />
            <button type="button" onClick={() => { setSubjectDescription(subjectDescriptionSoloText()); setSubjectError(null); setHealthDetections(old => old.filter(d => d.field !== "subject_description")); }} className={chip(subjectDescription === subjectDescriptionSoloText())} disabled={pending}>
              {subjectDescriptionSoloText()}
            </button>
            {subjectError ? (
              <span id="review-subject-description-error" role="alert" className="block text-sm text-red-400">{subjectDescriptionErrorText(subjectError)}</span>
            ) : null}
          </div>

          {/* 選手情報（任意・本体 #1013 補足）。コーチが回答の型に沿って答えやすくするため。 */}
          <fieldset className="space-y-3 text-sm">
            <legend className="font-semibold">{L("選手情報")}</legend>
            {reviewAthleteInfoKeys.map((key) => (
              <label key={key} className="block space-y-1">
                <span className="block text-xs font-semibold text-slate-300">{reviewAthleteInfoLabel(key)}</span>
                {reviewAthleteInfoMultilineKeys.includes(key) ? (
                  <>
                    <Textarea
                      name={key}
                      rows={2}
                      value={athleteInfo[key] ?? ""}
                      onChange={(e) => { setAthleteInfo({ ...athleteInfo, [key]: e.target.value }); setAthleteInfoContact(null); focusTruncation.notifyChange(e.target.value); }}
                      onPaste={focusTruncation.onPaste}
                      ref={attachFocusTruncation}
                      placeholder={athleteInfoPlaceholder(key)}
                      maxLength={athleteInfoLimits[key]}
                      aria-invalid={athleteInfoContact === key || undefined}
                      disabled={pending}
                    />
                    <CharCounter value={athleteInfo[key] ?? ""} max={athleteInfoLimits[key]} cut={focusTruncation.cut} />
                  </>
                ) : (
                  <Input
                    inputMode={key === "wind_speed" ? "text" : undefined}
                    name={key}
                    value={athleteInfo[key] ?? ""}
                    onChange={(e) => { setAthleteInfo({ ...athleteInfo, [key]: e.target.value }); setAthleteInfoContact(null); }}
                    placeholder={athleteInfoPlaceholder(key)}
                    maxLength={athleteInfoLimits[key]}
                    aria-invalid={athleteInfoContact === key || undefined}
                    disabled={pending}
                  />
                )}
                <HealthWarning detections={healthDetections} field={key} />
                {athleteInfoContact === key ? (
                  <span role="alert" className="block text-sm text-red-400">{L("外部の連絡先（URL・メール・SNS IDなど）は送れません。")}</span>
                ) : null}
              </label>
            ))}
          </fieldset>

          <div data-problem="coach" className="space-y-2">
            {visibleCoachNotice ? <p role="note" className="text-sm text-amber-200">{visibleCoachNotice}</p> : null}
            {coachesError ? <p role="alert" className="text-sm text-red-400">{coachesError}</p> : null}
            {/* 指定コーチが受付外になったときも、一覧へ戻る導線を出す（穴調査 13-5。プレミアムと揃える） */}
            {!coachID || visibleCoachNotice ? <p className="text-sm"><Link href="/coaching" className="text-blue-300 underline">{L("コーチ一覧")}</Link></p> : null}
          </div>
          <div className="space-y-2 text-sm">
            <label htmlFor="review-question" className="block font-semibold">{L("相談内容")}</label>
            <HealthInfoNotice />
            <div data-problem="guard">{!contactBlocked && guard.warning}</div>
            <Textarea
              id="review-question"
              name="question"
              value={question}
              onChange={(e) => { setQuestion(e.target.value); setContactBlocked(false); setQuestionEmpty(false); questionTruncation.notifyChange(e.target.value); }}
              onPaste={questionTruncation.onPaste}
              ref={attachQuestionTruncation}
              aria-invalid={contactBlocked || questionEmpty || undefined}
              aria-describedby={contactBlocked ? "review-question-contact-error" : questionEmpty ? "review-question-empty-error" : undefined}
              rows={4}
              maxLength={maxQuestionChars}
              required
              disabled={pending}
            />
            {contactBlocked ? (
              <span id="review-question-contact-error" role="alert" className="block text-sm text-red-400">
                {L("外部の連絡先（URL・メール・SNS IDなど）は送れません。")}
              </span>
            ) : null}
            {questionEmpty ? (
              <span id="review-question-empty-error" role="alert" className="block text-sm text-red-400">{L("相談内容を記入してください")}</span>
            ) : null}
            <CharCounter value={question} max={maxQuestionChars} cut={questionTruncation.cut} />
            {/* 差し戻し（内容確認）があり得ることの事前の見通し（本体 #1178）。注意書きではなく地の文で常時出す。 */}
            <p data-testid="review-info-request-notice" className="text-xs text-slate-300">{L("動画や相談内容だけでは分からない点がある場合、コーチから内容確認の質問が届くことがあります。届いたら24時間以内に答えると、その内容で添削が進みます。期限を過ぎると依頼は終了します。")}</p>
          </div>

          <HealthWarning detections={healthDetections} field={"question"} />
          <FormError message={error} />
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
                <button type="button" aria-pressed={method === "card"} aria-label={isUS || !coach ? undefined : L("カードで払う {v0}／回（税込）", { v0: displayBilledPrice(method === "card" ? cashPrice : totalPrice) })} onClick={() => setMethod("card")} className={`${chip(method === "card")} [word-break:keep-all]`}>
                  {isUS ? (usPricePreview ?? L("価格未確定のため、このコーチには申し込めません")) : coach ? L("{v0}／回（税込）", { v0: displayBilledPrice(method === "card" ? cashPrice : totalPrice) }) : L("価格は、依頼するコーチが決まると表示されます")}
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
              {method === "card" ? (
                <p className="text-xs text-slate-300">{reviewPayMethodLabels.card}</p>
              ) : null}
              {!isUS && referralDiscountYen > 0 ? (
                <div className="space-y-1 text-sm" aria-label={L("紹介コード割引の内訳")}>
                  <p>{L("価格 {price}（税込） − 紹介コード割引（20%OFF） {coupon} ＝ お支払い {pay}（税込）", { price: displayBilledPrice(totalPrice), coupon: displayBilledPrice(referralDiscountYen), pay: displayBilledPrice(cashPrice) })}</p>
                </div>
              ) : null}
              {!isUS && method === "coupon" && couponsUsable ? (
                <div className="space-y-1 text-sm" aria-label={L("クーポンの内訳")}>
                  <p>{L("価格 {price}（税込） − クーポン {coupon} ＝ お支払い {pay}（税込）", { price: displayBilledPrice(totalPrice), coupon: displayBilledPrice(couponYen), pay: displayBilledPrice(cashPrice) })}</p>
                  <p className="text-xs text-slate-300">{cashPrice > 0 ? reviewPayMethodLabels.card : L("クーポンで全額を払うので、このあとのお支払いはありません。")}</p>
                </div>
              ) : null}
            </fieldset>
          ) : (
            <p className="text-xs text-slate-300">{L("デモ版のため料金はかかりません。目安までに返ってこなかった依頼は期限切れになります。")}</p>
          )}
          {estimate ? (
            <p className="text-xs text-slate-300">
              {L("依頼がコーチに届いた時刻から48時間以内に、回答が届きます。")}
            </p>
          ) : null}
          {coachID ? <p className="text-xs text-slate-300">{L("期限までに回答が届かなかった場合は、お支払いを取り消すか全額を返金します。割引クーポンは返還します。")}</p> : null}
          {coach ? <div data-problem="foreign-consent"><ForeignCoachConsent coachName={coachDisplayText(coach.name, coach.name_en) ?? L("名前なし")} countryCode={coach.country_code} residenceCountry={residenceCountry} kind="standard" checked={foreignConsent} onChange={setForeignConsent} disabled={pending} /></div> : null}
          {needsDeclaration ? <div data-problem="minor-declaration"><MinorPurchaseDeclaration guardian={declaration.guardian} checked={declaration.checked} onChange={declaration.setChecked} onShown={declaration.markShown} disabled={pending} /></div> : null}
          {coach ? <div data-problem="translation-consent"><TranslationConsent show={translationRequired} coachName={coachDisplayText(coach.name, coach.name_en) ?? L("名前なし")} kind="standard" checked={translationChecked} onChange={(next) => setTranslationCheckedFor(next ? coach.id : "")} disabled={pending} /></div> : null}
          {usOrderingClosed(residence) ? (
            <UsOrderingClosedNotice reason={residence.purchaseReason} availableAt={residence.purchaseAvailableAt} />
          ) : (
            <Button type="submit" className="w-full bg-[#0d3d8f] hover:bg-[#0a49c2] active:bg-[#0c2654]" disabled={pending || !estimate || !coach || (needsDeclaration && !declared) || (foreignConsentRequired(residenceCountry, coach?.country_code) && !foreignConsent) || !translationReady}>
              {pending ? L("送っています") : needsConfirm ? L("申込み内容を確認する") : L("送る")}
            </Button>
          )}
          {!pending && (!estimate || !coach || (needsDeclaration && !declared) || (foreignConsentRequired(residenceCountry, coach?.country_code) && !foreignConsent) || !translationReady) ? (
            <div role="status" data-testid="submit-disabled-reasons" className="space-y-1 text-xs text-slate-300">
              {!estimate ? <p>{L("料金と受付状況を確認しています。表示されない場合はページを開き直してください。")}</p> : null}
              {estimate && !coach ? <p>{L("コーチを選んでください。")}</p> : null}
              {coach && foreignConsentRequired(residenceCountry, coach.country_code) && !foreignConsent ? <p data-testid="submit-reason-foreign-consent">{L("海外のコーチへデータを渡すことへの同意が必要です。説明を確認して、チェックを入れてください。")}</p> : null}
              {coach && needsDeclaration && !declaration.checked ? <p data-testid="submit-reason-minor-declaration">{L("購入前の注意事項を確認して、チェックを入れてください。")}</p> : null}
              {coach && !translationReady ? <p data-testid="submit-reason-translation">{L("翻訳への同意にチェックを入れてください。")}</p> : null}
            </div>
          ) : null}
        </form>
      )}
    </div>
  );
}
