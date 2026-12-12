-- CM-01. Pricing-only BOJ rates; never accounting TTM. Six-digit up/down numbering.
-- Provisional next number after 000236: reconcile against main immediately before merge.
CREATE TABLE monthly_price_rate_state (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    last_month date CHECK (extract(day FROM last_month) = 1),
    usd_jpy_micros bigint NOT NULL CHECK (usd_jpy_micros BETWEEN 1000000 AND 1000000000),
    gbp_jpy_micros bigint NOT NULL CHECK (gbp_jpy_micros BETWEEN 1000000 AND 2000000000)
);
INSERT INTO monthly_price_rate_state(singleton, usd_jpy_micros, gbp_jpy_micros)
    VALUES (true, 160000000, 210000000);

CREATE TABLE monthly_price_rate_records (
    month date PRIMARY KEY CHECK (extract(day FROM month) = 1),
    record jsonb NOT NULL CHECK (
        jsonb_typeof(record) = 'object' AND
        record->>'purpose' IS NOT NULL AND record->>'purpose' = 'display_pricing'
    )
);

-- Internal data only: no anon/authenticated read or write policies.
ALTER TABLE monthly_price_rate_state ENABLE ROW LEVEL SECURITY;
ALTER TABLE monthly_price_rate_records ENABLE ROW LEVEL SECURITY;

CREATE FUNCTION monthly_price_rate_record_immutable() RETURNS trigger LANGUAGE plpgsql
    SET search_path = public AS $$
BEGIN
    RAISE EXCEPTION 'monthly price rate records are append-only';
END
$$;
CREATE TRIGGER monthly_price_rate_record_immutable
    BEFORE UPDATE OR DELETE ON monthly_price_rate_records
    FOR EACH ROW EXECUTE FUNCTION monthly_price_rate_record_immutable();
