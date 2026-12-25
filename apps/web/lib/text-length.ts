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
  const length = [...value.trim()].length;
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
