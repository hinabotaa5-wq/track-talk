-- Once percentage terms exist, roll back the API and leave the schema in place.
DO $$
BEGIN
    IF EXISTS (SELECT FROM coaching_coupons WHERE discount_percent IS NOT NULL)
    OR EXISTS (SELECT FROM commerce_coupon_pairs WHERE discount_percent IS NOT NULL)
    OR EXISTS (SELECT FROM commerce_coupons WHERE discount_percent IS NOT NULL) THEN
        RAISE EXCEPTION 'cannot remove percentage terms from issued coupons';
    END IF;
END
$$;

DROP FUNCTION public.coaching_record_percentage_referral(uuid, text, uuid);

CREATE OR REPLACE FUNCTION coaching_grant_referral(cycle text) RETURNS uuid LANGUAGE plpgsql AS $$
DECLARE
    c coaching_referral_codes;
    qualified uuid[];
    rewards uuid[];
BEGIN
    SELECT * INTO c FROM coaching_referral_codes WHERE code = cycle;
    IF c.code IS NULL OR c.closed_at IS NOT NULL THEN
        RETURN NULL;
    END IF;
    SELECT array_agg(id ORDER BY counted_at, id) INTO qualified
        FROM coaching_referral_counts WHERE referral_code = cycle AND canceled_at IS NULL;
    IF COALESCE(cardinality(qualified), 0) < 2 THEN
        RETURN NULL;
    END IF;
    -- 起点購入の支払いが確定していなければ付与しない（パックは支払い完了、単発は capture 済み）。
    IF c.origin_ticket_purchase_id IS NOT NULL AND NOT EXISTS (
        SELECT FROM coaching_ticket_purchases WHERE id = c.origin_ticket_purchase_id AND paid_at IS NOT NULL
    ) OR c.origin_review_payment_id IS NOT NULL AND NOT EXISTS (
        SELECT FROM review_payments WHERE id = c.origin_review_payment_id AND captured_at IS NOT NULL
    ) THEN
        RETURN NULL;
    END IF;
    WITH inserted AS (
        INSERT INTO coaching_coupons(id, owner_id, source, amount_yen, expires_at)
        SELECT gen_random_uuid(), c.owner_id, 'referral', 1000, now() + interval '6 months'
        FROM generate_series(1, 2)
        RETURNING id
    )
    SELECT array_agg(id) INTO rewards FROM inserted;
    INSERT INTO coaching_referral_rewards(coupon_id, coupon_id_2, referrer_id, first_count_id, second_count_id, referral_code)
    VALUES (rewards[1], rewards[2], c.owner_id, qualified[1], qualified[2], cycle);
    UPDATE coaching_referral_codes SET closed_at = now() WHERE code = cycle;
    RETURN c.owner_id;
END
$$;
-- CREATE OR REPLACE は関数の SET 句を消すため、000196 の search_path 固定を付け直す。
ALTER FUNCTION public.coaching_grant_referral(text) SET search_path = 'public';

ALTER TABLE coaching_coupons
    DROP CONSTRAINT coaching_coupons_terms_check,
    DROP CONSTRAINT coaching_coupons_amount_yen_check,
    DROP COLUMN discount_percent,
    ADD CONSTRAINT coaching_coupons_amount_yen_check CHECK (amount_yen > 0);

ALTER TABLE commerce_coupon_pairs
    DROP CONSTRAINT commerce_coupon_pairs_terms_check,
    DROP COLUMN discount_percent,
    ADD CONSTRAINT commerce_coupon_pairs_face_minor_check CHECK (face_minor > 0),
    ADD CONSTRAINT commerce_coupon_pairs_min_price_minor_check CHECK (min_price_minor > 0);

ALTER TABLE commerce_coupons
    DROP CONSTRAINT commerce_coupons_terms_check,
    DROP COLUMN discount_percent,
    ADD CONSTRAINT commerce_coupons_face_minor_check CHECK (face_minor > 0),
    ADD CONSTRAINT commerce_coupons_min_price_minor_check CHECK (min_price_minor > 0),
    ADD CONSTRAINT commerce_coupons_check CHECK (balance_minor + reserved_minor <= face_minor);
