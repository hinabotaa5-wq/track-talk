-- 000222 を戻す：紹介特典の付与額を 500 に戻す（000192 の定義）。
-- 戻した API は額面 ¥500 を前提に照合するため、未使用で額面 2000 のクーポンは 500 に戻す（移行分と新規付与分を区別しない）。
-- 確保中・使用済み・失効・取り消しの行は変更しない。
CREATE OR REPLACE FUNCTION coaching_grant_referral(cycle text) RETURNS uuid LANGUAGE plpgsql AS $$
DECLARE
    c coaching_referral_codes;
    qualified uuid[];
    reward uuid;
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
    reward := gen_random_uuid();
    INSERT INTO coaching_coupons(id, owner_id, source, amount_yen, expires_at)
    VALUES (reward, c.owner_id, 'referral', 500, now() + interval '6 months');
    INSERT INTO coaching_referral_rewards(coupon_id, referrer_id, first_count_id, second_count_id, referral_code)
    VALUES (reward, c.owner_id, qualified[1], qualified[2], cycle);
    UPDATE coaching_referral_codes SET closed_at = now() WHERE code = cycle;
    RETURN c.owner_id;
END
$$;
ALTER FUNCTION public.coaching_grant_referral(text) SET search_path = 'public';

UPDATE coaching_coupons SET amount_yen = 500 WHERE status = 'unused' AND amount_yen = 2000;
