-- CM-02, provisional number after CM-01/000237. Reconcile immediately before merge.
-- Sidecars preserve the existing application IDs, approval lifecycle and legacy
-- JPY order snapshots. Historical prices are not reverse-converted to guessed FX.
CREATE TABLE coach_base_price_applications (
    application_id uuid PRIMARY KEY REFERENCES coach_price_applications(id) ON DELETE CASCADE,
    currency text NOT NULL CHECK (currency IN ('JPY', 'USD', 'GBP')),
    amount_minor bigint NOT NULL CHECK (amount_minor >= 500 AND amount_minor <= 200000000000)
);
CREATE TABLE coach_invite_base_prices (
 code text NOT NULL REFERENCES coach_invite_codes(code) ON DELETE CASCADE,
 plan text NOT NULL CHECK(plan IN ('standard','premium')),
 currency text NOT NULL CHECK(currency IN ('JPY','USD','GBP')),
 amount_minor bigint NOT NULL CHECK(amount_minor >= 500 AND amount_minor <= 200000000000),
 PRIMARY KEY(code,plan)
);
CREATE TABLE coach_base_prices (
    coach_id uuid NOT NULL REFERENCES coach_profiles(profile_id) ON DELETE CASCADE,
    plan text NOT NULL CHECK (plan IN ('standard', 'premium')),
    currency text NOT NULL CHECK (currency IN ('JPY', 'USD', 'GBP')),
    amount_minor bigint NOT NULL CHECK (amount_minor >= 500 AND amount_minor <= 200000000000),
    PRIMARY KEY (coach_id, plan)
);
INSERT INTO coach_base_price_applications SELECT id, 'JPY', price_yen FROM coach_price_applications;
INSERT INTO coach_base_prices SELECT coach_id, plan, 'JPY', price_yen FROM coach_prices;

-- Only the five operator-confirmed initial single prices. Bind the unique
-- existing approved profile once; runtime pricing never matches display names.
-- Unknown coaches get no invented/default price. Nigel/黒木 remain unconfirmed.
DO $$
DECLARE initial record; coach uuid; matches integer;
BEGIN
    FOR initial IN SELECT * FROM (VALUES
        ('松尾祐輝', 'JPY', 1000::bigint), ('Glenn', 'USD', 5000),
        ('Cravon', 'USD', 5000), ('Elliot', 'GBP', 2500), ('Marcellus', 'USD', 2000)
    ) AS v(name_key, currency, amount_minor) LOOP
        SELECT count(*), (array_agg(profile_id))[1] INTO matches, coach FROM coach_profiles
        WHERE status='approved' AND (name=initial.name_key OR split_part(name, ' ', 1)=initial.name_key);
        IF matches > 1 THEN RAISE EXCEPTION 'ambiguous initial base price profile'; END IF;
        IF matches = 1 THEN
            INSERT INTO coach_base_prices VALUES (coach, 'standard', initial.currency, initial.amount_minor)
            ON CONFLICT (coach_id, plan) DO UPDATE SET currency=EXCLUDED.currency, amount_minor=EXCLUDED.amount_minor;
        END IF;
    END LOOP;
    DELETE FROM coach_base_prices b USING coach_profiles c WHERE b.coach_id=c.profile_id
        AND (split_part(c.name, ' ', 1)='Nigel' OR c.name LIKE '黒木%');
END $$;

CREATE TABLE coach_price_exceptions (
    rule text PRIMARY KEY CHECK (rule='elliot_initial_jpy'),
    coach_id uuid NOT NULL UNIQUE REFERENCES coach_profiles(profile_id) ON DELETE CASCADE,
    country text NOT NULL CHECK (country='JP'),
    plan text NOT NULL CHECK (plan='standard'),
    amount_minor bigint NOT NULL CHECK (amount_minor=5250),
    ended_at timestamptz
);
INSERT INTO coach_price_exceptions(rule,coach_id,country,plan,amount_minor,ended_at)
SELECT 'elliot_initial_jpy', c.profile_id, 'JP','standard',5250,
    CASE WHEN s.gbp_jpy_micros <> 210000000 OR EXISTS (
        SELECT 1 FROM monthly_price_rate_records r WHERE (r.record->'rates'->>'gbp_jpy_micros')::bigint <> 210000000
    ) THEN now() END
FROM coach_profiles c CROSS JOIN monthly_price_rate_state s
WHERE c.status='approved' AND (c.name='Elliot' OR split_part(c.name,' ',1)='Elliot');

-- A rate finalization ends the exception atomically, for both monthly and
-- operator rate updates. Returning to 210 cannot clear the recorded end.
CREATE FUNCTION end_initial_coach_price_exception() RETURNS trigger LANGUAGE plpgsql SET search_path=public AS $$
BEGIN
    IF NEW.gbp_jpy_micros <> 210000000 THEN
        UPDATE coach_price_exceptions SET ended_at=now() WHERE ended_at IS NULL;
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER end_initial_coach_price_exception AFTER UPDATE ON monthly_price_rate_state
    FOR EACH ROW EXECUTE FUNCTION end_initial_coach_price_exception();
CREATE FUNCTION prevent_price_exception_revival() RETURNS trigger LANGUAGE plpgsql SET search_path=public AS $$
BEGIN
    IF OLD.ended_at IS NOT NULL AND NEW IS DISTINCT FROM OLD THEN
        RAISE EXCEPTION 'ended price exception is immutable';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER prevent_price_exception_revival BEFORE UPDATE ON coach_price_exceptions
    FOR EACH ROW EXECUTE FUNCTION prevent_price_exception_revival();

-- Legacy yen-only writers (application/invite forms) stay explicit JPY. The
-- base-price API replaces this row within the same locked transaction.
CREATE FUNCTION sync_coach_base_price_application() RETURNS trigger LANGUAGE plpgsql SET search_path=public AS $$
BEGIN
    IF TG_OP='INSERT' OR NEW.price_yen IS DISTINCT FROM OLD.price_yen THEN
        INSERT INTO coach_base_price_applications VALUES (NEW.id,'JPY',NEW.price_yen)
        ON CONFLICT(application_id) DO UPDATE SET currency='JPY',amount_minor=EXCLUDED.amount_minor;
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER sync_coach_base_price_application AFTER INSERT OR UPDATE ON coach_price_applications
    FOR EACH ROW EXECUTE FUNCTION sync_coach_base_price_application();
CREATE FUNCTION sync_coach_base_price() RETURNS trigger LANGUAGE plpgsql SET search_path=public AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        DELETE FROM coach_base_prices WHERE coach_id=OLD.coach_id AND plan=OLD.plan;
        RETURN OLD;
    END IF;
    INSERT INTO coach_base_prices(coach_id,plan,currency,amount_minor)
    SELECT NEW.coach_id,NEW.plan,b.currency,b.amount_minor FROM coach_base_price_applications b
    WHERE b.application_id=NEW.application_id
    ON CONFLICT(coach_id,plan) DO UPDATE SET currency=EXCLUDED.currency,amount_minor=EXCLUDED.amount_minor;
    -- Direct legacy insert/update, including existing internal administration.
    IF NOT FOUND THEN
        INSERT INTO coach_base_prices VALUES (NEW.coach_id,NEW.plan,'JPY',NEW.price_yen)
        ON CONFLICT(coach_id,plan) DO UPDATE SET currency='JPY',amount_minor=EXCLUDED.amount_minor;
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER sync_coach_base_price AFTER INSERT OR UPDATE OR DELETE ON coach_prices
    FOR EACH ROW EXECUTE FUNCTION sync_coach_base_price();
ALTER TABLE coach_base_price_applications ENABLE ROW LEVEL SECURITY;
ALTER TABLE coach_base_prices ENABLE ROW LEVEL SECURITY;
ALTER TABLE coach_price_exceptions ENABLE ROW LEVEL SECURITY;

ALTER TABLE coach_invite_base_prices ENABLE ROW LEVEL SECURITY;
