"use client";
import { ReferralInput, checkReferralInput, type ReferralWarning } from "@/components/coaching-referral";
import { L } from "@/lib/i18n";

import { useSolicitationGuard } from "@/components/contact-notice";
import { PageLoading } from "@/components/page-loading";

import { useAuth } from "@/components/auth-provider";
import { DemoCodeForm } from "@/components/coaching-demo";
import { MinorPurchaseDeclaration } from "@/components/minor-purchase-declaration";
import { PurchaseConfirm } from "@/components/purchase-confirm";
import { TicketBalance } from "@/components/ticket-balance";
import { ArrowRight } from "lucide-react";
import { Textarea } from "@/components/ui/textarea";
import { Input } from "@/components/ui/input";
import { Button } from "@/components/ui/button";
import { UploadProgress } from "@/components/upload-progress";
import { apiFetch, apiErrorText, ApiRequestError } from "@/lib/api";
import { loginPathFrom } from "@/lib/safe-next";
import { purchaseNoticeShown, useMinorDeclaration } from "@/lib/minor-purchase";
import { coachEventLabels } from "@/lib/coach-recruit";
import { eagerVideoQuery, uploadVideoToCloudinary, type CloudinarySignature, type CloudinaryUploadProgress } from "@/lib/cloudinary-upload";
import {
  maxReviewSeconds,
  reviewEvents,
  reviewPayMethodLabels,
  tooLong,
  videoDuration,
} from "@/lib/review";
import { couponCashPrice, couponCount, initialReviewPayment, parseReviewPayParam, ticketExpiryFor, ticketKindCounts, type TicketKind, type TicketSummary } from "@/lib/coaching-tickets";
import { displayPriceAmount, formatDateTime, formatDisplayPrice } from "@/lib/format";
import { reviewPriceYen } from "@/lib/review-pricing";
import { coachOfferExtrasHidden, offerTitles } from "@/lib/coach-offer";
import { clearReviewDraft, loadReviewDraft, saveReviewDraft } from "@/lib/review-request-draft";
import { reviewAthleteInfoKeys, reviewAthleteInfoLabel, reviewAthleteInfoMultilineKeys, reviewConfirmRows, type ReviewAthleteInfo, type ReviewAthleteInfoKey } from "@/lib/purchase-confirm";
import type { CoachEvent, CoachingMe, ReviewCoachOption, ReviewEstimate, ReviewPayMethod, ReviewRequest } from "@/lib/types";
import { looksLikeContact } from "@/lib/solicitation";
import { maxSubjectDescriptionChars, subjectDescriptionError, subjectDescriptionErrorText, subjectDescriptionHelp, subjectDescriptionLabel, subjectDescriptionPlaceholder, subjectDescriptionSoloText, type SubjectDescriptionError } from "@/lib/subject-description";
import { useActionLock } from "@/lib/use-action-lock";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { PremiumRequestForm } from "./premium-form";

// フォーム添削の依頼を送る。支払いのある環境では誰でも申し込める（招待コードのゲートは外した。本体 #569）。
// 依頼するコーチは選手が選ぶ（運営からの割り当てはしない）。料金はどのコーチでも同じ。
// 送る前に最終確認（内容・回答期限・お支払い／総額・キャンセルと戻り／返金の条件）を出し、
// 動画は選んだ時点で上げ始め、相談内容の入力中に並行して進める。確定後はその結果で申し込む。
// Stripe の鍵がない検証用の環境では、支払いなしのデモ版（招待コードを入れた人だけ）。
// 未ログインでもフォームを最後まで入力でき、ログインは送信の直前にだけ求める（本体 #1182）。
// ゲストが読むのは指名候補と目安（どちらも公開の範囲）だけで、入力はこの端末の下書きにだけ残す。

// ¥500クーポンの額面（選択肢の名前に出す額。英語表示ではドルに換算して出す、本体 #1085 補足2）。
const couponFaceYen = 500;
const maxBytes = 100 * 1024 * 1024;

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

// 選手情報（任意）の上限と入力例（本体 #1013 補足）。サーバーの上限と同じ。
const athleteInfoLimits: Record<ReviewAthleteInfoKey, number> = { focus_note: 300, pb: 100, goal_time: 100, wind_speed: 50, body_condition: 300 };
function athleteInfoPlaceholder(key: ReviewAthleteInfoKey): string {
  switch (key) {
    case "focus_note": return L("例：接地で地面を押すこと");
    case "pb": return L("例：11秒20（2025年）");
    case "goal_time": return L("例：10秒台");
    case "wind_speed": return L("例：+1.2、向かい風で強い");
    case "body_condition": return L("例：前日に脚が張っていた");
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

function StandardRequestPage() {
  const { session, token, loading, profile } = useAuth();
  const router = useRouter();
  // 未ログイン（ゲスト）。認証の判定中はゲストにしない（ログイン済みの人にログインボタンが一瞬見えないように）。
  const guest = !loading && !session;
  const [me, setMe] = useState<CoachingMe | null>(null);
  const [loadError, setLoadError] = useState("");
  const tier = "coach";
  const [event, setEvent] = useState<CoachEvent>(reviewEvents[0]);
  const [question, setQuestion] = useState("");
  const [athleteInfo, setAthleteInfo] = useState<ReviewAthleteInfo>({});
  const [athleteInfoContact, setAthleteInfoContact] = useState<ReviewAthleteInfoKey | null>(null);
  // 動画の中でどの選手か（必須・本体 #1175）。誤りは欄の下に出す。
  const [subjectDescription, setSubjectDescription] = useState("");
  const [subjectError, setSubjectError] = useState<SubjectDescriptionError>(null);
  const [referralCode, setReferralCode] = useState("");
  const [referralWarning, setReferralWarning] = useState<ReferralWarning>(false);
  const [contactBlocked, setContactBlocked] = useState(false);
  const guard = useSolicitationGuard();
  const [file, setFile] = useState<File | null>(null);
  const [error, setError] = useState("");
  // 18歳未満の購入のたびの宣言。毎回チェックなしから始める。
  const declaration = useMinorDeclaration();
  const declared = declaration.checked;
  const [upload, setUpload] = useState<CloudinaryUploadProgress | null>(null);
  const [uploadPhase, setUploadPhase] = useState<"upload" | "saving">("upload");
  const [estimate, setEstimate] = useState<ReviewEstimate | null>(null);
  const [ticketSummary, setTicketSummary] = useState<TicketSummary | null>(null);
  // coupon は ¥500 クーポンを使ってカードで差額を払う（本体 #1031）。チケットとは併用できない。
  const [method, setMethod] = useState<ReviewPayMethod | "tickets" | "coupon">("card");
  // チケットの内訳（通常／無料。本体 #687）。種別が分からない古い API では null のまま（従来どおり自動）。
  const [ticketKind, setTicketKind] = useState<TicketKind | null>(null);
  const { pending, acquire, release } = useActionLock();
  const [coaches, setCoaches] = useState<ReviewCoachOption[]>([]);
  const [coachID, setCoachID] = useState("");
  const [coachesLoading, setCoachesLoading] = useState(true);
  const [coachesError, setCoachesError] = useState("");
  // コーチ詳細からの指定（?coach=）。受付中なら初期選択し、受付中でなければ明示を出す（指定は捨てない）。
  const [coachNotice, setCoachNotice] = useState("");
  const appliedCoachRef = useRef("");
  const coach = coaches.find((c) => c.id === coachID);
  // 料金は選んだコーチのいま有効な価格（本体 #1052）。コーチを選ぶ前・古い API では共通の価格。
  const totalPrice = coach?.price_yen ?? estimate?.price_yen ?? reviewPriceYen;
  // 使えるクーポンがある人にだけ、クーポンの選択肢を出す（本体 #1031）。
  const couponsLeft = couponCount(ticketSummary);
  const couponsUsable = couponsLeft >= 1;
  const couponYen = method === "coupon" ? Math.min(ticketSummary?.coupons?.amount_yen ?? 500, totalPrice) : 0;
  const cashPrice = method === "tickets" ? 0 : couponCashPrice(totalPrice, couponYen);
  // チケットが1枚（添削1回分）以上残っている人にだけ、チケットで払う選択肢を出す（販売は終了。発行済みの分だけ）。
  const ticketsUsable = (ticketSummary?.balance.available ?? 0) >= 1;
  const kindCounts = ticketKindCounts(ticketSummary);
  const chosenKind = method === "tickets" ? ticketKind : null;
  const chosenExpiry = ticketExpiryFor(ticketSummary, chosenKind);
  const cashPayment = !!estimate?.payments && cashPrice > 0;
  // 未成年（の可能性がある人）が自分で払うときだけ、宣言のチェックを出して必須にする（本体 #1045）。
  const needsDeclaration = cashPayment && purchaseNoticeShown(profile);
  // 申し込めるか。古い API（review_open を返さない）では、これまでどおり招待コードの有無で見る。
  const reviewOpen = !!(me?.review_open ?? me?.demo);
  // 候補と目安を読むか。ゲストは受付の判定（/v1/me/coaching）を待たずに読む（デモ環境でも候補を見せる）。
  const fetchReady = guest || (!!token && reviewOpen);
  // 下書き（本体 #1182）。復元を試すまでは書かない（空の初期値で上書きしないため）。
  const [draftChecked, setDraftChecked] = useState(false);
  const draftRestoredRef = useRef(false);
  const draftEventRef = useRef<CoachEvent | null>(null);
  // 復元した下書きの動画のファイル名。動画は残せないので、選び直すまで案内を出す。
  const [restoredVideo, setRestoredVideo] = useState<{ name: string | null } | null>(null);
  // 最終確認を出しているか。お金かチケットが動く申込みだけ確認を挟む（デモ版はそのまま送る）。
  const [confirming, setConfirming] = useState(false);
  const needsConfirm = cashPayment || method === "tickets" || method === "coupon";
  // 紹介IDは、定価で払う申込みにだけ入れられる（クーポンを使った申込みは紹介の対象外）。
  const referralEligible = cashPayment && method !== "coupon";
  // 選んだ動画のアップロード結果。File と紐付けて持ち、選び直し・離脱時は古い通信を止める。
  const preparedVideoUpload = useRef<PreparedVideoUpload | null>(null);
  const fileSelection = useRef(0);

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
        if (preparedVideoUpload.current === job) setUpload(null);
        return payload;
      }).catch((err: unknown) => {
        job.status = "failed";
        if (preparedVideoUpload.current === job) {
          setUpload(null);
          if (!isAbortError(err)) {
            setError(apiErrorText(err, err instanceof Error ? err.message : L("アップロードに失敗しました")));
          }
        }
        throw err;
      }),
    };
    preparedVideoUpload.current = job;
    setUploadPhase("upload");
    setUpload({ loaded: 0, total: video.size, percent: 0 });
    void job.promise.catch(() => undefined);
    return job;
  }

  // 下書きの復元（本体 #1182）。読み取りはログイン後も行う（ゲストで書いた分をログイン後に戻すため）。
  // コーチは URL の ?coach= があればそちらが正（選び直して戻ったケース）。ほかの欄は下書きが正。
  // 未成年の宣言は下書きに無いので、毎回チェックなしから始まる。
  useEffect(() => {
    const draft = loadReviewDraft();
    /* eslint-disable react-hooks/set-state-in-effect -- 端末の保存は表示後にしか読めない。 */
    if (draft) {
      draftRestoredRef.current = true;
      draftEventRef.current = draft.event;
      setEvent(draft.event);
      setQuestion(draft.question);
      setSubjectDescription(draft.subjectDescription);
      setAthleteInfo(draft.athleteInfo);
      setMethod(draft.method);
      setRestoredVideo({ name: draft.videoName });
      const requested = new URLSearchParams(window.location.search).get("coach")?.trim() ?? "";
      if (!requested && draft.coachID) setCoachID(draft.coachID);
    }
    setDraftChecked(true);
    /* eslint-enable react-hooks/set-state-in-effect */
  }, []);

  // 下書きの保存は未ログインの間だけ、入力が変わるたびに行う（ログインボタンは通常のリンクなので押下時に頼らない）。
  const draftVideoName = file?.name ?? restoredVideo?.name ?? null;
  useEffect(() => {
    if (!draftChecked || !guest) return;
    saveReviewDraft({ event, coachID, question, subjectDescription, athleteInfo, method: method === "tickets" || method === "coupon" ? method : "card", videoName: draftVideoName });
  }, [draftChecked, guest, event, coachID, question, subjectDescription, athleteInfo, method, draftVideoName]);

  useEffect(() => {
    if (!fetchReady) return;
    let cancelled = false;
    // ゲストはトークンなしで読む（公開の範囲。本体 #1182）。
    apiFetch<{ coaches: ReviewCoachOption[] }>(`/v1/coaching/nominees?event=${encodeURIComponent(event)}`, { token })
      .then((data) => { if (!cancelled) setCoaches(data.coaches); })
      .catch(() => { if (!cancelled) setCoachesError(L("コーチの一覧を読み込めませんでした。ページを開き直してください。")); })
      .finally(() => { if (!cancelled) setCoachesLoading(false); });
    return () => { cancelled = true; };
  }, [event, token, fetchReady]);

  // コーチ詳細からの ?coach= の引き継ぎ。受付中（いずれかの担当種目で nominees に含まれる）なら
  // そのコーチを初期選択し、初期の種目はコーチの担当種目の並び順を優先する。
  // 受付中でない場合は明示を出し、他のコーチを選べる状態にする。coach 指定なしの従来動作は変えない。
  useEffect(() => {
    const requested = new URLSearchParams(window.location.search).get("coach")?.trim() ?? "";
    if (!draftChecked || !fetchReady || !requested || appliedCoachRef.current === requested) return;
    let cancelled = false;
    void (async () => {
      const lists = await Promise.all(reviewEvents.map(async (reviewEvent) => {
        try {
          const data = await apiFetch<{ coaches: ReviewCoachOption[] }>(`/v1/coaching/nominees?event=${encodeURIComponent(reviewEvent)}`, { token });
          return { event: reviewEvent, coaches: data.coaches as ReviewCoachOption[] | null };
        } catch {
          // 取得に失敗した種目は判定に使わない。全種目で失敗したら何もしない。
          return { event: reviewEvent, coaches: null as ReviewCoachOption[] | null };
        }
      }));
      if (cancelled) return;
      if (lists.every(({ coaches: list }) => list === null)) return;
      appliedCoachRef.current = requested;
      const accepting = lists.filter(({ coaches: list }) => (list ?? []).some((c) => c.id === requested));
      if (accepting.length === 0) {
        setCoachNotice(L("このコーチは現在、スタンダードを受け付けていません"));
        return;
      }
      const record = accepting.flatMap(({ coaches: list }) => list ?? []).find((c) => c.id === requested);
      const acceptingEvents = new Set(accepting.map(({ event: reviewEvent }) => reviewEvent));
      // 下書きの種目は、このコーチが受け付けている種目なら下書きを優先する（本体 #1182）。
      const draftEvent = draftEventRef.current;
      const preferred = draftEvent && acceptingEvents.has(draftEvent)
        ? draftEvent
        : record?.events.find((e) => acceptingEvents.has(e)) ?? accepting[0].event;
      setEvent(preferred);
      setCoaches(lists.find(({ event: reviewEvent }) => reviewEvent === preferred)?.coaches ?? []);
      setCoachesLoading(false);
      setCoachesError("");
      setCoachID(requested);
      setCoachNotice("");
    })();
    return () => { cancelled = true; };
  }, [token, fetchReady, draftChecked]);

  // 種目切替時の整合：指定コーチが今の種目で受付中にいない（切替後など）ときも、
  // 送信を止めて枠なしの注意で分かるようにする（state を増やさず描画時に判定する）。
  const coachInactiveForEvent = !!coachID && !coachesLoading && !coachesError && !coaches.some((c) => c.id === coachID);
  const visibleCoachNotice = coachNotice || (coachInactiveForEvent ? L("このコーチは現在、スタンダードを受け付けていません") : "");

  async function loadMe() {
    try {
      setMe(await apiFetch<CoachingMe>("/v1/me/coaching", { token }));
    } catch {
      setLoadError(L("読み込みに失敗しました"));
    }
  }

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
    apiFetch<TicketSummary>("/v1/me/coaching/tickets", { token }).then((data) => {
      if (cancelled) return;
      setTicketSummary(data);
      // 下書きを復元したときは、復元した支払い方法が正（初期値で上書きしない。本体 #1182）。
      if (draftRestoredRef.current) return;
      // コーチ詳細の入口（?pay=card|normal|reward）を初期値にする。使えない種別なら使える側に直す（本体 #687）。
      const initial = initialReviewPayment(data, parseReviewPayParam(new URLSearchParams(window.location.search).get("pay")));
      setMethod(initial.method);
      setTicketKind(initial.kind);
    }).catch(() => { if (!cancelled) setTicketSummary(null); });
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
      return;
    }
    current?.controller.abort();
    preparedVideoUpload.current = null;
    setError("");
    setFile(null);
    setUpload(null);
    if (!picked) return;
    // 種別（MIME）が動画でないファイルは、長さを見る前に知らせる（本体 #1109）。
    if (!picked.type.startsWith("video/")) {
      setError(L("動画ファイルを選んでください"));
      return;
    }
    if (picked.size > maxBytes) {
      setError(L("100MB以内の動画にしてください"));
      return;
    }
    if (tooLong(await videoDuration(picked))) {
      if (selection !== fileSelection.current) return;
      setError(L("動画は{maxReviewSeconds}秒以内にしてください", { maxReviewSeconds }));
      return;
    }
    if (selection !== fileSelection.current) return;
    setFile(picked);
    setRestoredVideo(null);
    // 未ログインでは署名を取れないので、検証だけして持っておく（上げるのはログイン後の送信時。本体 #1182）。
    if (guest) return;
    startVideoUpload(picked);
  }

  // 入力を確かめて、最終確認を出す（確認のいらないデモ版はそのまま送る）。
  function onSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    // 動画の中でどの選手か（本体 #1175）。未入力・記号だけ・連絡先らしき文字列では確認へ進めない。
    const subjectProblem = subjectDescriptionError(subjectDescription);
    if (subjectProblem) {
      setError("");
      setSubjectError(subjectProblem);
      const input = e.currentTarget.elements.namedItem("subject_description");
      if (input instanceof HTMLElement) input.focus();
      return;
    }
    // 未ログインでは確認画面に入れない（送信ボタンは押せない。Enter での送信もここで止める。本体 #1182）。
    if (guest) return;
    if (looksLikeContact(question)) {
      setError("");
      setContactBlocked(true);
      const input = e.currentTarget.elements.namedItem("question");
      if (input instanceof HTMLTextAreaElement) input.focus();
      return;
    }
    const contactKey = reviewAthleteInfoKeys.find((key) => looksLikeContact(athleteInfo[key] ?? ""));
    if (contactKey) {
      setError("");
      setAthleteInfoContact(contactKey);
      const input = e.currentTarget.elements.namedItem(contactKey);
      if (input instanceof HTMLElement) input.focus();
      return;
    }
    if (!validate()) return;
    if (needsConfirm) { setConfirming(true); return; }
    void send();
  }

  function validate(): boolean {
    if (!estimate) { setError(L("料金と受付状況を確認してから送信してください。")); return false; }
    if (!coach) { setError(L("コーチを選んでください。")); return false; }
    if (subjectDescriptionError(subjectDescription)) { setError(L("動画の中でどの選手かを記入してください")); return false; }
    if (question.trim() && !guard.allow([question, subjectDescription, ...reviewAthleteInfoKeys.map((key) => athleteInfo[key] ?? "")].join("\n"))) return false;
    if (!question.trim()) {
      setError(L("相談内容を記入してください"));
      return false;
    }
    if (!file) {
      setError(L("動画を選んでください"));
      return false;
    }
    if (file.size > maxBytes) {
      setError(L("100MB以内の動画にしてください"));
      return false;
    }
    if (method === "tickets" && (ticketSummary?.balance.available ?? 0) < 1) {
      setError(L("チケットの残りがありません。別のお支払い方法を選んでください。"));
      return false;
    }
    if (method === "coupon" && !couponsUsable) {
      setError(L("使えるクーポンがありません。別のお支払い方法を選んでください。"));
      return false;
    }
    if (chosenKind && kindCounts && kindCounts[chosenKind] < 1) {
      setError(L("選んだチケットの残りがありません。別のお支払い方法を選んでください。"));
      return false;
    }
    if (needsDeclaration && !declared) {
      setError(L("購入前の注意事項を確認して、チェックを入れてください。"));
      return false;
    }
    setError("");
    return true;
  }

  async function send() {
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
      setUploadPhase("saving");
      const created = await apiFetch<ReviewRequest>("/v1/coaching/requests", {
        method: "POST",
        token,
        body: JSON.stringify({ tier, event, question: question.trim(), subject_description: subjectDescription.trim(), ...athleteInfoBody(athleteInfo), video_public_id: videoPublicID,
          method: method === "coupon" ? "card" : method, use_tickets: method === "tickets", use_coupon: method === "coupon", ticket_kind: chosenKind ?? undefined,
          referral_code: referralEligible ? referralCode : undefined, requested_coach_id: coach.id, ...declaration.body(needsDeclaration) }),
      });
      // 申込みができたら下書きは要らない（本体 #1182）。
      clearReviewDraft();
      if (created.checkout_url) {
        window.location.assign(created.checkout_url);
        return;
      }
      router.push(`/coaching/requests/${created.id}`);
    } catch (err) {
      setError(apiErrorText(err, err instanceof Error ? err.message : L("送信に失敗しました")));
      if (err instanceof ApiRequestError && ["ticket_kind_unavailable", "insufficient_tickets", "coupon_unavailable"].includes(err.code)) {
        // 残りを読み直す。選んだ種別は他に切り替えない（0枚の側は選べない表示になる）。
        try { setTicketSummary(await apiFetch<TicketSummary>("/v1/me/coaching/tickets", { token })); } catch { /* 元のエラーを表示する。 */ }
      }
      if (err instanceof ApiRequestError && ["nomination_changed", "validation_error"].includes(err.code)) {
        try { const data = await apiFetch<{ coaches: ReviewCoachOption[] }>(`/v1/coaching/nominees?event=${encodeURIComponent(event)}`, { token }); setCoaches(data.coaches); } catch { /* 元のエラーを表示して再読込を促す。 */ }
      }
      setUpload(null);
      setConfirming(false);
      release();
    }
  }

  // ゲストは /v1/me/coaching を読まないので、その結果を待たずにフォームを出す。
  if (loading || (!guest && !me && !loadError)) {
    return <PageLoading screen label={L("読み込み中...")} />;
  }
  if (!guest && !me) {
    return <p className="text-sm text-red-400">{loadError}</p>;
  }

  return (
    <div className="mx-auto max-w-md space-y-6">
      <div className="space-y-2">
        {!estimate || estimate.payments ? null : (
          <p className="inline-flex rounded-full border border-blue-400/40 bg-blue-500/15 px-2.5 py-0.5 text-xs font-semibold text-blue-300">{L("デモ版")}</p>
        )}
        <h1 className="text-2xl font-bold">{L("フォーム添削や競技に関する悩み")}</h1>
      </div>

      {!reviewOpen && !guest ? (
        <DemoCodeForm
          intro={L("スタンダードは準備中です。いまはデモ版として、運営から招待コードを受け取った人だけが使えます。")}
          token={token}
          onJoined={() => void loadMe()}
        />
      ) : confirming ? (
        <div className="space-y-3">
          <PurchaseConfirm
            rows={reviewConfirmRows({ method: method === "coupon" ? "card" : method, priceYen: totalPrice, couponYen, hasVideo: !!file, question, subjectDescription, eventLabel: coachEventLabels[event], videoFileName: file?.name ?? null, videoFileSizeBytes: file?.size ?? null, coachName: coach?.nickname ?? undefined, nextExpiry: chosenExpiry ? { expires_at: chosenExpiry } : null, ticketKind: chosenKind, athleteInfo, offerTitles: coach ? offerTitles(coachOfferExtrasHidden ? undefined : coach.offer_items) : undefined })}
            confirmLabel={chosenKind === "reward" ? L("確定して無料チケット1枚で送る") : method === "tickets" ? L("確定してチケット1枚で送る") : method === "coupon" && !cashPayment ? L("確定してクーポンで送る") : L("確定してお支払いへ")}
            onConfirm={() => void send()}
            onBack={() => { setConfirming(false); setError(""); }}
            pending={pending}
            pendingLabel={cashPayment ? L("お支払い画面へ移動しています") : undefined}
          >
            {referralEligible ? <ReferralInput token={token} code={referralCode} warning={referralWarning} disabled={pending}
              onChange={(code) => { setReferralCode(code); setReferralWarning(false); }} /> : null}
            <Link href="/legal/commerce" className="inline-block text-xs text-slate-200 underline">
              {L("特定商取引法に基づく表記")}
            </Link>
            {method === "tickets" ? (
              <p className="text-xs text-slate-300">{L("当社・コーチ都合で受けられなかった場合の返金は、利用規約第6条のとおりです。")}</p>
            ) : null}
          </PurchaseConfirm>
          {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
        </div>
      ) : (
        <form onSubmit={onSubmit} className="space-y-5">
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

          <label className="block space-y-1 text-sm">
            <span className="font-semibold">{L("動画（{maxReviewSeconds}秒まで）", { maxReviewSeconds })}</span>
            <input
              className="block w-full text-sm text-slate-300 file:mr-3 file:rounded-full file:border-0 file:bg-white/15 file:px-3 file:py-2 file:text-sm file:font-semibold file:text-slate-100"
              type="file"
              accept="video/mp4,video/quicktime,video/webm"
              onChange={(e) => void onPickFile(e.target.files?.[0] ?? null)}
              disabled={pending}
            />
          </label>
          {restoredVideo && !file ? (
            <p role="note" data-testid="review-draft-video-notice" className="text-sm text-amber-200">
              {restoredVideo.name
                ? L("動画（{fileName}）は保存されません。もう一度選んでください。", { fileName: restoredVideo.name })
                : L("動画は保存されません。もう一度選んでください。")}
            </p>
          ) : null}

          {upload ? (
            <UploadProgress noun="動画" phase={uploadPhase} progress={upload} fileName={file?.name} fileSize={file?.size} />
          ) : null}

          {/* 動画の中でどの選手か（必須・本体 #1175）。動画の直後・相談内容の前に独立して置く（「選手情報（任意）」には入れない）。 */}
          <div className="space-y-2 text-sm">
            <label htmlFor="review-subject-description" className="block font-semibold">
              {subjectDescriptionLabel()}<span className="ml-1 text-xs font-normal text-red-300">{L("必須")}</span>
            </label>
            <span id="review-subject-description-help" className="block text-xs text-slate-300">{subjectDescriptionHelp()}</span>
            <Input
              id="review-subject-description"
              name="subject_description"
              value={subjectDescription}
              onChange={(e) => { setSubjectDescription(e.target.value); setSubjectError(null); }}
              placeholder={subjectDescriptionPlaceholder()}
              maxLength={maxSubjectDescriptionChars}
              aria-required
              aria-invalid={subjectError ? true : undefined}
              aria-describedby={subjectError ? "review-subject-description-help review-subject-description-error" : "review-subject-description-help"}
              disabled={pending}
            />
            <button type="button" onClick={() => { setSubjectDescription(subjectDescriptionSoloText()); setSubjectError(null); }} className={chip(subjectDescription === subjectDescriptionSoloText())} disabled={pending}>
              {subjectDescriptionSoloText()}
            </button>
            {subjectError ? (
              <span id="review-subject-description-error" role="alert" className="block text-sm text-red-400">{subjectDescriptionErrorText(subjectError)}</span>
            ) : null}
          </div>

          {visibleCoachNotice ? <p role="note" className="text-sm text-amber-200">{visibleCoachNotice}</p> : null}
          {coachesError ? <p role="alert" className="text-sm text-red-400">{coachesError}</p> : null}
          {!coachID ? <p className="text-sm"><Link href="/coaching" className="text-blue-300 underline">{L("コーチ一覧")}</Link></p> : null}
          <div className="space-y-2 text-sm">
            <label htmlFor="review-question" className="block font-semibold">{L("相談内容")}</label>
            {!contactBlocked && guard.warning}
            <Textarea
              id="review-question"
              name="question"
              value={question}
              onChange={(e) => { setQuestion(e.target.value); setContactBlocked(false); }}
              aria-invalid={contactBlocked || undefined}
              aria-describedby={contactBlocked ? "review-question-contact-error" : undefined}
              rows={4}
              maxLength={1000}
              required
              disabled={pending}
            />
            {contactBlocked ? (
              <span id="review-question-contact-error" role="alert" className="block text-sm text-red-400">
                {L("外部の連絡先（URL・メール・SNS IDなど）は送れません。")}
              </span>
            ) : null}
            <span className="block text-xs text-slate-300">{L("{length}/1000文字", { length: question.length })}</span>
            {/* 差し戻し（内容確認）があり得ることの事前の見通し（本体 #1178）。注意書きではなく地の文で常時出す。 */}
            <p data-testid="review-info-request-notice" className="text-xs text-slate-300">{L("動画や相談内容だけでは分からない点がある場合、コーチから内容確認の質問が届くことがあります。届いたら24時間以内に答えると、その内容で添削が進みます。期限を過ぎると依頼は終了します。")}</p>
          </div>

          {/* 選手情報（任意・本体 #1013 補足）。コーチが回答の型に沿って答えやすくするため。 */}
          <fieldset className="space-y-3 text-sm">
            <legend className="font-semibold">{L("選手情報（任意）")}</legend>
            {reviewAthleteInfoKeys.map((key) => (
              <label key={key} className="block space-y-1">
                <span className="block text-xs font-semibold text-slate-300">{reviewAthleteInfoLabel(key)}</span>
                {/* 「意識していること」（本体 #1093）だけ、何を書く欄かの補助文を添える。 */}
                {key === "focus_note" ? (
                  <span id="review-focus-note-help" className="block text-xs text-slate-400">{L("いま意識して取り組んでいること")}</span>
                ) : null}
                {reviewAthleteInfoMultilineKeys.includes(key) ? (
                  <Textarea
                    name={key}
                    rows={2}
                    aria-describedby={key === "focus_note" ? "review-focus-note-help" : undefined}
                    value={athleteInfo[key] ?? ""}
                    onChange={(e) => { setAthleteInfo({ ...athleteInfo, [key]: e.target.value }); setAthleteInfoContact(null); }}
                    placeholder={athleteInfoPlaceholder(key)}
                    maxLength={athleteInfoLimits[key]}
                    aria-invalid={athleteInfoContact === key || undefined}
                    disabled={pending}
                  />
                ) : (
                  <Input
                    name={key}
                    value={athleteInfo[key] ?? ""}
                    onChange={(e) => { setAthleteInfo({ ...athleteInfo, [key]: e.target.value }); setAthleteInfoContact(null); }}
                    placeholder={athleteInfoPlaceholder(key)}
                    maxLength={athleteInfoLimits[key]}
                    aria-invalid={athleteInfoContact === key || undefined}
                    disabled={pending}
                  />
                )}
                {athleteInfoContact === key ? (
                  <span role="alert" className="block text-sm text-red-400">{L("外部の連絡先（URL・メール・SNS IDなど）は送れません。")}</span>
                ) : null}
              </label>
            ))}
          </fieldset>

          {error ? <p className="text-sm text-red-400">{error}</p> : null}
          {!estimate ? <p role="status" className="text-sm text-slate-300">{L("料金と受付状況を確認しています。表示されない場合はページを開き直してください。")}</p> : null}
          {estimate?.payments || ticketsUsable || couponsUsable ? (
            <fieldset disabled={pending} className="space-y-2">
              <legend className="text-sm font-semibold">{L("お支払い方法")}</legend>
              <div className="flex flex-wrap gap-2">
                <button type="button" aria-pressed={method === "card"} onClick={() => setMethod("card")} className={chip(method === "card")}>
                  {L("{v0}／回", { v0: formatDisplayPrice(totalPrice) })}
                </button>
                {couponsUsable ? (
                  <button type="button" aria-pressed={method === "coupon"} onClick={() => setMethod("coupon")} className={chip(method === "coupon")}>
                    {L("¥{v0}クーポン（残り {n} 枚）", { v0: displayPriceAmount(couponFaceYen), n: couponsLeft })}
                  </button>
                ) : null}
                {ticketsUsable ? (
                  <button type="button" aria-pressed={method === "tickets"} onClick={() => setMethod("tickets")} className={chip(method === "tickets")}>
                    {L("チケット（残り {n} 枚）", { n: ticketSummary?.balance.available ?? 0 })}
                  </button>
                ) : null}
              </div>
              {method === "card" ? (
                <p className="text-xs text-slate-300">{reviewPayMethodLabels.card}</p>
              ) : null}
              {method === "coupon" && couponsUsable ? (
                <div className="space-y-1 text-sm" aria-label={L("クーポンの内訳")}>
                  <p>{L("価格 {price} − クーポン {coupon} ＝ お支払い {pay}", { price: formatDisplayPrice(totalPrice), coupon: formatDisplayPrice(couponYen), pay: formatDisplayPrice(cashPrice) })}</p>
                  {ticketSummary?.coupons?.next_expires_at ? <p className="text-xs text-slate-300">{L("使うクーポンの有効期限：{v0}", { v0: formatDateTime(ticketSummary.coupons.next_expires_at) })}</p> : null}
                  <p className="text-xs text-slate-300">{cashPrice > 0 ? reviewPayMethodLabels.card : L("クーポンで全額を払うので、このあとのお支払いはありません。")}</p>
                </div>
              ) : null}
              {method === "tickets" && ticketsUsable && ticketSummary ? (
                <div className="space-y-2 text-sm">
                  {kindCounts ? (
                    <div className="flex flex-wrap gap-2" role="group" aria-label={L("使うチケット")}>
                      {(["normal", "reward"] as const).map((kind) => {
                        const left = kindCounts[kind];
                        const rewardExpiry = ticketSummary.balance_by_kind?.reward.next_expires_at;
                        const label = kind === "normal"
                          ? L("通常チケット（残り {n} 枚）", { n: left })
                          : left >= 1 && rewardExpiry
                            ? L("無料チケット（残り {n} 枚・いちばん早い有効期限 {expiry}）", { n: left, expiry: formatDateTime(rewardExpiry) })
                            : L("無料チケット（残り {n} 枚）", { n: left });
                        return (
                          <button key={kind} type="button" aria-pressed={ticketKind === kind} disabled={left < 1} onClick={() => setTicketKind(kind)}
                            className={`${chip(ticketKind === kind)} disabled:cursor-not-allowed disabled:opacity-50`}>
                            {label}
                          </button>
                        );
                      })}
                    </div>
                  ) : null}
                  <TicketBalance summary={ticketSummary} />
                  <p className="text-xs text-slate-300">{L("スタンダード1件はチケット1枚です。")}</p>
                  <Link href="/me/coaching/tickets" className="flex min-h-12 items-center justify-between gap-3 rounded-xl border border-white/20 bg-white/10 px-4 py-3 text-sm font-semibold text-slate-100 transition hover:border-blue-400/50 hover:bg-white/15 active:scale-[0.98]">
                    {L("チケット・クーポン")}<ArrowRight className="size-4 text-blue-300" aria-hidden />
                  </Link>
                </div>
              ) : null}
            </fieldset>
          ) : (
            <p className="text-xs text-slate-300">{L("デモ版のため料金はかかりません。目安までに返ってこなかった依頼は期限切れになります。")}</p>
          )}
          {estimate ? (
            <p className="text-sm text-slate-100">
              {L("申し込みが確定してから24時間以内に回答が来ます。")}
            </p>
          ) : null}
          {coachID ? <p className="text-xs text-slate-300">{L("期限までに回答が届かなかった場合は、お支払いを取り消すか全額を返金します。割引クーポンは返還します。")}</p> : null}
          {needsDeclaration ? <MinorPurchaseDeclaration checked={declared} onChange={declaration.setChecked} onShown={declaration.markShown} disabled={pending} /> : null}
          {guest ? (
            <>
              <p role="status" data-testid="review-guest-login-notice" className="text-sm text-slate-200">
                {L("送信にはログインが必要です。入力した内容はこの端末に保存され、ログイン後に続きから入力できます。動画だけ、ログイン後に選び直してください。")}
              </p>
              {/* ログイン後はクエリ（coach・pay・plan）ごと、このフォームに戻る。 */}
              <Link href={loginPathFrom(window.location)} data-testid="review-guest-login"
                className="inline-flex w-full items-center justify-center rounded-full bg-[#0d3d8f] px-4.5 py-2 text-sm font-semibold text-pure-white shadow-xs transition-all duration-150 hover:bg-[#0a49c2] active:scale-[0.98] active:bg-[#0c2654] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-blue-500">
                {L("ログイン／新規登録")}
              </Link>
            </>
          ) : null}
          <Button type="submit" className="w-full bg-[#0d3d8f] hover:bg-[#0a49c2] active:bg-[#0c2654]" disabled={pending || guest || !estimate || !coach || (needsDeclaration && !declared)}>
            {pending ? L("送っています") : needsConfirm ? L("申込み内容を確認する") : L("送る")}
          </Button>
          {!pending && estimate && !coach ? (
            <div role="status" className="space-y-1 text-xs text-slate-300">
              <p>{L("コーチを選んでください。")}</p>
            </div>
          ) : null}
        </form>
      )}
    </div>
  );
}
