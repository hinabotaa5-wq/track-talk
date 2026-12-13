-- Wise の行がある場合は、旧 CHECK または月次の一意制約を復元できず失敗してよい。送金記録は削除しない。
DROP INDEX coach_payouts_stripe_coach_month_idx;

ALTER TABLE coach_payouts
    DROP CONSTRAINT coach_payouts_paid_check,
    ADD CONSTRAINT coach_payouts_check
        CHECK (status <> 'paid' OR (stripe_transfer_id IS NOT NULL AND paid_at IS NOT NULL)),
    ADD CONSTRAINT coach_payouts_coach_id_month_key UNIQUE (coach_id, month),
    DROP COLUMN external_reference,
    DROP COLUMN method;
