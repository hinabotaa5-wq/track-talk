import { L, videoCountLabel } from "@/lib/i18n";
import { reviewConfirmRows, type ConfirmRow, type ReviewConfirmInput } from "@/lib/purchase-confirm";

// プレミアム（本体 #1053）の最終確認の項目。内容（担当・種目・選手情報・グループごとの本数）はプレミアム用に出し、
// お支払い（総額・クーポンの内訳・支払い方法・キャンセルと返金）はスタンダードと同じ行をそのまま使う（カード払い）。
export type PremiumConfirmInput = {
  priceYen: number;
  priceCurrency?: "JPY";
  couponYen?: number;
  eventLabel: string;
  coachName?: string;
  pb: string;
  goalTime: string;
  // グループ（テーマ名と本数）。並びは選手が作った順。subjects はグループ内の動画ごとの「動画の中でどの選手か」（本体 #1175、追加した順）。
  groups: { title: string; count: number; subjects?: string[] }[];
  // 米国購入（US配線 A07）の P・C・T・A。スタンダードと同じ行を使う。
  usAmounts?: ReviewConfirmInput["usAmounts"];
  // チケット1枚で申し込むとき（本体 #1882）。種別と確保される1枚の有効期限。
  ticketKind?: ReviewConfirmInput["ticketKind"];
  nextExpiry?: ReviewConfirmInput["nextExpiry"];
};

export function premiumConfirmRows({ priceCurrency, priceYen, couponYen = 0, eventLabel, coachName, pb, goalTime, groups, usAmounts, ticketKind, nextExpiry }: PremiumConfirmInput): ConfirmRow[] {
  const total = groups.reduce((sum, group) => sum + group.count, 0);
  const content = coachName
    ? L("プレミアム（動画{videos}・担当 {coachName}）", { videos: videoCountLabel(total), coachName })
    : L("プレミアム（動画{videos}）", { videos: videoCountLabel(total) });
  const perGroup = groups
    .filter((group) => group.count > 0)
    .map((group) => L("{slot} {n}本", { slot: group.title, n: group.count }))
    .join(L("、"));
  const rows: ConfirmRow[] = [
    { label: L("内容"), value: content },
    { label: L("種目"), value: eventLabel },
    ...(pb.trim() ? [{ label: L("自己ベスト"), value: pb.trim() }] : []),
    ...(goalTime.trim() ? [{ label: L("目標タイム"), value: goalTime.trim() }] : []),
    { label: L("グループごとの動画"), value: perGroup },
    // 動画ごとの「動画の中でどの選手か」（本体 #1175）。誤送信防止のため1本ずつ出す。
    ...groups.flatMap((group) => (group.subjects ?? []).map((subject, i) => ({
      label: L("{slot} 動画{n}", { slot: group.title, n: i + 1 }),
      value: subject.trim(),
    }))),
    // 米国購入では usConfirmRows 側の回答期限を使うため、ここでは出さない。
    ...(usAmounts ? [] : [{ label: L("回答期限"), value: L("依頼がコーチに届いた時刻から48時間以内に、回答が届きます（再提出時は再提出から48時間以内）") }]),
  ];
  // お支払いの行は、スタンダードの確認と同じものを使う。JP は回答期限より後ろ、
  // 米国は価格行から（usConfirmRows 一式）を取り込む。
  const standard = reviewConfirmRows({ priceCurrency, method: ticketKind ? "tickets" : "card", priceYen, couponYen: ticketKind ? 0 : couponYen, hasVideo: true, question: "", eventLabel, videoFileName: null, videoFileSizeBytes: null, usAmounts, ticketKind, nextExpiry });
  const start = usAmounts
    ? standard.findIndex((row) => row.label === L("価格"))
    : standard.findIndex((row) => row.label === L("回答期限")) + 1;
  return [...rows, ...standard.slice(start)];
}
