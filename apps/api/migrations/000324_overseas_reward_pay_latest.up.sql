-- 海外コーチ報酬（route='wise'）の支払期限 pay_latest を、約束（取引条件・コーチ規約・報酬画面）の
-- 「完了月の翌月15日と、完了から30日目の早い方」に合わせる（本体 #2486）。
-- これまでは完了から30日目だけで記録していたため、16日以降に完了した分は約束より遅い日付になっていた。
-- 送金前の行（accrued・partially_cancelled で remittance_id が無いもの）だけを早める。送金済み・取消し済みは触らない。
-- 記録時の完了日は pay_earliest（完了日＋15日）から戻せるので、Go 側（coachreward.OverseasPayLatest）と同じ日付になる。
UPDATE coach_reward_records
SET pay_latest = LEAST(pay_latest, (date_trunc('month', pay_earliest - 15) + interval '1 month 14 days')::date),
    updated_at = now()
WHERE route = 'wise'
  AND status IN ('accrued', 'partially_cancelled')
  AND remittance_id IS NULL
  AND pay_latest > (date_trunc('month', pay_earliest - 15) + interval '1 month 14 days')::date;
