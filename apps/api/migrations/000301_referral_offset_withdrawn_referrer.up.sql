-- #2154: 紹介者が退会済み（referral_grants.referrer_id が NULL）でも、友達の返金・チャージバック・
-- チャージバック勝ちの反映が失敗しないようにする。
-- 000295 の referral_offset_apply は NULL の owner をそのまま referral_offset_events（owner_id NOT NULL）に入れ、
-- 23502 で返金・異議の反映ごと失敗していた。
-- - referral_offset_apply: p_owner が NULL なら何も記録せず 0 を返す。
-- - referral_cancel_grant: 使用済み分岐で紹介者が NULL なら相殺額 0 で grant を取り消す。
-- - referral_restore_grant は offset_amount_minor > 0 のときだけ相殺を戻す既存の条件で足り、
--   相殺済みのあとに退会した場合も referral_offset_apply が 0 を返すため置き換えない。
-- 在籍中の紹介者の相殺の金額・発生条件は 000295 と同じ。

CREATE OR REPLACE FUNCTION referral_offset_apply(p_owner uuid, p_currency text, p_delta bigint,
    p_kind text, p_source text) RETURNS bigint LANGUAGE plpgsql AS $$
DECLARE bal bigint;
BEGIN
    -- 紹介者が退会済み（referrer_id が ON DELETE SET NULL で NULL）なら相殺する相手がいない。
    -- 記録せず 0 を返す（owner_id NOT NULL 違反で返金・異議の反映ごと失敗させない。#2154）。
    IF p_owner IS NULL THEN
        RETURN 0;
    END IF;
    INSERT INTO referral_offset_events(owner_id, currency, delta_minor, kind, source_id)
    VALUES (p_owner, p_currency, p_delta, p_kind, p_source)
    ON CONFLICT (source_id) DO NOTHING;
    IF NOT FOUND THEN
        SELECT balance_minor INTO bal FROM referral_offsets
        WHERE owner_id = p_owner AND currency = p_currency;
        RETURN COALESCE(bal, 0);
    END IF;
    INSERT INTO referral_offsets(owner_id, currency, balance_minor)
    VALUES (p_owner, p_currency, GREATEST(p_delta, 0))
    ON CONFLICT (owner_id, currency) DO UPDATE
        SET balance_minor = GREATEST(referral_offsets.balance_minor + p_delta, 0),
            updated_at = now()
    RETURNING balance_minor INTO bal;
    RETURN bal;
END $$;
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
ALTER FUNCTION public.referral_offset_apply(uuid, text, bigint, text, text) SET search_path = 'public';
ALTER FUNCTION public.referral_cancel_grant(uuid, text) SET search_path = 'public';
REVOKE EXECUTE ON FUNCTION public.referral_offset_apply(uuid, text, bigint, text, text) FROM PUBLIC;
REVOKE EXECUTE ON FUNCTION public.referral_cancel_grant(uuid, text) FROM PUBLIC;
DO $$ BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT EXECUTE ON FUNCTION public.referral_offset_apply(uuid, text, bigint, text, text) TO track_talk_api;
        GRANT EXECUTE ON FUNCTION public.referral_cancel_grant(uuid, text) TO track_talk_api;
    END IF;
END $$;
