import { L, translateStoredText, videoCountLabel } from "@/lib/i18n";
import { reviewConfirmRows, type ConfirmRow, type ReviewConfirmInput } from "@/lib/purchase-confirm";

// プレミアム（本体 #1053、#2285 で動画単位）の最終確認の項目。内容（担当・種目・選手情報・動画ごとの記入）は
// プレミアム用に出し、お支払い（総額・クーポンの内訳・支払い方法・キャンセルと返金）は
// スタンダードと同じ行をそのまま使う（カード払い）。
export type PremiumConfirmInput = {
  priceYen: number;
  priceCurrency?: "JPY";
  couponYen?: number;
  discountKind?: "coupon" | "referral";
  eventLabel: string;
  coachName?: string;
  pb: string;
  goalTime: string;
  // 動画ごとの記入欄・選手特定・ファイル名（並びは選手が作った順）。取り違えに気づけるよう確認に出す。
  // タイム・風速は前の動画から引き継げるので、違う値のまま送らないよう確認にも出す（入力があるときだけ）。
  videos: { note?: string; subject?: string; fileName?: string; raceTime?: string; windSpeed?: string }[];
  // 米国購入（US配線 A07）の P・C・T・A。スタンダードと同じ行を使う。
  usAmounts?: ReviewConfirmInput["usAmounts"];
};

export function premiumConfirmRows({ priceCurrency, priceYen, couponYen = 0, discountKind, eventLabel, coachName, pb, goalTime, videos, usAmounts }: PremiumConfirmInput): ConfirmRow[] {
  const total = videos.length;
  const content = coachName
    ? L("プレミアム（動画{videos}・担当 {coachName}）", { videos: videoCountLabel(total), coachName })
    : L("プレミアム（動画{videos}）", { videos: videoCountLabel(total) });
  const rows: ConfirmRow[] = [
    { label: L("内容"), value: content },
    { label: L("種目"), value: eventLabel },
    ...(pb.trim() ? [{ label: L("自己ベスト"), value: pb.trim() }] : []),
    ...(goalTime.trim() ? [{ label: L("目標タイム"), value: goalTime.trim() }] : []),
    // 動画ごとの記入欄と選手特定。誤送信防止のため全文を出し、同じファイル名でも番号で区別する。
    ...videos.flatMap((video, index) => [
      ...(video.note?.trim()
        ? [{ label: L("動画{n}の説明", { n: index + 1 }), value: translateStoredText(video.note.trim()), multiline: true }]
        : []),
      ...(video.subject?.trim()
        ? [{
            label: L("動画{n}", { n: index + 1 }),
            value: video.fileName
              ? L("{subject}（ファイル：{file}）", { subject: translateStoredText(video.subject.trim()), file: video.fileName })
              : translateStoredText(video.subject.trim()),
          }]
        : []),
      ...(video.raceTime?.trim() ? [{ label: L("動画{n}のタイム", { n: index + 1 }), value: video.raceTime.trim() }] : []),
      ...(video.windSpeed?.trim() ? [{ label: L("動画{n}の風速", { n: index + 1 }), value: video.windSpeed.trim() }] : []),
    ]),
    // 米国購入では usConfirmRows 側の回答期限を使うため、ここでは出さない。
    ...(usAmounts ? [] : [{ label: L("回答期限"), value: L("依頼がコーチに届いた時刻から48時間以内に、回答が届きます") }]),
  ];
  // お支払いの行は、スタンダードの確認と同じものを使う。JP は回答期限より後ろ、
  // 米国は価格行から（usConfirmRows 一式）を取り込む。
  const standard = reviewConfirmRows({ priceCurrency, method: "card", priceYen, couponYen, discountKind, hasVideo: true, question: "", eventLabel, videoFileName: null, videoFileSizeBytes: null, usAmounts });
  const start = usAmounts
    ? standard.findIndex((row) => row.label === L("価格"))
    : standard.findIndex((row) => row.label === L("回答期限")) + 1;
  return [...rows, ...standard.slice(start)];
}
