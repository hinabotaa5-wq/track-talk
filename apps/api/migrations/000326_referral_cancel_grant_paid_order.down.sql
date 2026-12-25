-- 000326 を戻す: referral_cancel_grant を 000301 の定義に戻す。

CREATE OR REPLACE FUNCTION referral_cancel_grant(p_grant uuid, p_reason text) RETURNS void
LANGUAGE plpgsql AS $$
DECLARE g referral_grants; c coaching_coupons; cc commerce_coupons; amt bigint;
BEGIN
    SELECT * INTO g FROM referral_grants WHERE id = p_grant FOR UPDATE;
    IF g.id IS NULL OR g.canceled_at IS NOT NULL THEN RETURN; END IF;
    IF g.coaching_coupon_id IS NOT NULL THEN
        SELECT * INTO c FROM coaching_coupons WHERE id = g.coaching_coupon_id FOR UPDATE;
        IF c.status IN ('pending', 'unused') THEN
            UPDATE coaching_coupons SET status = 'canceled', ended_at = now() WHERE id = c.id;
            UPDATE referral_grants SET status = 'canceled', canceled_at = now(),
                cancel_reason = p_reason,
                chargeback_canceled_at = CASE WHEN p_reason = 'chargeback' THEN now() END,
                updated_at = now() WHERE id = g.id;
        ELSIF c.status = 'reserved' THEN
            UPDATE referral_grants SET cancel_pending_at = COALESCE(cancel_pending_at, now()),
                cancel_reason = p_reason, updated_at = now() WHERE id = g.id;
        ELSIF c.status = 'used' THEN
            SELECT coupon_discount_yen INTO amt FROM review_requests WHERE id = c.request_id;
            -- 退会済みの紹介者には相殺しない（相殺額 0 のまま取り消す。#2154）。
            amt := CASE WHEN g.referrer_id IS NULL THEN 0 ELSE COALESCE(amt, 0) END;
            PERFORM referral_offset_apply(g.referrer_id, g.currency, amt,
                'grant_used_canceled', 'grant-cancel:' || g.id);
            UPDATE referral_grants SET status = 'canceled', canceled_at = now(),
                cancel_reason = p_reason, offset_amount_minor = amt,
                chargeback_canceled_at = CASE WHEN p_reason = 'chargeback' THEN now() END,
                updated_at = now() WHERE id = g.id;
        ELSE
            UPDATE referral_grants SET status = 'canceled', canceled_at = now(),
                cancel_reason = p_reason, updated_at = now() WHERE id = g.id;
        END IF;
    ELSIF g.commerce_coupon_id IS NOT NULL THEN
        SELECT * INTO cc FROM commerce_coupons WHERE coupon_id = g.commerce_coupon_id FOR UPDATE;
        IF cc.status IN ('pending', 'available') THEN
            INSERT INTO commerce_coupon_events(event_id, idempotency_key, coupon_id, kind, amount_minor, occurred_at)
            VALUES ('grant-cancel:' || cc.coupon_id, 'grant-cancel:' || cc.coupon_id, cc.coupon_id, 'canceled', 0, now())
            ON CONFLICT DO NOTHING;
            UPDATE commerce_coupons SET status = 'canceled', balance_minor = 0, updated_at = now()
            WHERE coupon_id = cc.coupon_id;
            UPDATE referral_grants SET status = 'canceled', canceled_at = now(),
                cancel_reason = p_reason,
                chargeback_canceled_at = CASE WHEN p_reason = 'chargeback' THEN now() END,
                updated_at = now() WHERE id = g.id;
        ELSIF cc.status = 'reserved' THEN
            UPDATE referral_grants SET cancel_pending_at = COALESCE(cancel_pending_at, now()),
                cancel_reason = p_reason, updated_at = now() WHERE id = g.id;
        ELSIF cc.status = 'used' THEN
            SELECT coupon_cents INTO amt FROM commerce_us_checkouts WHERE coupon_id = cc.coupon_id;
            amt := CASE WHEN g.referrer_id IS NULL THEN 0 ELSE COALESCE(amt, 0) END;
            PERFORM referral_offset_apply(g.referrer_id, g.currency, amt,
                'grant_used_canceled', 'grant-cancel:' || g.id);
            UPDATE referral_grants SET status = 'canceled', canceled_at = now(),
                cancel_reason = p_reason, offset_amount_minor = amt,
                chargeback_canceled_at = CASE WHEN p_reason = 'chargeback' THEN now() END,
                updated_at = now() WHERE id = g.id;
        ELSE
            UPDATE referral_grants SET status = 'canceled', canceled_at = now(),
                cancel_reason = p_reason, updated_at = now() WHERE id = g.id;
        END IF;
    END IF;
END $$;

ALTER FUNCTION public.referral_cancel_grant(uuid, text) SET search_path = 'public';
REVOKE EXECUTE ON FUNCTION public.referral_cancel_grant(uuid, text) FROM PUBLIC;
DO $$ BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT EXECUTE ON FUNCTION public.referral_cancel_grant(uuid, text) TO track_talk_api;
    END IF;
END $$;
