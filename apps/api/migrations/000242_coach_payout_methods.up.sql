ALTER TABLE coach_payouts
    ADD COLUMN method text NOT NULL DEFAULT 'stripe' CHECK (method IN ('stripe', 'wise')),
    ADD COLUMN external_reference text,
    DROP CONSTRAINT coach_payouts_check,
    DROP CONSTRAINT coach_payouts_coach_id_month_key,
    ADD CONSTRAINT coach_payouts_paid_check
        CHECK (status <> 'paid' OR (paid_at IS NOT NULL AND (method = 'wise' OR stripe_transfer_id IS NOT NULL)));

CREATE UNIQUE INDEX coach_payouts_stripe_coach_month_idx
    ON coach_payouts (coach_id, month) WHERE method = 'stripe';
