-- Add percentage terms without changing any issued coupon or formed pair.
-- Existing rows already satisfy the fixed-value branch under the old CHECKs.
-- NOT VALID avoids an immediate table scan and still enforces every new write.
ALTER TABLE coaching_coupons
    ADD COLUMN discount_percent smallint,
    DROP CONSTRAINT coaching_coupons_amount_yen_check,
    ADD CONSTRAINT coaching_coupons_amount_yen_check CHECK (amount_yen >= 0) NOT VALID,
    ADD CONSTRAINT coaching_coupons_terms_check CHECK (
        (discount_percent IS NULL AND amount_yen > 0) OR
        (discount_percent IS NOT NULL AND discount_percent = 25 AND amount_yen = 0)
    ) NOT VALID;

ALTER TABLE commerce_coupon_pairs
    ADD COLUMN discount_percent smallint,
    DROP CONSTRAINT commerce_coupon_pairs_face_minor_check,
    DROP CONSTRAINT commerce_coupon_pairs_min_price_minor_check,
    ADD CONSTRAINT commerce_coupon_pairs_terms_check CHECK (
        (discount_percent IS NULL AND face_minor > 0 AND min_price_minor > 0) OR
        (discount_percent IS NOT NULL AND discount_percent = 25 AND face_minor = 0 AND min_price_minor = 0)
    ) NOT VALID;

ALTER TABLE commerce_coupons
    ADD COLUMN discount_percent smallint,
    DROP CONSTRAINT commerce_coupons_face_minor_check,
    DROP CONSTRAINT commerce_coupons_min_price_minor_check,
    DROP CONSTRAINT commerce_coupons_check,
    ADD CONSTRAINT commerce_coupons_terms_check CHECK (
        (discount_percent IS NULL AND face_minor > 0 AND min_price_minor > 0 AND balance_minor + reserved_minor <= face_minor) OR
        (discount_percent IS NOT NULL AND discount_percent = 25 AND face_minor = 0 AND min_price_minor = 0 AND balance_minor = 0)
    ) NOT VALID;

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
    -- DB-first deployment: only calls from the new API opt into percentage grants.
    IF current_setting('tracktalk.referral_percentage', true) = 'on' THEN
        INSERT INTO coaching_coupons(id, owner_id, source, amount_yen, discount_percent, expires_at)
        VALUES (gen_random_uuid(), c.owner_id, 'referral', 0, 25, now() + interval '6 months')
        RETURNING ARRAY[id] INTO rewards;
    ELSE
        WITH inserted AS (
            INSERT INTO coaching_coupons(id, owner_id, source, amount_yen, expires_at)
            SELECT gen_random_uuid(), c.owner_id, 'referral', 1000, now() + interval '6 months'
            FROM generate_series(1, 2)
            RETURNING id
        )
        SELECT array_agg(id) INTO rewards FROM inserted;
    END IF;
    INSERT INTO coaching_referral_rewards(coupon_id, coupon_id_2, referrer_id, first_count_id, second_count_id, referral_code)
    VALUES (rewards[1], rewards[2], c.owner_id, qualified[1], qualified[2], cycle);
    UPDATE coaching_referral_codes SET closed_at = now() WHERE code = cycle;
    RETURN c.owner_id;
END
$$;
-- CREATE OR REPLACE は関数の SET 句を消すため、000196 の search_path 固定を付け直す。
ALTER FUNCTION public.coaching_grant_referral(text) SET search_path = 'public';

-- The setting is transaction-local, so it only covers this wrapper call.
-- A custom GUC in the function SET clause needs superuser (42501 on Supabase),
-- so set it with set_config inside the body instead.
CREATE FUNCTION public.coaching_record_percentage_referral(buyer uuid, entered_code text, payment_id uuid)
RETURNS uuid LANGUAGE plpgsql
SET search_path = 'public'
AS $$
BEGIN
    PERFORM set_config('tracktalk.referral_percentage', 'on', true);
    RETURN public.coaching_record_referral(buyer, entered_code, NULL, payment_id);
END
$$;

REVOKE EXECUTE ON FUNCTION public.coaching_record_percentage_referral(uuid, text, uuid) FROM PUBLIC;
DO $$
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT EXECUTE ON FUNCTION public.coaching_record_percentage_referral(uuid, text, uuid) TO track_talk_api;
    END IF;
END
$$;
