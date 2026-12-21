-- 紹介コード割引の取引記録が既にあっても戻せるよう、旧制約は NOT VALID で付け直す
-- （新しい行には旧制約が効く）。
ALTER TABLE order_records DROP CONSTRAINT IF EXISTS order_records_coupon_source_check;
ALTER TABLE order_records
    ADD CONSTRAINT order_records_check2 CHECK (coupon_minor = 0 OR coupon_id IS NOT NULL) NOT VALID;
ALTER TABLE order_records DROP COLUMN IF EXISTS discount_kind;
