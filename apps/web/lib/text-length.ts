// 文字数上限まわりの共通判定（本体 #2287）。選手の記入欄とコーチ回答欄で同じ形にする。
// 上限の実効は入力欄の maxLength（選手側）や API の検証（コーチ側）が担い、ここは表示のための判定だけを持つ。
// 数え方は従来どおり文字列の length 基準（maxLength と同じ）。

export type CharLimitState = {
  length: number;
  max: number;
  /** 上限まであと何文字か（超過時は0）。 */
  remaining: number;
  /** 上限を何文字超えているか（上限以下は0）。 */
  overBy: number;
  /** 上限の90%以上で、まだ満杯・超過ではない。警告色のしきい値。 */
  near: boolean;
  full: boolean;
  over: boolean;
};

export function charLimitState(value: string, max: number): CharLimitState {
  const length = value.length;
  const overBy = Math.max(0, length - max);
  return {
    length,
    max,
    remaining: Math.max(0, max - length),
    overBy,
    near: length < max && length >= Math.ceil(max * 0.9),
    full: length === max,
    over: overBy > 0,
  };
}

// pasteCutCount は、maxLength のある入力欄へ貼り付けたときに切れて入力されない文字数を返す。
// 選択範囲を置き換える場合は、選択分を差し引いて数える。ちょうど上限まで入る場合は0。
export function pasteCutCount(
  currentValue: string,
  selectionStart: number | null,
  selectionEnd: number | null,
  pastedText: string,
  max: number,
): number {
  const start = selectionStart ?? currentValue.length;
  const end = selectionEnd ?? start;
  const selected = Math.max(0, end - start);
  const nextLength = currentValue.length - selected + pastedText.length;
  return Math.max(0, nextLength - max);
}
