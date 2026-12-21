-- 紹介コード割引（20%OFF）の USD 注文は、割引額（coupon_minor > 0）があってもクーポンが無い
-- （coupon_id IS NULL）。旧制約 coupon_minor = 0 OR coupon_id IS NOT NULL はこの注文の取引記録を
-- 拒否するため、割引の種類を記録し、紹介コード割引ではクーポン ID なしを許す（#2160）。
-- 新しい制約は旧制約を広げるだけなので、既存行はすべて満たす。検証は 000300 で行う。
ALTER TABLE order_records
    ADD COLUMN discount_kind text CHECK (discount_kind IN ('coupon', 'referral_code'));

-- 旧制約は 000240 で名前を付けずに作ったため、定義で探して外す。
DO $$
DECLARE
    c text;
BEGIN
    SELECT conname INTO c FROM pg_constraint
    WHERE conrelid = 'order_records'::regclass AND contype = 'c'
      AND pg_get_constraintdef(oid) LIKE '%coupon_minor = 0%coupon_id IS NOT NULL%'
      AND pg_get_constraintdef(oid) NOT LIKE '%discount_kind%';
    IF c IS NOT NULL THEN
        EXECUTE format('ALTER TABLE order_records DROP CONSTRAINT %I', c);
    END IF;
END $$;
ALTER TABLE order_records
    ADD CONSTRAINT order_records_coupon_source_check
        CHECK (coupon_minor = 0 OR coupon_id IS NOT NULL OR discount_kind IS NOT DISTINCT FROM 'referral_code') NOT VALID;
