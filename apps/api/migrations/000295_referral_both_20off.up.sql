-- 紹介両方20%OFF（#2088）。発行済み25%・固定額は書き換えない。
-- #2095 が 000294 を使うため本 migration は 000295。マージ直列時に番号衝突が
-- あれば後続側を繰り下げる（payment-counts は latest-migration.sh が焼き込む）。
-- 既存表への制約付け直しは NOT VALID で追加し、検証は 000296 で行う
-- （追加と検証を分ける決まり、docs/cloud-run-deploy.md）。

ALTER TABLE coaching_coupons DROP CONSTRAINT coaching_coupons_terms_check,
    ADD CONSTRAINT coaching_coupons_terms_check CHECK (
        (discount_percent IS NULL AND amount_yen > 0) OR
        (discount_percent IN (20, 25) AND amount_yen = 0)) NOT VALID;
ALTER TABLE commerce_coupon_pairs DROP CONSTRAINT commerce_coupon_pairs_terms_check,
    ADD CONSTRAINT commerce_coupon_pairs_terms_check CHECK (
        (discount_percent IS NULL AND face_minor > 0 AND min_price_minor > 0) OR
        (discount_percent IN (20, 25) AND face_minor = 0 AND min_price_minor = 0)) NOT VALID;
ALTER TABLE commerce_coupons DROP CONSTRAINT commerce_coupons_terms_check,
    ADD CONSTRAINT commerce_coupons_terms_check CHECK (
        (discount_percent IS NULL AND face_minor > 0 AND min_price_minor > 0 AND balance_minor + reserved_minor <= face_minor) OR
        (discount_percent IN (20, 25) AND face_minor = 0 AND min_price_minor = 0 AND balance_minor = 0)) NOT VALID;

-- 国内クーポンに pending（履行完了＋48時間期限判定待ち）を足す。
ALTER TABLE coaching_coupons DROP CONSTRAINT coaching_coupons_status_check,
    ADD CONSTRAINT coaching_coupons_status_check
        CHECK (status IN ('pending', 'unused', 'reserved', 'used', 'expired', 'canceled')) NOT VALID;

-- USD カウントの新規状態 granted（ペアではなく1人ごとに付与済み）。
ALTER TABLE commerce_referral_counts DROP CONSTRAINT commerce_referral_counts_status_check,
    ADD CONSTRAINT commerce_referral_counts_status_check
        CHECK (status IN ('unpaired', 'paired', 'dissolved', 'aged_out', 'granted')) NOT VALID;

-- 割引スナップショット（種別・率・額・相殺・帰属）。coupon_discount_yen /
-- coupon_cents は実割引額（相殺後）を従来どおり保持する。
ALTER TABLE review_requests
    ADD COLUMN discount_kind text CHECK (discount_kind IN ('coupon', 'referral_code')),
    ADD COLUMN discount_percent_snapshot smallint,
    ADD COLUMN discount_gross_yen integer NOT NULL DEFAULT 0,
    ADD COLUMN offset_applied_yen integer NOT NULL DEFAULT 0,
    ADD COLUMN referral_referrer_id uuid,
    ADD COLUMN referral_code_snapshot text;
ALTER TABLE commerce_us_checkouts
    ADD COLUMN discount_kind text CHECK (discount_kind IN ('coupon', 'referral_code')),
    ADD COLUMN discount_percent_snapshot smallint,
    ADD COLUMN discount_gross_cents bigint NOT NULL DEFAULT 0,
    ADD COLUMN offset_applied_cents bigint NOT NULL DEFAULT 0,
    ADD COLUMN referral_referrer_id uuid;
-- 紹介コード割引（coupon_id なし・coupon_cents>0）と相殺で実割引0の
-- クーポン（coupon_id あり・coupon_cents=0）を許す。
DO $$ DECLARE c text; BEGIN
    SELECT conname INTO c FROM pg_constraint
    WHERE conrelid = 'commerce_us_checkouts'::regclass AND contype = 'c'
      AND pg_get_constraintdef(oid) LIKE '%coupon_id%coupon_cents%';
    IF c IS NOT NULL THEN
        EXECUTE format('ALTER TABLE commerce_us_checkouts DROP CONSTRAINT %I', c);
    END IF;
END $$;

-- 友達1人ごとの付与台帳。pending→available（履行完了＋48時間期限後）、
-- 返金・期限切れ・チャージバックで canceled、使用済みは相殺記録。
CREATE TABLE referral_grants (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    referrer_id uuid REFERENCES profiles(id) ON DELETE SET NULL,
    buyer_id uuid REFERENCES profiles(id) ON DELETE SET NULL,
    currency text NOT NULL CHECK (currency IN ('JPY', 'USD')),
    discount_percent smallint NOT NULL DEFAULT 20 CHECK (discount_percent IN (20, 25)),
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'available', 'canceled')),
    source_kind text NOT NULL,
    source_id text NOT NULL UNIQUE,
    review_request_id uuid REFERENCES review_requests(id) ON DELETE SET NULL,
    review_payment_id uuid REFERENCES review_payments(id) ON DELETE SET NULL,
    order_id text,
    coaching_coupon_id uuid UNIQUE REFERENCES coaching_coupons(id),
    commerce_coupon_id text UNIQUE REFERENCES commerce_coupons(coupon_id),
    cancel_pending_at timestamptz,
    offset_amount_minor bigint NOT NULL DEFAULT 0,
    available_at timestamptz,
    canceled_at timestamptz,
    cancel_reason text,
    chargeback_canceled_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX referral_grants_pair_active
    ON referral_grants(referrer_id, buyer_id) WHERE canceled_at IS NULL;
CREATE INDEX referral_grants_referrer_idx ON referral_grants(referrer_id, status);
CREATE INDEX referral_grants_pending_idx ON referral_grants(status) WHERE status = 'pending';
ALTER TABLE referral_grants ENABLE ROW LEVEL SECURITY;

CREATE TABLE referral_offsets (
    owner_id uuid NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    currency text NOT NULL CHECK (currency IN ('JPY', 'USD')),
    balance_minor bigint NOT NULL DEFAULT 0 CHECK (balance_minor >= 0),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (owner_id, currency)
);
ALTER TABLE referral_offsets ENABLE ROW LEVEL SECURITY;

CREATE TABLE referral_offset_events (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id uuid NOT NULL,
    currency text NOT NULL CHECK (currency IN ('JPY', 'USD')),
    delta_minor bigint NOT NULL,
    kind text NOT NULL,
    source_id text NOT NULL UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE referral_offset_events ENABLE ROW LEVEL SECURITY;

-- 相殺残高の増減（冪等。source_id が同じなら二重に動かさない）。
CREATE FUNCTION referral_offset_apply(p_owner uuid, p_currency text, p_delta bigint,
    p_kind text, p_source text) RETURNS bigint LANGUAGE plpgsql AS $$
DECLARE bal bigint;
BEGIN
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
ALTER FUNCTION public.referral_offset_apply(uuid, text, bigint, text, text) SET search_path = 'public';

-- grant 1件の取消し（返金・期限切れ・チャージバック共通、冪等）。
-- pending/unused は取り消し、reserved は戻し時に取り消す印、使用済みは相殺記録。
CREATE FUNCTION referral_cancel_grant(p_grant uuid, p_reason text) RETURNS void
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
            amt := COALESCE(amt, 0);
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
            amt := COALESCE(amt, 0);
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

-- チャージバック取消し（運営側の勝ち）で grant・相殺・期限を戻す。
CREATE FUNCTION referral_restore_grant(p_grant uuid) RETURNS void LANGUAGE plpgsql AS $$
DECLARE g referral_grants; span interval;
BEGIN
    SELECT * INTO g FROM referral_grants WHERE id = p_grant FOR UPDATE;
    IF g.id IS NULL OR g.chargeback_canceled_at IS NULL THEN RETURN; END IF;
    span := now() - g.chargeback_canceled_at;
    IF g.offset_amount_minor > 0 THEN
        PERFORM referral_offset_apply(g.referrer_id, g.currency, -g.offset_amount_minor,
            'chargeback_won_restore', 'grant-restore:' || g.id);
    END IF;
    IF g.coaching_coupon_id IS NOT NULL THEN
        UPDATE coaching_coupons SET
            status = CASE WHEN status = 'canceled' AND g.available_at IS NOT NULL THEN 'unused'
                          WHEN status = 'canceled' THEN 'pending' ELSE status END,
            ended_at = NULL,
            expires_at = CASE WHEN g.available_at IS NOT NULL THEN expires_at + span ELSE expires_at END
        WHERE id = g.coaching_coupon_id;
    END IF;
    IF g.commerce_coupon_id IS NOT NULL THEN
        UPDATE commerce_coupons SET
            status = CASE WHEN status = 'canceled' AND g.available_at IS NOT NULL THEN 'available'
                          WHEN status = 'canceled' THEN 'pending' ELSE status END,
            expires_at = CASE WHEN g.available_at IS NOT NULL AND expires_at IS NOT NULL
                              THEN expires_at + span ELSE expires_at END,
            updated_at = now()
        WHERE coupon_id = g.commerce_coupon_id;
    END IF;
    UPDATE referral_grants SET
        status = CASE WHEN available_at IS NOT NULL THEN 'available' ELSE 'pending' END,
        canceled_at = NULL, cancel_reason = NULL, cancel_pending_at = NULL,
        chargeback_canceled_at = NULL, offset_amount_minor = 0, updated_at = now()
    WHERE id = g.id;
    -- カウントも戻す（同じ友達を再び数えないため）。
    UPDATE coaching_referral_counts SET canceled_at = NULL
    WHERE review_payment_id = g.review_payment_id AND canceled_at IS NOT NULL;
    UPDATE commerce_referral_counts SET status = 'granted', updated_at = now()
    WHERE order_id = g.order_id AND status = 'dissolved';
END $$;
ALTER FUNCTION public.referral_restore_grant(uuid) SET search_path = 'public';

REVOKE EXECUTE ON FUNCTION public.referral_offset_apply(uuid, text, bigint, text, text) FROM PUBLIC;
REVOKE EXECUTE ON FUNCTION public.referral_cancel_grant(uuid, text) FROM PUBLIC;
REVOKE EXECUTE ON FUNCTION public.referral_restore_grant(uuid) FROM PUBLIC;
DO $$ BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT EXECUTE ON FUNCTION public.referral_offset_apply(uuid, text, bigint, text, text) TO track_talk_api;
        GRANT EXECUTE ON FUNCTION public.referral_cancel_grant(uuid, text) TO track_talk_api;
        GRANT EXECUTE ON FUNCTION public.referral_restore_grant(uuid) TO track_talk_api;
    END IF;
END $$;

-- カウント取消し（返金トリガー・チャージバック）に grant 取消しを足す。
-- 既存の特典（25%・固定額）処理は従来どおり。
CREATE OR REPLACE FUNCTION coaching_cancel_referral_count(count_id uuid) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    contribution coaching_referral_counts;
    reward coaching_referral_rewards;
    lot coaching_ticket_lots;
    coupon coaching_coupons;
    g uuid;
BEGIN
    SELECT * INTO contribution FROM coaching_referral_counts WHERE id = count_id;
    IF contribution.id IS NULL THEN RETURN; END IF;
    PERFORM 1 FROM coaching_referral_codes WHERE code = contribution.referral_code FOR NO KEY UPDATE;
    UPDATE coaching_referral_counts SET canceled_at = now() WHERE id = contribution.id AND canceled_at IS NULL;
    IF NOT FOUND THEN RETURN; END IF;
    FOR g IN SELECT id FROM referral_grants
             WHERE review_payment_id = contribution.review_payment_id AND canceled_at IS NULL
    LOOP
        PERFORM referral_cancel_grant(g, 'refund');
    END LOOP;
    SELECT * INTO reward FROM coaching_referral_rewards
        WHERE canceled_at IS NULL AND contribution.id IN (first_count_id, second_count_id);
    IF NOT FOUND THEN RETURN; END IF;
    IF reward.coupon_id IS NOT NULL THEN
        PERFORM 1 FROM coaching_coupons
            WHERE id IN (reward.coupon_id, reward.coupon_id_2) ORDER BY id FOR UPDATE;
        UPDATE coaching_coupons SET status = 'canceled', ended_at = now()
            WHERE id IN (reward.coupon_id, reward.coupon_id_2) AND status = 'unused';
        UPDATE coaching_referral_rewards SET qualifying_refund_at = now(),
            canceled_at = CASE WHEN NOT EXISTS (
                SELECT FROM coaching_coupons
                WHERE id IN (reward.coupon_id, reward.coupon_id_2)
                  AND status IN ('unused', 'reserved', 'used')) THEN now() END
        WHERE coupon_id = reward.coupon_id;
        RETURN;
    END IF;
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
END $$;
ALTER FUNCTION public.coaching_cancel_referral_count(uuid) SET search_path = 'public';

-- チャージバック取消しは理由を chargeback として記録し、勝ちで戻せるようにする。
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
      AND g.canceled_at IS NOT NULL;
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
    -- USD注文の grant も取り消す。
    PERFORM referral_cancel_grant(g.id, 'chargeback') FROM referral_grants g
    JOIN order_records r ON r.order_id = g.order_id
    WHERE r.payment_id = intent AND g.canceled_at IS NULL;
END $$;
ALTER FUNCTION public.coaching_cancel_referral_for_payment_intent(text) SET search_path = 'public';

-- 紹介者・購入者の退会で pending を取り消す（相殺・報酬回収記録は残す）。
CREATE FUNCTION referral_cancel_pending_on_withdraw() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE g uuid;
BEGIN
    FOR g IN SELECT id FROM referral_grants
             WHERE status = 'pending' AND (referrer_id = OLD.id OR buyer_id = OLD.id)
    LOOP
        PERFORM referral_cancel_grant(g, 'withdrawal');
    END LOOP;
    RETURN OLD;
END $$;
ALTER FUNCTION public.referral_cancel_pending_on_withdraw() SET search_path = 'public';
CREATE TRIGGER referral_cancel_pending_on_withdraw
    BEFORE DELETE ON profiles FOR EACH ROW
    EXECUTE FUNCTION referral_cancel_pending_on_withdraw();

-- 経過措置：進行中カウント（特典未付与・取消しなし・返金なし）1件ごとに
-- 20%OFFクーポン1枚を pending で付与対象にする。
DO $$
DECLARE a record; cid uuid;
BEGIN
    FOR a IN
        SELECT c.id, c.referrer_id, c.buyer_id, c.review_payment_id, p.request_id
        FROM coaching_referral_counts c
        JOIN review_payments p ON p.id = c.review_payment_id
        WHERE c.canceled_at IS NULL AND p.captured_at IS NOT NULL
          AND p.status IN ('captured', 'partially_refunded')
          AND NOT EXISTS (SELECT FROM coaching_referral_rewards r
                          WHERE c.id IN (r.first_count_id, r.second_count_id))
    LOOP
        cid := gen_random_uuid();
        INSERT INTO coaching_coupons(id, owner_id, source, amount_yen, discount_percent, status, expires_at)
        VALUES (cid, a.referrer_id, 'referral', 0, 20, 'pending', now() + interval '100 years');
        INSERT INTO referral_grants(referrer_id, buyer_id, currency, source_kind, source_id,
            review_request_id, review_payment_id, coaching_coupon_id)
        VALUES (a.referrer_id, a.buyer_id, 'JPY', 'legacy_count', 'legacy-count:' || a.id,
            a.request_id, a.review_payment_id, cid)
        ON CONFLICT DO NOTHING;
    END LOOP;
END $$;

-- 米国側の未ペア（365日以内）も1件ごとに pending 付与対象にする。
DO $$
DECLARE a record; cid text;
BEGIN
    FOR a IN
        SELECT * FROM commerce_referral_counts
        WHERE status = 'unpaired' AND purchased_at > now() - interval '365 days'
          AND NOT EXISTS (SELECT FROM commerce_orders o
                          WHERE o.order_id = commerce_referral_counts.order_id
                            AND o.state = 'canceled_refunded')
    LOOP
        cid := 'referral20:' || a.order_id;
        INSERT INTO commerce_coupons(coupon_id, owner_id, pair_key, currency, face_minor,
            min_price_minor, discount_percent, expiry_months, balance_minor, status,
            issued_at, available_at, expires_at)
        VALUES (cid, a.referrer_id, NULL, 'USD', 0, 0, 20, 6, 0, 'pending', now(), NULL, NULL)
        ON CONFLICT DO NOTHING;
        INSERT INTO referral_grants(referrer_id, buyer_id, currency, source_kind, source_id,
            order_id, commerce_coupon_id)
        VALUES (a.referrer_id, a.referee_id, 'USD', 'legacy_unpaired', 'legacy-unpaired:' || a.count_id,
            a.order_id, cid)
        ON CONFLICT DO NOTHING;
        UPDATE commerce_referral_counts SET status = 'granted', updated_at = now()
        WHERE count_id = a.count_id;
    END LOOP;
END $$;
