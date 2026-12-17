-- 000278 の巻き戻し。関数を旧形へ戻し、USD起点の列を落とす。
-- 無効化済みの周・取り消し済みクーポンのデータは戻さない。

CREATE OR REPLACE FUNCTION coaching_issue_referral_code(owner uuid, source text, ticket_id uuid, payment_id uuid)
RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    alphabet constant text := '23456789ABCDEFGHJKLMNPQRSTUVWXYZ';
    entropy bytea;
    candidate text;
BEGIN
    IF EXISTS (SELECT FROM coaching_referral_codes
               WHERE origin_ticket_purchase_id = ticket_id OR origin_review_payment_id = payment_id) THEN
        RETURN;
    END IF;
    WHILE NOT EXISTS (SELECT FROM coaching_referral_codes WHERE owner_id = owner AND closed_at IS NULL) LOOP
        entropy := uuid_send(gen_random_uuid());
        SELECT string_agg(substr(alphabet, 1 + get_byte(entropy, n) % length(alphabet), 1), '' ORDER BY n)
            INTO candidate FROM generate_series(0, 5) n;
        INSERT INTO coaching_referral_codes(owner_id, code, issued_by, origin_ticket_purchase_id, origin_review_payment_id)
        VALUES (owner, candidate, source, ticket_id, payment_id) ON CONFLICT DO NOTHING;
    END LOOP;
END
$$;
ALTER FUNCTION public.coaching_issue_referral_code(uuid, text, uuid, uuid) SET search_path = 'public';

DROP FUNCTION public.coaching_issue_referral_code(uuid, text, uuid, uuid, text);
DROP FUNCTION public.coaching_void_referral_origin_order(text);
DROP FUNCTION public.coaching_void_referral_cycle(text);

ALTER TABLE coaching_referral_codes
    DROP CONSTRAINT coaching_referral_code_origin,
    DROP COLUMN origin_order_id,
    ADD CONSTRAINT coaching_referral_code_origin
        CHECK (num_nonnulls(origin_ticket_purchase_id, origin_review_payment_id) <= 1);

-- 付与判定を 000273 の形へ戻す。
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
    IF c.origin_ticket_purchase_id IS NOT NULL AND NOT EXISTS (
        SELECT FROM coaching_ticket_purchases WHERE id = c.origin_ticket_purchase_id AND paid_at IS NOT NULL
    ) OR c.origin_review_payment_id IS NOT NULL AND NOT EXISTS (
        SELECT FROM review_payments WHERE id = c.origin_review_payment_id AND captured_at IS NOT NULL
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

-- 返金トリガーを 000170 の形へ戻す。
CREATE OR REPLACE FUNCTION coaching_cancel_referral() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    count_id uuid;
    origin_code text;
BEGIN
    IF TG_TABLE_NAME = 'review_payments' THEN
        IF NEW.status = 'canceled' AND OLD.status = 'authorized' THEN
            SELECT code INTO origin_code FROM coaching_referral_codes
                WHERE origin_review_payment_id = NEW.id AND closed_at IS NULL FOR NO KEY UPDATE;
            IF origin_code IS NOT NULL THEN
                UPDATE coaching_referral_codes SET closed_at = now(), voided_at = now() WHERE code = origin_code;
                UPDATE coaching_referral_counts SET canceled_at = now()
                    WHERE referral_code = origin_code AND canceled_at IS NULL;
            END IF;
            RETURN NEW;
        END IF;
        IF NEW.status <> 'refunded' OR OLD.status = 'refunded' THEN
            RETURN NEW;
        END IF;
        SELECT id INTO count_id FROM coaching_referral_counts WHERE review_payment_id = NEW.id;
    ELSE
        IF NEW.refunded_yen <= OLD.refunded_yen THEN
            RETURN NEW;
        END IF;
        SELECT id INTO count_id FROM coaching_referral_counts WHERE ticket_purchase_id = NEW.id;
    END IF;
    IF count_id IS NOT NULL THEN
        PERFORM coaching_cancel_referral_count(count_id);
    END IF;
    RETURN NEW;
END
$$;
ALTER FUNCTION public.coaching_cancel_referral() SET search_path = 'public';

CREATE OR REPLACE FUNCTION coaching_cancel_referral_for_payment_intent(intent text) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    count_id uuid;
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
END
$$;
ALTER FUNCTION public.coaching_cancel_referral_for_payment_intent(text) SET search_path = 'public';

CREATE OR REPLACE FUNCTION coaching_reopen_referral_cycle() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.canceled_at IS NOT NULL OR NEW.canceled_at IS NULL OR NEW.referral_code IS NULL THEN
        RETURN NEW;
    END IF;
    BEGIN
        UPDATE coaching_referral_codes c SET closed_at = NULL
        WHERE c.code = NEW.referral_code AND c.closed_at IS NOT NULL AND NOT EXISTS (
            SELECT FROM coaching_referral_codes o WHERE o.owner_id = c.owner_id AND o.closed_at IS NULL
        );
    EXCEPTION WHEN unique_violation THEN
        NULL;
    END;
    RETURN NEW;
END
$$;
ALTER FUNCTION public.coaching_reopen_referral_cycle() SET search_path = 'public';
