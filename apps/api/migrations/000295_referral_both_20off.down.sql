-- 20%クーポン・grant・相殺記録が存在する状態では下げずに失敗する（000273 と同じ考え方）。
DO $$ BEGIN
    IF EXISTS (SELECT FROM referral_grants)
       OR EXISTS (SELECT FROM referral_offset_events)
       OR EXISTS (SELECT FROM coaching_coupons WHERE discount_percent = 20)
       OR EXISTS (SELECT FROM commerce_coupons WHERE discount_percent = 20)
       OR EXISTS (SELECT FROM review_requests WHERE discount_kind IS NOT NULL)
       OR EXISTS (SELECT FROM commerce_us_checkouts WHERE discount_kind IS NOT NULL) THEN
        RAISE EXCEPTION 'referral 20off data exists; cannot roll back 000295';
    END IF;
END $$;
DROP FUNCTION IF EXISTS referral_restore_grant(uuid);
DROP FUNCTION IF EXISTS referral_cancel_grant(uuid, text);
DROP FUNCTION IF EXISTS referral_offset_apply(uuid, text, bigint, text, text);
DROP TABLE IF EXISTS referral_offset_events;
DROP TABLE IF EXISTS referral_offsets;
DROP TABLE IF EXISTS referral_grants;
ALTER TABLE review_requests
    DROP COLUMN IF EXISTS discount_kind, DROP COLUMN IF EXISTS discount_percent_snapshot,
    DROP COLUMN IF EXISTS discount_gross_yen, DROP COLUMN IF EXISTS offset_applied_yen,
    DROP COLUMN IF EXISTS referral_referrer_id, DROP COLUMN IF EXISTS referral_code_snapshot;
ALTER TABLE commerce_us_checkouts
    DROP COLUMN IF EXISTS discount_kind, DROP COLUMN IF EXISTS discount_percent_snapshot,
    DROP COLUMN IF EXISTS discount_gross_cents, DROP COLUMN IF EXISTS offset_applied_cents,
    DROP COLUMN IF EXISTS referral_referrer_id;
ALTER TABLE commerce_us_checkouts
    ADD CONSTRAINT commerce_us_checkouts_coupon_check CHECK ((coupon_id IS NOT NULL) = (coupon_cents > 0)) NOT VALID;
ALTER TABLE coaching_coupons DROP CONSTRAINT coaching_coupons_status_check,
    ADD CONSTRAINT coaching_coupons_status_check
        CHECK (status IN ('unused', 'reserved', 'used', 'expired', 'canceled')) NOT VALID;
ALTER TABLE commerce_referral_counts DROP CONSTRAINT commerce_referral_counts_status_check,
    ADD CONSTRAINT commerce_referral_counts_status_check
        CHECK (status IN ('unpaired', 'paired', 'dissolved', 'aged_out')) NOT VALID;
ALTER TABLE coaching_coupons DROP CONSTRAINT coaching_coupons_terms_check,
    ADD CONSTRAINT coaching_coupons_terms_check CHECK (
        (discount_percent IS NULL AND amount_yen > 0) OR
        (discount_percent = 25 AND amount_yen = 0)) NOT VALID;
ALTER TABLE commerce_coupon_pairs DROP CONSTRAINT commerce_coupon_pairs_terms_check,
    ADD CONSTRAINT commerce_coupon_pairs_terms_check CHECK (
        (discount_percent IS NULL AND face_minor > 0 AND min_price_minor > 0) OR
        (discount_percent = 25 AND face_minor = 0 AND min_price_minor = 0)) NOT VALID;
ALTER TABLE commerce_coupons DROP CONSTRAINT commerce_coupons_terms_check,
    ADD CONSTRAINT commerce_coupons_terms_check CHECK (
        (discount_percent IS NULL AND face_minor > 0 AND min_price_minor > 0 AND balance_minor + reserved_minor <= face_minor) OR
        (discount_percent = 25 AND face_minor = 0 AND min_price_minor = 0 AND balance_minor = 0)) NOT VALID;
