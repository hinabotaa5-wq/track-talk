import { currentLocale, englishLoaded, L } from "@/lib/i18n";
const jst = "Asia/Tokyo";

function showsEnglish() {
  return currentLocale() === "en" && englishLoaded();
}

// 吹き出し・返答カード用。端末の設定によらず日本時間で、年を省いて表示する。
// 英語表示では月/日の数字だけ（米国式と読み違える形）にせず、月名で出す。
export function formatChatDateTime(iso: string) {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "";
  if (showsEnglish()) {
    // 日本時間で出すので、現地時刻と読み違えないよう "JST" を付ける（穴調査 12-11、本体 #2059）。
    return `${new Intl.DateTimeFormat("en-US", {
      timeZone: jst, day: "numeric", month: "short", hour: "2-digit", minute: "2-digit", hourCycle: "h23",
    }).format(date)} JST`;
  }
  const parts = Object.fromEntries(new Intl.DateTimeFormat("ja-JP", {
    timeZone: jst, month: "numeric", day: "numeric", hour: "numeric", minute: "2-digit", hourCycle: "h23",
  }).formatToParts(date).map((part) => [part.type, part.value]));
  return `${parts.month}/${parts.day} ${parts.hour}:${parts.minute}`;
}

// 英語表示のときは米国式の書式（"Nov 18, 2026, 11:05 JST"）にする。月名を出すので月/日の読み違いは起きない。
// 日本語表示は従来どおり（本体 #944、運営者決定 2026-11-18）。
// 時刻は常に日本時間（Asia/Tokyo）で出すため、英語表示では現地時刻と読み違えないよう "JST" を明示する（#1434）。
export function formatDateTime(iso: string) {
  const english = showsEnglish();
  const formatted = new Intl.DateTimeFormat(english ? "en-US" : "ja-JP", {
    timeZone: jst,
    dateStyle: "medium",
    timeStyle: "short",
    ...(english ? { hourCycle: "h23" as const } : {}),
  }).format(new Date(iso));
  return english ? `${formatted} JST` : formatted;
}

// 端末の現地時刻。日本時間と同じ地域では null（併記しない）。コーチの期限表示用（本体 #2286）。
export function formatLocalDateTime(iso: string): string | null {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return null;
  if (Intl.DateTimeFormat().resolvedOptions().timeZone === jst) return null;
  return new Intl.DateTimeFormat(showsEnglish() ? "en-US" : "ja-JP", {
    dateStyle: "medium",
    timeStyle: "short",
    hourCycle: "h23",
  }).format(date);
}

// 期限までの残り時間。過ぎていればその旨を返す（本体 #2286）。
export function formatTimeLeft(iso: string, now = Date.now()): string {
  const diff = new Date(iso).getTime() - now;
  if (Number.isNaN(diff)) return "";
  if (diff <= 0) return L("期限を過ぎています");
  const minutes = Math.floor(diff / 60000);
  if (minutes < 1) return L("残り1分未満");
  if (minutes < 60) return L("残り{v0}分", { v0: minutes });
  const hours = Math.floor(minutes / 60);
  if (hours < 48) return L("残り{v0}時間", { v0: hours });
  return L("残り{v0}日", { v0: Math.floor(hours / 24) });
}

export function formatRelativeTime(iso: string, now = Date.now()) {
  const then = new Date(iso).getTime();
  if (Number.isNaN(then)) return "";
  const seconds = Math.max(0, Math.floor((now - then) / 1000));
  if (seconds < 60) return L("たった今");
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return L("{minutes}分前", { minutes });
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return L("{hours}時間前", { hours });
  const days = Math.floor(hours / 24);
  if (days < 7) return L("{days}日前", { days });
  return formatDateTime(iso);
}

// 日付だけの表示。表示言語に合わせる（英語は米国式 "Nov 18, 2026"、日本語は従来どおり）。
// "2026-11-18" のような日付だけの値は、日本時間の日付としてそのまま読む（時差で前日にならないよう正午で読む）。
export function formatDate(iso: string) {
  const d = /^\d{4}-\d{2}-\d{2}$/.test(iso) ? new Date(`${iso}T12:00:00+09:00`) : new Date(iso);
  if (Number.isNaN(d.getTime())) {
    return iso.slice(0, 10);
  }
  return new Intl.DateTimeFormat(showsEnglish() ? "en-US" : "ja-JP", {
    timeZone: jst,
    dateStyle: "medium",
  }).format(d);
}

// 月の見出し。英語は数字だけ（"12"）にせず月名で出す。日本語は従来どおり「12月」／「2026年12月」。
export function formatMonthHeading(year: number, month: number, withYear = false) {
  if (showsEnglish()) {
    return new Intl.DateTimeFormat("en-US", {
      timeZone: "UTC",
      month: "long",
      ...(withYear ? { year: "numeric" as const } : {}),
    }).format(new Date(Date.UTC(year, month - 1, 1)));
  }
  return withYear ? `${year}年${month}月` : `${month}月`;
}

// 日本時間の今日を "YYYY-MM-DD" で返す。starts_on や raced_on の日付と同じ形。
// datetime-local の入力欄（"2026-10-20T18:00"）用に、日時を日本時間の壁時計で文字にする。
// 端末のタイムゾーンで読み書きすると、海外にいる人や端末の設定が違う人の練習日時がずれる。
export function toJstInput(iso: string) {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return "";
  const parts = Object.fromEntries(
    new Intl.DateTimeFormat("en-CA", {
      timeZone: jst,
      hourCycle: "h23",
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
    })
      .formatToParts(date)
      .map((part) => [part.type, part.value]),
  );
  return `${parts.year}-${parts.month}-${parts.day}T${parts.hour}:${parts.minute}`;
}

// toJstInput の逆。入力欄の値を日本時間として読む。読めなければ Invalid Date。
export function fromJstInput(value: string) {
  if (!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/.test(value)) return new Date(NaN);
  return new Date(`${value}:00+09:00`);
}

export function todayInTokyo(now = new Date()) {
  return new Intl.DateTimeFormat("en-CA", { timeZone: jst }).format(now);
}

// 金額を "1,000円" の形にする。
export function formatYen(yen: number) {
  return L("{v0}円", { v0: yen.toLocaleString("ja-JP") });
}

// 英語表示のときだけ、選手向けの価格をドルで見せるための固定レート（本体 #1085、運営者決定 2026-11-27）。
// 表示だけの換算で、請求・API・DB・Stripe・コーチ報酬は円のまま。レートの変更はこの定数の書き換え（PR）でのみ行う。
export const displayYenPerUsd = 160;

// 英語辞書を読み込み済みの英語表示のときだけドルにする（formatDateTime と同じ判定）。読み込み前は円のまま。
function showsUsd() {
  return currentLocale() === "en" && englishLoaded();
}

const usdAmount = new Intl.NumberFormat("en-US", { minimumFractionDigits: 2, maximumFractionDigits: 2 });
const usdCurrency = new Intl.NumberFormat("en-US", { style: "currency", currency: "USD" });

// 円をドルへ換算し、セント単位で四捨五入する。¥500 → 3.13。各金額は独立に換算する（差額から逆算しない）。
export function yenToDisplayUsd(yen: number) {
  return Math.round((yen * 100) / displayYenPerUsd) / 100;
}

// 選手向けの価格表示。英語表示は "$6.25"、日本語表示は formatYen と同じ "1,000円"。
export function formatDisplayPrice(yen: number) {
  return showsUsd() ? usdCurrency.format(yenToDisplayUsd(yen)) : formatYen(yen);
}

// 記号を文言側に持つ鍵（"スタンダード ¥{v0}" ↔ "Standard ${v0}"）に差し込む数字だけ。英語表示は "6.25"、日本語表示は "1,000"。
export function displayPriceAmount(yen: number) {
  return showsUsd() ? usdAmount.format(yenToDisplayUsd(yen)) : yen.toLocaleString("ja-JP");
}

// GB コーチの報酬表示レート（表示のみ）。£25 = ¥5,250 の既存換算に合わせる（D-9）。
export const displayYenPerGbp = 210;
const gbpCurrency = new Intl.NumberFormat("en-GB", { style: "currency", currency: "GBP" });

// 海外コーチ（Wise）の報酬表示（英語化 R-16）。英語表示では表示レートで換算した
// 概算（GB は英ポンド、それ以外は米ドル）と円建ての確定額を併記する。
// 換算は表示のみで、送金額は円建てが正。
export function formatEarningsYen(yen: number, usesWise: boolean, countryCode?: string) {
  if (!usesWise || !showsUsd()) return formatYen(yen);
  const approx =
    countryCode === "GB"
      ? gbpCurrency.format(Math.round((yen * 100) / displayYenPerGbp) / 100)
      : usdCurrency.format(yenToDisplayUsd(yen));
  return L("約{v0}（{v1}）", { v0: approx, v1: formatYen(yen) });
}

// 記号を文言側に持つ鍵（"¥{v0}クーポン" ↔ "¥{v0} coupon"）に差し込む数字だけ。クーポンは換算しないため、英語表示でも円の数字を返す。
export function displayCouponAmount(yen: number) {
  return yen.toLocaleString("ja-JP");
}
