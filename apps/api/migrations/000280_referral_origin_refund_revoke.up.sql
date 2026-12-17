-- 紹介の起点購入が全額返金・チャージバックされたら、周と付与済み未使用クーポンを
-- 取り消す（本体 #1961、穴調査2026-12-17 軸3 指摘3-2）。
-- 従来は友達側カウントの返金だけが取り消され、起点返金では周も特典も残ったため、
-- 「起点購入→capture→返金→友達2人購入→上限なし25%OFF付与」が成立していた。
-- 使用済みクーポンは遡って取り立てない。確保中は申込を尊重し、戻すときに取り消す
-- （友達側返金と同じ扱い）。部分返金では取り消さない（既存の境界仕様）。

-- USD起点を注文に紐付ける。起点は review支払い / ticket購入 / USD注文のうち最大1つ。
-- 既存表への制約は NOT VALID で足し、検証は 000281 で分ける（#1468 の分割決まり）。
ALTER TABLE coaching_referral_codes
    ADD COLUMN origin_order_id text UNIQUE REFERENCES commerce_orders(order_id) ON DELETE SET NULL,
    DROP CONSTRAINT coaching_referral_code_origin,
    ADD CONSTRAINT coaching_referral_code_origin
        CHECK (num_nonnulls(origin_ticket_purchase_id, origin_review_payment_id, origin_order_id) <= 1) NOT VALID;

-- 周を無効化する共通処理。起点の仮押さえ解放・全額返金・チャージバック・USD全額返金の
-- 全てから呼ぶ。冪等（voided_at が入っていれば無操作）。
CREATE FUNCTION coaching_void_referral_cycle(cycle text) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    c coaching_referral_codes;
    reward coaching_referral_rewards;
    lot coaching_ticket_lots;
    pair_keys text[];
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

    -- commerce（USD）側: この周の期間（紹介ID発行以降）に成立したペアを解消し、
    -- pending / available のクーポンを取り消す。確保中・使用済みは尊重する
    -- （確保中は tick の戻しで取り消し、使用済みは遡及取り立てなし）。
    SELECT array_agg(pair_key ORDER BY pair_key) INTO pair_keys
        FROM commerce_coupon_pairs
        WHERE referrer_id = c.owner_id AND formed_at >= date_trunc('second', c.issued_at) AND NOT dissolved;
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
        WHERE referrer_id = c.owner_id AND status IN ('unpaired', 'paired')
          AND (purchased_at >= date_trunc('second', c.issued_at) OR pair_key = ANY(COALESCE(pair_keys, '{}')));
END
$$;
ALTER FUNCTION public.coaching_void_referral_cycle(text) SET search_path = 'public';

-- USD注文が起点の周を無効化する（全額返金確定時に API が呼ぶ）。
CREATE FUNCTION coaching_void_referral_origin_order(order_id text) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    cycle text;
BEGIN
    SELECT code INTO cycle FROM coaching_referral_codes WHERE origin_order_id = order_id;
    IF cycle IS NOT NULL THEN
        PERFORM coaching_void_referral_cycle(cycle);
    END IF;
END
$$;
ALTER FUNCTION public.coaching_void_referral_origin_order(text) SET search_path = 'public';

REVOKE EXECUTE ON FUNCTION public.coaching_void_referral_cycle(text) FROM PUBLIC;
REVOKE EXECUTE ON FUNCTION public.coaching_void_referral_origin_order(text) FROM PUBLIC;
DO $$
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT EXECUTE ON FUNCTION public.coaching_void_referral_cycle(text) TO track_talk_api;
        GRANT EXECUTE ON FUNCTION public.coaching_void_referral_origin_order(text) TO track_talk_api;
    END IF;
END
$$;

-- 起点発行に USD注文の形を足す（既存の4引数形は互換のため残す）。
CREATE FUNCTION coaching_issue_referral_code(owner uuid, source text, ticket_id uuid, payment_id uuid, order_id text)
RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    alphabet constant text := '23456789ABCDEFGHJKLMNPQRSTUVWXYZ';
    entropy bytea;
    candidate text;
BEGIN
    IF EXISTS (SELECT FROM coaching_referral_codes
               WHERE origin_ticket_purchase_id = ticket_id
                  OR origin_review_payment_id = payment_id
                  OR origin_order_id = order_id) THEN
        RETURN;
    END IF;
    WHILE NOT EXISTS (SELECT FROM coaching_referral_codes WHERE owner_id = owner AND closed_at IS NULL) LOOP
        entropy := uuid_send(gen_random_uuid());
        SELECT string_agg(substr(alphabet, 1 + get_byte(entropy, n) % length(alphabet), 1), '' ORDER BY n)
            INTO candidate FROM generate_series(0, 5) n;
        INSERT INTO coaching_referral_codes(owner_id, code, issued_by, origin_ticket_purchase_id, origin_review_payment_id, origin_order_id)
        VALUES (owner, candidate, source, ticket_id, payment_id, order_id) ON CONFLICT DO NOTHING;
    END LOOP;
END
$$;
ALTER FUNCTION public.coaching_issue_referral_code(uuid, text, uuid, uuid, text) SET search_path = 'public';
REVOKE EXECUTE ON FUNCTION public.coaching_issue_referral_code(uuid, text, uuid, uuid, text) FROM PUBLIC;
DO $$
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT EXECUTE ON FUNCTION public.coaching_issue_referral_code(uuid, text, uuid, uuid, text) TO track_talk_api;
    END IF;
END
$$;

CREATE OR REPLACE FUNCTION coaching_issue_referral_code(owner uuid, source text, ticket_id uuid, payment_id uuid)
RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    PERFORM coaching_issue_referral_code(owner, source, ticket_id, payment_id, NULL);
END
$$;
ALTER FUNCTION public.coaching_issue_referral_code(uuid, text, uuid, uuid) SET search_path = 'public';

-- 付与判定: 起点が全額返金済みなら付与しない（000273 の形に起点の返金確認を足す）。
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
    -- 起点購入の支払いが確定し、全額返金されていないこと
    -- （パックは支払い完了かつ全額返金未満、単発は capture 済みかつ全額返金でない、
    -- USD注文は支払い済みかつ全額返金状態でない。部分返金では付与を止めない）。
    IF c.origin_ticket_purchase_id IS NOT NULL AND NOT EXISTS (
        SELECT FROM coaching_ticket_purchases
        WHERE id = c.origin_ticket_purchase_id AND paid_at IS NOT NULL AND refunded_yen < amount_yen
    ) OR c.origin_review_payment_id IS NOT NULL AND NOT EXISTS (
        SELECT FROM review_payments
        WHERE id = c.origin_review_payment_id AND captured_at IS NOT NULL
          AND status IN ('captured', 'partially_refunded')
    ) OR c.origin_order_id IS NOT NULL AND NOT EXISTS (
        SELECT FROM commerce_orders
        WHERE order_id = c.origin_order_id AND paid_at IS NOT NULL
          AND state <> 'canceled_refunded'
    ) THEN
        RETURN NULL;
    END IF;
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
ALTER FUNCTION public.coaching_grant_referral(text) SET search_path = 'public';

-- 返金トリガー: カウント取消（既存）に加え、起点の全額返金で周を無効化する。
CREATE OR REPLACE FUNCTION coaching_cancel_referral() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    count_id uuid;
    origin_code text;
BEGIN
    IF TG_TABLE_NAME = 'review_payments' THEN
        -- 起点購入の仮押さえが解放された（本人の支払いが発生しなかった）なら、その周を無効にする。
        IF NEW.status = 'canceled' AND OLD.status = 'authorized' THEN
            SELECT code INTO origin_code FROM coaching_referral_codes
                WHERE origin_review_payment_id = NEW.id;
            IF origin_code IS NOT NULL THEN
                PERFORM coaching_void_referral_cycle(origin_code);
            END IF;
            RETURN NEW;
        END IF;
        IF NEW.status <> 'refunded' OR OLD.status = 'refunded' THEN
            RETURN NEW;
        END IF;
        SELECT id INTO count_id FROM coaching_referral_counts WHERE review_payment_id = NEW.id;
        SELECT code INTO origin_code FROM coaching_referral_codes
            WHERE origin_review_payment_id = NEW.id;
    ELSE
        IF NEW.refunded_yen <= OLD.refunded_yen THEN
            RETURN NEW;
        END IF;
        SELECT id INTO count_id FROM coaching_referral_counts WHERE ticket_purchase_id = NEW.id;
        -- 旧チケット起点は全額返金に達した時点で周を無効化する（部分返金ではしない）。
        IF NEW.refunded_yen >= NEW.amount_yen THEN
            SELECT code INTO origin_code FROM coaching_referral_codes
                WHERE origin_ticket_purchase_id = NEW.id;
        END IF;
    END IF;
    IF count_id IS NOT NULL THEN
        PERFORM coaching_cancel_referral_count(count_id);
    END IF;
    IF origin_code IS NOT NULL THEN
        PERFORM coaching_void_referral_cycle(origin_code);
    END IF;
    RETURN NEW;
END
$$;
ALTER FUNCTION public.coaching_cancel_referral() SET search_path = 'public';

-- チャージバック: カウント取消（既存）に加え、起点支払い・起点注文の周を無効化する。
CREATE OR REPLACE FUNCTION coaching_cancel_referral_for_payment_intent(intent text) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    count_id uuid;
    origin_code text;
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
END
$$;
ALTER FUNCTION public.coaching_cancel_referral_for_payment_intent(text) SET search_path = 'public';

-- 特典が取り消されたら周を開き直す（000170）。ただし起点返金で無効になった周は開き直さない。
CREATE OR REPLACE FUNCTION coaching_reopen_referral_cycle() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.canceled_at IS NOT NULL OR NEW.canceled_at IS NULL OR NEW.referral_code IS NULL THEN
        RETURN NEW;
    END IF;
    BEGIN
        UPDATE coaching_referral_codes c SET closed_at = NULL
        WHERE c.code = NEW.referral_code AND c.closed_at IS NOT NULL AND c.voided_at IS NULL
          AND NOT EXISTS (
            SELECT FROM coaching_referral_codes o WHERE o.owner_id = c.owner_id AND o.closed_at IS NULL
        );
    EXCEPTION WHEN unique_violation THEN
        NULL;
    END;
    RETURN NEW;
END
$$;
ALTER FUNCTION public.coaching_reopen_referral_cycle() SET search_path = 'public';

-- 既存分: 起点が既に全額返金済みの周を無効化し、未使用クーポンを取り消す
-- （使用済みはそのまま。USD起点は注文と紐付いていない既存行を特定できないため対象外）。
DO $$
DECLARE
    cycle text;
BEGIN
    FOR cycle IN
        SELECT c.code FROM coaching_referral_codes c
        JOIN review_payments p ON p.id = c.origin_review_payment_id
        WHERE p.status = 'refunded' AND c.voided_at IS NULL
        UNION
        SELECT c.code FROM coaching_referral_codes c
        JOIN coaching_ticket_purchases p ON p.id = c.origin_ticket_purchase_id
        WHERE p.refunded_yen >= p.amount_yen AND c.voided_at IS NULL
    LOOP
        PERFORM coaching_void_referral_cycle(cycle);
    END LOOP;
END
$$;
