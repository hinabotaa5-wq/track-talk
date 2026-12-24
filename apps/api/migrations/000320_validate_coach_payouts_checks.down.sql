-- 2制約を 000314 直後と同じ NOT VALID の状態に戻す（定義は 000314 のまま変えない）。
-- PostgreSQL に検証済みの制約を未検証へ戻す構文は無いため、落として NOT VALID で付け直す。
-- 000314 の down はこの2制約を名前で落とすので、この形でもそのまま巻き戻せる。
ALTER TABLE coach_payouts
    DROP CONSTRAINT coach_payouts_method_check,
    DROP CONSTRAINT coach_payouts_paid_check,
    ADD CONSTRAINT coach_payouts_method_check CHECK (method IN ('stripe', 'wise', 'manual')) NOT VALID,
    ADD CONSTRAINT coach_payouts_paid_check
        CHECK (status <> 'paid' OR (paid_at IS NOT NULL AND (method = 'wise'
            OR (method = 'manual' AND external_reference IS NOT NULL AND external_reference <> '')
            OR stripe_transfer_id IS NOT NULL))) NOT VALID;
