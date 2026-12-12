-- 紹介特典クーポンを ¥2,000×1枚から ¥1,000×2枚に分割する（本体 #1623、運営者決定 2026-12-12）。
-- 合計 ¥2,000 分・最低利用額 ¥3,000・1申込1枚・期限6か月・本人のみは不変（使用条件は API が強制する）。
-- 既存の発行済みクーポン（未使用の ¥2,000 を含む）はそのまま有効とし、この移行では額面・状態を変更しない。
-- 特典行は1行のまま、2枚目を coupon_id_2 で紐づける（取消しを2枚とも効かせるため）。

ALTER TABLE coaching_referral_rewards
    ADD COLUMN coupon_id_2 uuid UNIQUE REFERENCES coaching_coupons(id);

-- 制約の追加と検証は分ける決まり（docs/cloud-run-deploy.md）に従い、検証は 000236 で行う。
ALTER TABLE coaching_referral_rewards
    ADD CONSTRAINT coaching_referral_reward_coupon_id_2 CHECK (
        coupon_id_2 IS NULL OR (coupon_id IS NOT NULL AND coupon_id_2 <> coupon_id)
    ) NOT VALID;

-- 周の達成で ¥1,000 クーポンを2枚付与する（判定・紹介 ID の終了は 000222 の現行形のまま）。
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

-- カウント1件を取り消し、そのカウントで付与された特典を取り消す（000192 の形に2枚目を足した）。
-- クーポンは各枚ごとに、未使用なら取り消し、確保中なら申込を尊重して戻すときに取り消す
-- （API が qualifying_refund_at を見る）。使用済み・失効済みはそのまま。
-- 既存の ¥2,000×1枚（coupon_id_2 が NULL）の特典も従来どおり効く。
CREATE OR REPLACE FUNCTION coaching_cancel_referral_count(count_id uuid) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    contribution coaching_referral_counts;
    reward coaching_referral_rewards;
    lot coaching_ticket_lots;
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
