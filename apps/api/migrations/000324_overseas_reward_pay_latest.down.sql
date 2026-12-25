-- 000324 の戻し：送金前の海外報酬の pay_latest を、以前の基準（完了から30日目＝pay_earliest＋15日）に戻す。
UPDATE coach_reward_records
SET pay_latest = pay_earliest + 15,
    updated_at = now()
WHERE route = 'wise'
  AND status IN ('accrued', 'partially_cancelled')
  AND remittance_id IS NULL
  AND pay_latest < pay_earliest + 15;
