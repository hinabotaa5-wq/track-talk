-- 既存行は既定値で stripe になり、paid 行は旧 CHECK で送金 ID と送金日時を保証済み。
-- 既存行を走査せず、新規・更新行には新しい CHECK を適用する。
ALTER TABLE coach_payouts
    ADD COLUMN method text NOT NULL DEFAULT 'stripe',
    ADD COLUMN external_reference text,
    DROP CONSTRAINT coach_payouts_check,
    DROP CONSTRAINT coach_payouts_coach_id_month_key,
    ADD CONSTRAINT coach_payouts_method_check CHECK (method IN ('stripe', 'wise')) NOT VALID,
    ADD CONSTRAINT coach_payouts_paid_check
        CHECK (status <> 'paid' OR (paid_at IS NOT NULL AND (method = 'wise' OR stripe_transfer_id IS NOT NULL))) NOT VALID;

CREATE UNIQUE INDEX coach_payouts_stripe_coach_month_idx
    ON coach_payouts (coach_id, month) WHERE method = 'stripe';
