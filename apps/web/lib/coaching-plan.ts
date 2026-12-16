import { currentLocale, L } from "@/lib/i18n";
import { formatDateTime, formatDisplayPrice, formatYen } from "./format";
import type {
  CoachingContract,
  CoachingContractStatus,
  CoachingPlan,
  CoachingPlanKind,
  CoachingServiceType,
  PlanIncludes,
  PlanMenuUpdates,
  PlanReplyFormat,
} from "./types";

// パーソナル指導のプランの表示と入力のきまり。API（coaching_plan.go）の値と合わせる。

const coachingServiceLabels: Record<CoachingServiceType, string> = {
  get video_review() { return L("スタンダード"); },
  get competition_support() { return L("1ヶ月プラン"); },
  get in_person() { return L("対面プラン"); },
};

function serviceLabel(service: CoachingServiceType | null | undefined): string {
  return service ? coachingServiceLabels[service] : L("従来の継続プラン");
}

export const planKindLabels: Record<CoachingPlanKind, string> = {
  get period() { return L("期間プラン"); },
  get single() { return L("単発"); },
  get trial() { return L("お試し"); },
};

// これを超える値段は、保存する前に打ち間違いでないか確かめる。
export const highPlanPriceYen = 30000;

export function planDurationLabel(kind: CoachingPlanKind, days: number): string {
  if (kind === "single" || kind === "trial") return L("{days}日以内", { days });
  if (days === 14) return L("2週間");
  if (days === 30) return L("1か月");
  return L("{days}日", { days });
}

// 選手向けの金額は英語表示でドル概算、コーチ向けは円の確定額（英語化残件）。
// 日本語表示ではどちらも円で同じ。
export function planPriceText(yen: number, forAthlete: boolean): string {
  return forAthlete ? formatDisplayPrice(yen) : formatYen(yen);
}

export function planSummary(plan: Pick<CoachingPlan, "kind" | "duration_days" | "price_yen">, forAthlete = false): string {
  return `${planKindLabels[plan.kind]} · ${planDurationLabel(plan.kind, plan.duration_days)} · ${planPriceText(plan.price_yen, forAthlete)}`;
}

// プランの題名・説明はコーチが書いた文で英訳経路が無い。英語表示で日本語の
// 原文をそのまま出さず、題名は一般名にし説明は出さない（R-15 と同じ扱い、D-5）。
const japanesePlanText = /[぀-ヿ㐀-鿿]/;
export function planTitleText(title: string): string {
  return currentLocale() === "en" && japanesePlanText.test(title) ? L("継続プラン") : title;
}
export function planDescriptionText(description: string | null | undefined): string | null {
  if (!description) return null;
  return currentLocale() === "en" && japanesePlanText.test(description) ? null : description;
}

const planMenuUpdatesLabels: Record<PlanMenuUpdates, string> = {
  get none() { return L("なし"); },
  get once() { return L("最初に1回作る"); },
  get weekly() { return L("毎週見直す"); },
};

const planReplyFormatLabels: Record<PlanReplyFormat, string> = {
  get text() { return L("文章"); },
  get video() { return L("解説の動画"); },
};

function videoReviewsLabel(n: number): string {
  return n === 0 ? L("回数を決めない（期間中いつでも）") : L("{n}回まで", { n });
}

// planIncludes は、「何が返ってくるか」を1項目1行にする。書いていない項目は出さない。
export function planIncludes(p: PlanIncludes, forAthlete = false): { label: string; value: string }[] {
  const out: { label: string; value: string }[] = [];
  if (p.service_type !== undefined) out.push({ label: L("サービス"), value: serviceLabel(p.service_type) });
  if (p.additional_consultation_price_yen != null) out.push({ label: L("追加相談の料金"), value: L("{v0}／回", { v0: planPriceText(p.additional_consultation_price_yen, forAthlete) }) });
  if (p.competition_name) out.push({ label: L("大会"), value: p.competition_name });
  if (p.support_start_date && p.competition_date) out.push({ label: L("支援日程"), value: L("{support_start_date} 〜 {competition_date}（大会当日まで）", { support_start_date: p.support_start_date, competition_date: p.competition_date }) });
  if (p.call_count) out.push({ label: L("ビデオ通話"), value: L("{call_count}回・1回{v1}分", { call_count: p.call_count, v1: p.call_minutes ?? 30 }) });
  if (p.service_type === "competition_support") out.push({ label: L("未提供分の返金"), value: L("動画回答1組・実施確認済み通話1回を各1単位として按分。終了48時間後に精算") });
  if (p.service_type === "in_person") {
    if (p.venue_area) out.push({ label: L("地域"), value: p.venue_area });
    if (p.venue_name) out.push({ label: L("会場"), value: p.venue_name });
    if (p.session_count) out.push({ label: L("対面指導"), value: L("{session_count}回{v1}", { session_count: p.session_count, v1: p.session_minutes ? L("・1回{minutes}分", { minutes: p.session_minutes }) : "" }) });
    if (p.travel_fee_yen != null) out.push({ label: L("交通費"), value: L("{v0}（基本料金に加算）", { v0: planPriceText(p.travel_fee_yen, forAthlete) }) });
    if (p.max_participants) out.push({ label: L("募集人数"), value: L("{max_participants}人まで", { max_participants: p.max_participants }) });
  }
  if (p.video_reviews !== null) out.push({ label: L("動画への返答"), value: videoReviewsLabel(p.video_reviews) });
  if (p.menu_updates !== null) out.push({ label: L("練習メニュー"), value: planMenuUpdatesLabels[p.menu_updates] });
  if (p.reply_formats.length > 0) out.push({ label: L("返し方"), value: p.reply_formats.map((f) => planReplyFormatLabels[f]).join(L("・")) });
  if (p.start_on_first_video) out.push({ label: L("期間"), value: L("最初の動画を送った日から数える") });
  return out;
}

// contractPeriodLabel は、期間中・終わった申し込みの期間の表示。
// 最初の動画から数えるプランで、まだ動画を待っているあいだは、いつまでに送ればよいかを出す。
export function contractPeriodLabel(
  c: Pick<CoachingContract, "starts_at" | "ends_at" | "duration_days" | "start_on_first_video" | "clock_started_at" | "status">,
  now: Date,
): string {
  if (!c.starts_at || !c.ends_at) return "";
  if (c.start_on_first_video && !c.clock_started_at) {
    // 待つ日数ぶん先に延ばしてある終了日から期間を引いた時が、数え始めの期限。
    const waitUntil = new Date(new Date(c.ends_at).getTime() - c.duration_days * 24 * 60 * 60 * 1000);
    if (c.status === "active" && now < waitUntil) {
      return L("最初の動画を送った日から{duration_days}日（{v1}までに送らなければ、その時から数えます）", { duration_days: c.duration_days, v1: formatDateTime(waitUntil.toISOString()) });
    }
    return L("{v0} 〜 {v1}", { v0: formatDateTime(waitUntil.toISOString()), v1: formatDateTime(c.ends_at) });
  }
  return L("{v0} 〜 {v1}", { v0: formatDateTime(c.clock_started_at ?? c.starts_at), v1: formatDateTime(c.ends_at) });
}

// sortTrialFirst は、お試しプランを先頭にする。ほかの並び（安い順）はそのまま。
export function sortTrialFirst<T extends Pick<CoachingPlan, "kind">>(plans: T[]): T[] {
  return [...plans.filter((p) => p.kind === "trial"), ...plans.filter((p) => p.kind !== "trial")];
}

// パーソナル指導の誓約の文面。API の coachPledgeVersion と一緒に変える。
// 誓約の項目（2026-11-13 に文面だけ短縮。項目は落とさない。同意の挙動・誓約の版は変えない）。
export const coachPledgeItems = [
  "外部の連絡先（LINE・SNS・電話・メール）は教えない・聞かない",
  "利用者と直接会うのは、TrackTalkで購入・予約した場合だけ",
  "TrackTalkを通さない直接の約束・お金のやりとりはしない",
  "送る文章は機械で確かめ、連絡先らしいものは送れないことに同意（添削の返答も同じ）",
  "通報があったときは、安全確認のため運営がやりとりを読むことに同意",
  "守らなかったときは、利用停止・報酬の没収に同意",
];

const contractStatusLabels: Record<CoachingContractStatus, string> = {
  get applied() { return L("コーチの返事待ち"); },
  get accepted() { return L("保護者の同意待ち"); },
  get active() { return L("期間中"); },
  get suspended() { return L("運営が止めています"); },
  get ended() { return L("終わりました"); },
  get refunded() { return L("返金して終了しました"); },
  get declined() { return L("今回は受けられませんでした"); },
  get guardian_declined() { return L("保護者が同意しませんでした"); },
  get expired() { return L("期限が過ぎました"); },
  get cancelled() { return L("取り下げました"); },
};

// contractStatusLabel は、支払いがあるかと年齢で変わる「承諾済み・始まる前」の表示を含めた状態の名前。
export function contractStatusLabel(c: { status: CoachingContractStatus; minor: boolean; payment_required: boolean }): string {
  if (c.status === "accepted") {
    if (c.minor && c.payment_required) return L("保護者の同意とお支払い待ち");
    if (c.payment_required) return L("お支払い待ち");
  }
  return contractStatusLabels[c.status];
}

// 契約を始めるときの同意。利用者は申し込みで、コーチは承諾で、それぞれ別にチェックする。
// 文面を変えたら API の contractConsentVersion を上げる。
export const contractConsentItems = {
  get agree_report() { return L("通報があったとき、安全の確認のために TrackTalk の運営がこのやりとりを読むことに同意します。普段は運営も読みません。"); },
  get agree_detection() { return L("外部の連絡先（URL・電話番号・SNS の ID など）を送ろうとしたとき、機械で検出して送信を止めることに同意します。"); },
} as const;
export type ContractConsentKey = keyof typeof contractConsentItems;
