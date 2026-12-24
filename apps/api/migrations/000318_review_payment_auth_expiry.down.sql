DROP INDEX IF EXISTS review_payments_authorized_idx;
ALTER TABLE review_payments
    DROP COLUMN IF EXISTS auth_expiry_noticed_at,
    DROP COLUMN IF EXISTS capture_before;
