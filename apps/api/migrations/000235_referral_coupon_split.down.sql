-- 000235 を戻す：紹介特典の付与を ¥2,000×1枚に戻す（000222 の定義）。
-- 発行済みクーポン行・特典行は削除・減額しない（¥1,000×2枚で付与済みの分もそのまま残る）。
-- coupon_id_2 の紐づけだけを外すため、戻した後は2枚目の取消し連動は効かなくなる。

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
    VALUES (reward, c.owner_id, 'referral', 2000, now() + interval '6 months');
    INSERT INTO coaching_referral_rewards(coupon_id, referrer_id, first_count_id, second_count_id, referral_code)
    VALUES (reward, c.owner_id, qualified[1], qualified[2], cycle);
    UPDATE coaching_referral_codes SET closed_at = now() WHERE code = cycle;
    RETURN c.owner_id;
END
$$;
ALTER FUNCTION public.coaching_grant_referral(text) SET search_path = 'public';

-- 取消しも 000192 の形（クーポン1枚）に戻す。
CREATE OR REPLACE FUNCTION coaching_cancel_referral_count(count_id uuid) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    contribution coaching_referral_counts;
    reward coaching_referral_rewards;
    lot coaching_ticket_lots;
    coupon coaching_coupons;
BEGIN
    SELECT * INTO contribution FROM coaching_referral_counts WHERE id = count_id;
    IF contribution.id IS NULL THEN
        RETURN;
    END IF;
    PERFORM 1 FROM coaching_referral_codes WHERE code = contribution.referral_code FOR NO KEY UPDATE;
    UPDATE coaching_referral_counts SET canceled_at = now() WHERE id = contribution.id AND canceled_at IS NULL;
    IF NOT FOUND THEN
        RETURN;
    END IF;

    SELECT * INTO reward FROM coaching_referral_rewards
        WHERE canceled_at IS NULL AND contribution.id IN (first_count_id, second_count_id);
    IF NOT FOUND THEN
        RETURN;
    END IF;
    IF reward.coupon_id IS NOT NULL THEN
        SELECT * INTO coupon FROM coaching_coupons WHERE id = reward.coupon_id FOR UPDATE;
        UPDATE coaching_referral_rewards SET qualifying_refund_at = now(),
            canceled_at = CASE WHEN coupon.status IN ('unused', 'expired') THEN now() END
        WHERE coupon_id = coupon.id;
        IF coupon.status = 'unused' THEN
            UPDATE coaching_coupons SET status = 'canceled', ended_at = now() WHERE id = coupon.id;
        END IF;
        RETURN;
    END IF;
    SELECT * INTO lot FROM coaching_ticket_lots WHERE id = reward.lot_id FOR UPDATE;
    UPDATE coaching_referral_rewards SET qualifying_refund_at = now(),
        canceled_at = CASE WHEN lot.consumed = 0 AND lot.reserved = 0 THEN now() END
    WHERE lot_id = lot.id;
    -- Honor an existing reservation. On release, the API checks this
    -- recorded refund and discards the ticket instead of restoring it.
    IF lot.available > 0 THEN
        UPDATE coaching_ticket_lots SET available = 0, expired = expired + lot.available
        WHERE id = lot.id;
        INSERT INTO coaching_ticket_ledger(id, lot_id, operation_key, kind, available_delta, expired_delta)
        VALUES (gen_random_uuid(), lot.id, 'referral-cancel-' || lot.id, 'expire', -lot.available, lot.available);
    END IF;
END
$$;
ALTER FUNCTION public.coaching_cancel_referral_count(uuid) SET search_path = 'public';

ALTER TABLE coaching_referral_rewards
    DROP CONSTRAINT coaching_referral_reward_coupon_id_2,
    DROP COLUMN coupon_id_2;
