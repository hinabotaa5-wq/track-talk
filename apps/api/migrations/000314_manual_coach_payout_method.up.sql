-- 退会済みコーチへの外部送金（銀行振込・Wise等）を運営が記録する manual 方式を追加する。
-- coach_id が退会で外れた未送金報酬は Stripe/Wise の自動・記録経路に乗らないため、
-- 送金の参照番号（external_reference）を必須にして精算済みにできる形にする。
ALTER TABLE coach_payouts
    DROP CONSTRAINT coach_payouts_method_check,
    DROP CONSTRAINT coach_payouts_paid_check,
    ADD CONSTRAINT coach_payouts_method_check CHECK (method IN ('stripe', 'wise', 'manual')) NOT VALID,
    ADD CONSTRAINT coach_payouts_paid_check
        CHECK (status <> 'paid' OR (paid_at IS NOT NULL AND (method = 'wise'
            OR (method = 'manual' AND external_reference IS NOT NULL AND external_reference <> '')
            OR stripe_transfer_id IS NOT NULL))) NOT VALID;
