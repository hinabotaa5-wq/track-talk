-- manual 方式の行が残っている場合は制約違反で失敗する（精算記録を消さないため）。
ALTER TABLE coach_payouts
    DROP CONSTRAINT coach_payouts_method_check,
    DROP CONSTRAINT coach_payouts_paid_check,
    ADD CONSTRAINT coach_payouts_method_check CHECK (method IN ('stripe', 'wise')) NOT VALID,
    ADD CONSTRAINT coach_payouts_paid_check
        CHECK (status <> 'paid' OR (paid_at IS NOT NULL AND (method = 'wise' OR stripe_transfer_id IS NOT NULL))) NOT VALID;
