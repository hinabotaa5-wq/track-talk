import { L, translateStoredText, videoCountLabel } from "@/lib/i18n";
import { reviewConfirmRows, type ConfirmRow, type ReviewConfirmInput } from "@/lib/purchase-confirm";

// プレミアム（本体 #1053）の最終確認の項目。内容（担当・種目・選手情報・グループごとの本数）はプレミアム用に出し、
// お支払い（総額・クーポンの内訳・支払い方法・キャンセルと返金）はスタンダードと同じ行をそのまま使う（カード払い）。
export type PremiumConfirmInput = {
  priceYen: number;
  priceCurrency?: "JPY";
  couponYen?: number;
  discountKind?: "coupon" | "referral";
  eventLabel: string;
  coachName?: string;
  pb: string;
  goalTime: string;
  // グループ（テーマ名と本数）。並びは選手が作った順。subjects はグループ内の動画ごとの「動画の中でどの選手か」（本体 #1175、追加した順）。
  // fileNames は動画ごとのファイル名（subjects と同じ並び）。取り違えに気づけるよう確認に出す（穴調査 13-9、本体 #2059）。
  // focusNote はグループの説明文（本体 #2089）。同名グループをファイル名以外でも区別できるよう確認に出す。
  groups: { title: string; count: number; focusNote?: string; subjects?: string[]; fileNames?: string[] }[];
  // 米国購入（US配線 A07）の P・C・T・A。スタンダードと同じ行を使う。
  usAmounts?: ReviewConfirmInput["usAmounts"];
};

export function premiumConfirmRows({ priceCurrency, priceYen, couponYen = 0, discountKind, eventLabel, coachName, pb, goalTime, groups, usAmounts }: PremiumConfirmInput): ConfirmRow[] {
  const total = groups.reduce((sum, group) => sum + group.count, 0);
  const content = coachName
    ? L("プレミアム（動画{videos}・担当 {coachName}）", { videos: videoCountLabel(total), coachName })
    : L("プレミアム（動画{videos}）", { videos: videoCountLabel(total) });
  // 同名グループ（レースが2つ等）でも区別できるよう、グループ番号を添える（本体 #2089）。
  const perGroup = groups
    .map((group, index) => ({ group, index }))
    .filter(({ group }) => group.count > 0)
    .map(({ group, index }) => L("グループ{g} {slot} {n}本", { g: index + 1, slot: translateStoredText(group.title), n: group.count }))
    .join(L("、"));
  const rows: ConfirmRow[] = [
    { label: L("内容"), value: content },
    { label: L("種目"), value: eventLabel },
    ...(pb.trim() ? [{ label: L("自己ベスト"), value: pb.trim() }] : []),
    ...(goalTime.trim() ? [{ label: L("目標タイム"), value: goalTime.trim() }] : []),
    { label: L("グループごとの動画"), value: perGroup },
    // グループごとの説明文と、動画ごとの「動画の中でどの選手か」（本体 #1175、#2089）。
    // 誤送信防止のため1グループずつ出し、同名グループは番号と説明文で区別できるようにする。
    ...groups.flatMap((group, groupIndex) => [
      ...(group.focusNote?.trim()
        ? [{ label: L("グループ{g} {slot}の説明", { g: groupIndex + 1, slot: translateStoredText(group.title) }), value: translateStoredText(group.focusNote.trim()), multiline: true }]
        : []),
      ...(group.subjects ?? []).map((subject, i) => ({
        label: L("グループ{g} {slot} 動画{n}", { g: groupIndex + 1, slot: translateStoredText(group.title), n: i + 1 }),
        value: group.fileNames?.[i]
          ? L("{subject}（ファイル：{file}）", { subject: translateStoredText(subject.trim()), file: group.fileNames[i] })
          : translateStoredText(subject.trim()),
      })),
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
