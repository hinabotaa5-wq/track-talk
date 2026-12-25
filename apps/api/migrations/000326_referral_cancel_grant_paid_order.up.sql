-- #2490: ドルの使用済み紹介クーポンを取り消すときの相殺額を、実際に支払われた注文の割引額から読む。
-- 000301 の referral_cancel_grant は commerce_us_checkouts を coupon_id だけで引いていた（注文の絞り込みなし・
-- coupon_id に一意制約なし）。払わずに確保が切れたチェックアウトの行も coupon_id を持ったまま残るので、
-- 同じクーポンを別のコーチ（別の価格）でもう一度使うと行が2つになり、どちらの額を読むか決まっていなかった。
-- 関数の置き換えだけで、既存のデータ（取消し済みの grant・相殺）は書き換えない。ほかの分岐は 000301 と同じ。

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
            -- 実際に支払われた注文（このクーポンの確保を支払いで消費した注文）の割引額だけを読む（#2490）。
            -- 払わずに確保が切れたチェックアウトの行も coupon_id を持ったまま残るため、coupon_id だけでは
            -- 別の注文（別の価格）の額を読むことがあった。消費の記録（committed）の注文と一致し、
            -- 支払い済みの行に絞り、万一複数あっても順序を決めて1行にする。
            -- 別名は uc（関数の変数 c＝coaching_coupons と重ならないように）。消費の記録は注文ID（order_id）か
            -- 冪等キー（commit:注文ID。確保IDは注文IDと同じ）で注文と結ぶ。
            SELECT uc.coupon_cents INTO amt
            FROM commerce_us_checkouts uc
            JOIN commerce_orders uo ON uo.order_id = uc.order_id AND uo.paid_at IS NOT NULL
            JOIN commerce_coupon_events ue ON ue.coupon_id = cc.coupon_id AND ue.kind = 'committed'
                AND (ue.order_id = uc.order_id OR ue.idempotency_key = 'commit:' || uc.order_id)
            WHERE uc.coupon_id = cc.coupon_id
            ORDER BY ue.occurred_at, uc.order_id
            LIMIT 1;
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
