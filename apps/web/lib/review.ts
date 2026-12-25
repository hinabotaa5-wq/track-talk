import { L } from "@/lib/i18n";
import type { ClarifyReason, CoachEvent, HelpfulAnswer, ReviewFocus, ReviewInfoReason, ReviewPayMethod, ReviewRequest, ReviewStatus } from "./types";

// 添削を受け付ける種目。いまは100m・200m・400m（API の reviewEvents と同じ種目・同じ並びにする）。
export const reviewEvents: CoachEvent[] = ["100m", "200m", "400m"];

// 以前の依頼で選ばれた項目の表示名。
const reviewFocusLabels: Record<ReviewFocus, string> = {
  get start() { return L("スタート"); },
  get acceleration() { return L("加速"); },
  get "top-speed"() { return L("トップスピード"); },
  get takeoff() { return L("踏切"); },
  get arm() { return L("腕振り"); },
  get contact() { return L("接地"); },
  get rhythm() { return L("リズム"); },
  get other() { return L("その他"); },
};

export function reviewQuestionText(request: Pick<ReviewRequest, "question" | "focus">) {
  return request.question || request.focus.map((focus) => reviewFocusLabels[focus]).join(L("、"));
}

export const reviewStatusLabels: Record<ReviewStatus, string> = {
  get awaiting_payment() { return L("お支払い待ち"); },
  get queued() { return L("コーチを探しています"); },
  get offered() { return L("コーチを探しています"); },
  get in_review() { return L("添削中"); },
  get needs_info() { return L("コーチが内容の確認を求めています"); },
  get returned() { return L("回答済み"); },
  get clarifying() { return L("補足を待っています"); },
  get expired() { return L("期限切れ"); },
};

// コーチ画面の状態名（本体 #2286）。選手向けの reviewStatusLabels と違い、
// Start（添削をはじめる）前は「未開始」と出し、進行中に見せない。
export function coachReviewStatusLabel(request: Pick<ReviewRequest, "status" | "started_at">): string {
  if (request.status === "in_review" && !request.started_at) return L("未開始");
  if (request.status === "needs_info") return L("差し戻し中");
  if (request.status === "clarifying") return L("補足回答待ち");
  return reviewStatusLabels[request.status];
}

export const reviewPayMethodLabels: Record<ReviewPayMethod, string> = {
  get card() { return L("カード・Apple Pay・Google Pay（対応環境のみ）"); },
  paypay: "PayPay",
};

// 動画添削とその追加相談で今使える支払い方法。API の reviewPaymentMethods（apps/api/internal/httpx/coaching_payment.go）と揃える。
// 当面はカード（Apple Pay・Google Pay を含む）のみ。PayPay を使えるようにするときは、ここに "paypay" を足すと
// 購入画面の案内（reviewPayNotice）が消える。特商法の支払方法（app/legal/commerce）も合わせて直す。
// reviewPayMethodLabels は、過去の支払いの表示に使うので PayPay も残す。
export const availableReviewPayMethods: ReviewPayMethod[] = ["card"];

// PayPay が使えるようになるまで、動画添削・追加相談の購入画面に出す案内。
export const reviewPayNotice: string | null = availableReviewPayMethods.includes("paypay")
  ? null
  : "現在、お支払いはクレジットカードのみとなります。PayPayでのお支払いにも対応予定です（時期は未定です）。対応が整い次第、この画面でご案内します。";

// 確認質問への補足（本体 #1181、#1883 で新規質問は廃止し既存分のみ）。上限は API と同じ。
export const reviewClarificationMaxChars = 1000;

// 廃止前（〜2026-11-13）の確認質問の理由。過去のデータの表示にだけ使う。
// 本体 #1181 で復活した確認質問は自由記述だけで、理由は送らない。
export const clarifyReasonLabels: Record<ClarifyReason, string> = {
  get term() { return L("用語がわからない"); },
  get drill() { return L("ドリルのやり方がわからない"); },
  get fix() { return L("直す点の意味がわからない"); },
  get other() { return L("その他"); },
};

// 返却前の「内容確認のための差し戻し」の種類（任意）。並びは API と同じ。
export const reviewInfoReasonLabels: Record<ReviewInfoReason, string> = {
  get focus() { return L("見てほしいポイントが分からない"); },
  get scene() { return L("動画のどの場面か分からない"); },
  get goal() { return L("目標・現状が分からない"); },
  get mismatch() { return L("動画と説明が食い違っている"); },
  get other() { return L("その他"); },
};

// 差し戻しの質問の最短の長さ（サーバーと同じ。空白と記号は数えない）。
export const minInfoRequestChars = 15;

// 引受後の辞退でコーチが添えられる理由の長さ（サーバーと同じ）。
export const maxWithdrawReasonChars = 200;

export const helpfulLabels: Record<HelpfulAnswer, string> = {
  get yes() { return L("役に立った"); },
  get some() { return L("少し"); },
  get no() { return L("役に立たなかった"); },
};

// 返答の1項目の上限（サーバーと同じ）。追加項目・見どころ・任意欄は300字。
export const maxResponseChars = 300;
// スタンダード4項目の上限（本体 #1924）。英語の下限が300字では届かないため1000字。
export const maxStandardResponseChars = 1000;

// 添削の動画は60秒まで。誤差はサーバー（cloudinary.go の coachingSecondsSlop）と同じ0.5秒まで許す。
export const maxReviewSeconds = 60;
const secondsSlop = 0.5;
const videoDurationTimeoutMs = 10_000;

// videoDuration は、選んだ動画の長さ（秒）を読む。読めなければ null。
export function videoDuration(file: File): Promise<number | null> {
  return new Promise((resolve) => {
    const url = URL.createObjectURL(file);
    const video = document.createElement("video");
    video.preload = "metadata";
    // 読めない形式でメタデータも失敗も来ないと待ち続けて画面が固まるので、一定時間で諦める。
    const timer = window.setTimeout(() => done(null), videoDurationTimeoutMs);
    const done = (value: number | null) => {
      window.clearTimeout(timer);
      video.onloadedmetadata = null;
      video.onerror = null;
      video.removeAttribute("src");
      video.load();
      URL.revokeObjectURL(url);
      resolve(value);
    };
    video.onloadedmetadata = () => done(Number.isFinite(video.duration) ? video.duration : null);
    video.onerror = () => done(null);
    video.src = url;
  });
}

export function tooLong(seconds: number | null) {
  return seconds !== null && seconds > maxReviewSeconds + secondsSlop;
}

// 申込み動画の容量上限（本体 #2089）。長さ上限とは別に判定し、
// どちらに引っかかったか分かる表示にするために両方を返す。
export const maxVideoBytes = 100 * 1024 * 1024;

export type VideoLimitProblem = "duration" | "size";

export function videoLimitProblems(file: Pick<File, "size">, seconds: number | null): VideoLimitProblem[] {
  const problems: VideoLimitProblem[] = [];
  if (tooLong(seconds)) problems.push("duration");
  if (file.size > maxVideoBytes) problems.push("size");
  return problems;
}

// 制限に引っかかった理由の文言。長さと容量の両方を超えたら両方出す（本体 #2089）。
export function videoLimitProblemText(problems: readonly VideoLimitProblem[]): string {
  return problems
    .map((problem) => problem === "duration"
      ? L("動画は{maxReviewSeconds}秒以内にしてください", { maxReviewSeconds })
      : L("100MB以内の動画にしてください"))
    .join(" ");
}

// 受け付ける動画形式（サーバーの Cloudinary プリセット mov,mp4,webm と同じ。本体 #2280）。
// avi 等はアップロード後に弾かれて理由が見えなくなるため、選んだ時点で知らせる。
// 種別（MIME）が空の環境では拡張子で判定する。
const supportedVideoTypes = new Set(["video/mp4", "video/quicktime", "video/webm"]);

export function isSupportedVideoFile(file: Pick<File, "name" | "type">): boolean {
  if (file.type) return supportedVideoTypes.has(file.type);
  return /\.(mp4|mov|webm)$/i.test(file.name);
}

// 同じ動画ファイルかどうか（本体 #2089）。同じ File を選び直した場合と、
// 名前・容量・更新時刻・種別がすべて同じファイルを別グループに入れた場合を同じとみなす。
export function sameVideoFile(a: File, b: File): boolean {
  return a === b || (a.name === b.name && a.size === b.size && a.lastModified === b.lastModified && a.type === b.type);
}

export function reviewVideosPurgedNote() {
  return L("動画は削除済みです。回答の文章は引き続き見られます。動画は復元できません。");
}
