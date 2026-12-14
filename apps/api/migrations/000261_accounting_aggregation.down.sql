-- 000261 の巻き戻し。新しい kind のイベントが残っている場合は kind 制約の
-- 復元で失敗する（台帳を消してまで戻さない）。
DROP TRIGGER IF EXISTS order_record_events_retention_guard ON order_record_events;
DROP TRIGGER IF EXISTS order_record_units_retention_guard ON order_record_units;
DROP TRIGGER IF EXISTS order_records_retention_guard ON order_records;
DROP FUNCTION IF EXISTS guard_order_record_child_retention();
DROP FUNCTION IF EXISTS guard_order_record_retention();
DROP TABLE IF EXISTS accounting_reconciliation_runs;
DROP INDEX IF EXISTS order_record_events_occurred_idx;
ALTER TABLE order_record_events
    DROP CONSTRAINT IF EXISTS order_record_events_chargeback_object_check;
ALTER TABLE order_record_events
    DROP CONSTRAINT order_record_events_kind_check;
ALTER TABLE order_record_events
    ADD CONSTRAINT order_record_events_kind_check CHECK (kind IN (
        'payment', 'delivery', 'expiry', 'refund', 'coupon_return',
        'tax_adjustment', 'coach_reward', 'stripe_fee', 'fx_difference',
        'payout'));
ALTER TABLE order_record_events
    DROP COLUMN IF EXISTS due_on,
    DROP COLUMN IF EXISTS basis_minor,
    DROP COLUMN IF EXISTS coach_id,
    DROP COLUMN IF EXISTS sign,
    DROP COLUMN IF EXISTS reason_code;
ALTER TABLE order_record_units DROP COLUMN IF EXISTS refunded_at;
DROP INDEX IF EXISTS order_records_contracted_idx;
ALTER TABLE order_records
    DROP COLUMN IF EXISTS billing_state,
    DROP COLUMN IF EXISTS display_rate_month,
    DROP COLUMN IF EXISTS display_rate_micros,
    DROP COLUMN IF EXISTS base_price_minor,
    DROP COLUMN IF EXISTS base_currency,
    DROP COLUMN IF EXISTS coupon_face_currency,
    DROP COLUMN IF EXISTS is_test;
