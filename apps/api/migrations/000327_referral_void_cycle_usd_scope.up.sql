-- #2500: 紹介コード無効化でドル側の取消し範囲が広すぎる問題を直す。
-- ドルの紹介記録（commerce_referral_counts）にコードの列が無く、起点返金で
-- コードを無効化すると「その紹介者の、コード発行以降の購入」全部が取消し
-- 対象になっていた。旧制度で閉じた古いコードがあとから無効になると、
-- 新しいコードで数えた分まで取り消しえた。
-- 新規カウントには使われたコードを残し、取消し対象はそのコードで数えた
-- 購入だけに絞る。コードを特定できない既存記録（referral_code IS NULL）は
-- 従来の範囲（コード発行以降）で扱う。既存データは書き換えない（追加のみ）。
-- 円側（coaching_referral_counts / rewards）の取消し範囲は不変。

ALTER TABLE commerce_referral_counts
    ADD COLUMN referral_code text
        REFERENCES coaching_referral_codes(code) ON DELETE SET NULL;
CREATE INDEX commerce_referral_counts_referral_code_idx
    ON commerce_referral_counts (referral_code)
    WHERE referral_code IS NOT NULL;

CREATE OR REPLACE FUNCTION coaching_void_referral_cycle(cycle text) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    c coaching_referral_codes;
    reward coaching_referral_rewards;
    lot coaching_ticket_lots;
    pair_keys text[];
    g uuid;
BEGIN
    SELECT * INTO c FROM coaching_referral_codes WHERE code = cycle FOR NO KEY UPDATE;
    IF c.code IS NULL OR c.voided_at IS NOT NULL THEN
        RETURN;
    END IF;
    -- 先に voided を立てる。特典取消トリガー（coaching_reopen_referral_cycle）が
    -- この周を開き直さないための印でもある。
    UPDATE coaching_referral_codes
        SET closed_at = COALESCE(closed_at, now()), voided_at = now()
        WHERE code = cycle;
    -- 周のカウントは取り消し扱い。友達側の重複排除は消費しない。
    UPDATE coaching_referral_counts SET canceled_at = now()
        WHERE referral_code = cycle AND canceled_at IS NULL;


    -- 新制度（#2088）の grant も取り消す。pending／未使用は取消し、確保中は
    -- 戻し時に取消し、使用済みはそのまま（遡及取り立てなし、000280 と同じ）。
    -- 国内はこのコードのカウントに紐付く grant、USD はこのコードで
    -- 数えられた注文の grant が対象（#2500。コード未記録の既存カウントは
    -- 従来どおりコード発行以降で扱う）。
    FOR g IN
        SELECT gr.id FROM referral_grants gr
        JOIN coaching_referral_counts cnt ON cnt.review_payment_id = gr.review_payment_id
        WHERE cnt.referral_code = cycle AND gr.canceled_at IS NULL
          AND NOT EXISTS (SELECT FROM coaching_coupons cp WHERE cp.id = gr.coaching_coupon_id AND cp.status = 'used')
          AND NOT EXISTS (SELECT FROM commerce_coupons cp WHERE cp.coupon_id = gr.commerce_coupon_id AND cp.status = 'used')
        UNION
        SELECT gr.id FROM referral_grants gr
        JOIN commerce_referral_counts cc ON cc.order_id = gr.order_id
        WHERE cc.referrer_id = c.owner_id
          AND (cc.referral_code = cycle
               OR (cc.referral_code IS NULL
                   AND cc.purchased_at >= date_trunc('second', c.issued_at)))
          AND gr.canceled_at IS NULL
          AND NOT EXISTS (SELECT FROM coaching_coupons cp WHERE cp.id = gr.coaching_coupon_id AND cp.status = 'used')
          AND NOT EXISTS (SELECT FROM commerce_coupons cp WHERE cp.coupon_id = gr.commerce_coupon_id AND cp.status = 'used')
    LOOP
        PERFORM referral_cancel_grant(g, 'refund');
    END LOOP;

    -- 付与済み特典: 未使用クーポンは取り消し、確保中は qualifying_refund_at を
    -- 記録して戻すときに取り消す。使用済みはそのまま（遡及取り立てなし）。
    FOR reward IN
        SELECT * FROM coaching_referral_rewards
        WHERE referral_code = cycle AND canceled_at IS NULL
    LOOP
        IF reward.coupon_id IS NOT NULL THEN
            PERFORM 1 FROM coaching_coupons
                WHERE id IN (reward.coupon_id, reward.coupon_id_2) ORDER BY id FOR UPDATE;
            UPDATE coaching_coupons SET status = 'canceled', ended_at = now()
                WHERE id IN (reward.coupon_id, reward.coupon_id_2) AND status = 'unused';
            UPDATE coaching_referral_rewards SET qualifying_refund_at = now(),
                canceled_at = CASE WHEN NOT EXISTS (
                    SELECT FROM coaching_coupons
                    WHERE id IN (reward.coupon_id, reward.coupon_id_2)
                      AND status IN ('unused', 'reserved', 'used')
                ) THEN now() END
            WHERE coupon_id = reward.coupon_id;
        ELSIF reward.lot_id IS NOT NULL THEN
            SELECT * INTO lot FROM coaching_ticket_lots WHERE id = reward.lot_id FOR UPDATE;
            UPDATE coaching_referral_rewards SET qualifying_refund_at = now(),
                canceled_at = CASE WHEN lot.consumed = 0 AND lot.reserved = 0 THEN now() END
            WHERE lot_id = lot.id;
            IF lot.available > 0 THEN
                UPDATE coaching_ticket_lots SET available = 0, expired = expired + lot.available
                WHERE id = lot.id;
                INSERT INTO coaching_ticket_ledger(id, lot_id, operation_key, kind, available_delta, expired_delta)
                VALUES (gen_random_uuid(), lot.id, 'referral-cancel-' || lot.id, 'expire', -lot.available, lot.available)
                ON CONFLICT DO NOTHING;
            END IF;
        END IF;
    END LOOP;

    -- commerce（USD）側: このコードで数えた購入を含むペアを解消し
    -- （コード未記録の既存分は従来どおり発行以降、#2500）、
    -- pending / available のクーポンを取り消す。確保中・使用済みは尊重する
    -- （確保中は tick の戻しで取り消し、使用済みは遡及取り立てなし）。
    SELECT array_agg(pair_key ORDER BY pair_key) INTO pair_keys
        FROM commerce_coupon_pairs p
        WHERE p.referrer_id = c.owner_id AND NOT p.dissolved
          AND (EXISTS (SELECT FROM commerce_referral_counts cc
                       WHERE cc.pair_key = p.pair_key
                         AND (cc.referral_code = cycle
                              OR (cc.referral_code IS NULL
                                  AND cc.purchased_at >= date_trunc('second', c.issued_at))))
               OR (NOT EXISTS (SELECT FROM commerce_referral_counts cc
                               WHERE cc.pair_key = p.pair_key)
                   AND p.formed_at >= date_trunc('second', c.issued_at)));
    IF pair_keys IS NOT NULL THEN
        PERFORM 1 FROM commerce_coupon_pairs WHERE pair_key = ANY(pair_keys) ORDER BY pair_key FOR UPDATE;
        PERFORM 1 FROM commerce_coupons WHERE pair_key = ANY(pair_keys) ORDER BY coupon_id FOR UPDATE;
        INSERT INTO commerce_coupon_events(event_id, idempotency_key, coupon_id, kind, amount_minor, occurred_at)
        SELECT 'origin-void:' || coupon_id, 'origin-void:' || coupon_id, coupon_id, 'canceled', 0, now()
        FROM commerce_coupons
        WHERE pair_key = ANY(pair_keys) AND status IN ('pending', 'available')
        ON CONFLICT DO NOTHING;
        UPDATE commerce_coupons SET status = 'canceled', balance_minor = 0, updated_at = now()
            WHERE pair_key = ANY(pair_keys) AND status IN ('pending', 'available');
        UPDATE commerce_coupon_pairs SET dissolved = true, active = false, updated_at = now()
            WHERE pair_key = ANY(pair_keys);
    END IF;
    UPDATE commerce_referral_counts
        SET status = 'dissolved', pair_key = NULL, updated_at = now()
        WHERE referrer_id = c.owner_id AND status IN ('unpaired', 'paired', 'granted')
          AND (referral_code = cycle
               OR (referral_code IS NULL
                   AND purchased_at >= date_trunc('second', c.issued_at))
               OR pair_key = ANY(COALESCE(pair_keys, '{}')));
END
$$;
ALTER FUNCTION public.coaching_void_referral_cycle(text) SET search_path = 'public';

CREATE OR REPLACE FUNCTION coaching_cancel_referral_for_payment_intent(intent text) RETURNS void LANGUAGE plpgsql AS $$
DECLARE count_id uuid; origin_code text;
BEGIN
    FOR count_id IN
        SELECT a.id FROM coaching_referral_counts a
        JOIN coaching_ticket_purchases p ON p.id = a.ticket_purchase_id
        WHERE p.payment_intent_id = intent AND a.canceled_at IS NULL
        UNION
        SELECT a.id FROM coaching_referral_counts a
        JOIN review_payments p ON p.id = a.review_payment_id
        WHERE p.payment_intent_id = intent AND a.canceled_at IS NULL
    LOOP
        PERFORM coaching_cancel_referral_count(count_id);
    END LOOP;
    UPDATE referral_grants g SET chargeback_canceled_at = COALESCE(chargeback_canceled_at, now()),
        cancel_reason = 'chargeback'
    FROM review_payments p
    WHERE p.id = g.review_payment_id AND p.payment_intent_id = intent
      AND (g.canceled_at IS NOT NULL OR g.cancel_pending_at IS NOT NULL);
    FOR origin_code IN
        SELECT c.code FROM coaching_referral_codes c
        JOIN review_payments p ON p.id = c.origin_review_payment_id
        WHERE p.payment_intent_id = intent AND c.voided_at IS NULL
        UNION
        SELECT c.code FROM coaching_referral_codes c
        JOIN coaching_ticket_purchases p ON p.id = c.origin_ticket_purchase_id
        WHERE p.payment_intent_id = intent AND c.voided_at IS NULL
        UNION
        SELECT c.code FROM coaching_referral_codes c
        JOIN order_records r ON r.order_id = c.origin_order_id
        WHERE r.payment_id = intent AND c.voided_at IS NULL
    LOOP
        PERFORM coaching_void_referral_cycle(origin_code);
    END LOOP;

    -- 起点のチャージバックで取り消した grant（確保中の取消し待ち含む）にも
    -- 印を付け、運営勝ち（won）のときに復元できるようにする。
    UPDATE referral_grants g SET chargeback_canceled_at = COALESCE(g.chargeback_canceled_at, now()),
        cancel_reason = 'chargeback'
    FROM coaching_referral_counts cnt
    JOIN coaching_referral_codes c ON c.code = cnt.referral_code
    JOIN review_payments p ON p.id = c.origin_review_payment_id
    WHERE g.review_payment_id = cnt.review_payment_id AND p.payment_intent_id = intent
      AND (g.canceled_at IS NOT NULL OR g.cancel_pending_at IS NOT NULL);
    UPDATE referral_grants g SET chargeback_canceled_at = COALESCE(g.chargeback_canceled_at, now()),
        cancel_reason = 'chargeback'
    FROM commerce_referral_counts cc
    JOIN coaching_referral_codes c ON c.owner_id = cc.referrer_id
    JOIN order_records r ON r.order_id = c.origin_order_id
    WHERE g.order_id = cc.order_id AND r.payment_id = intent
      AND (cc.referral_code = c.code
           OR (cc.referral_code IS NULL
               AND cc.purchased_at >= date_trunc('second', c.issued_at)))
      AND (g.canceled_at IS NOT NULL OR g.cancel_pending_at IS NOT NULL);

    -- USD注文の grant も取り消す。
    PERFORM referral_cancel_grant(g.id, 'chargeback') FROM referral_grants g
    JOIN order_records r ON r.order_id = g.order_id
    WHERE r.payment_id = intent AND g.canceled_at IS NULL;
END $$;
ALTER FUNCTION public.coaching_cancel_referral_for_payment_intent(text) SET search_path = 'public';
