-- A08: durable USD checkout intent and application, independent of JPY review pricing.
CREATE TABLE commerce_us_checkouts (
    order_id text PRIMARY KEY REFERENCES commerce_orders(order_id),
    request_digest bytea NOT NULL CHECK (octet_length(request_digest) = 32),
    application jsonb NOT NULL CHECK (jsonb_typeof(application) = 'object'),
    video_public_ids text[] NOT NULL CHECK (cardinality(video_public_ids) BETWEEN 1 AND 6),
    billing_state text NOT NULL CHECK (billing_state ~ '^[A-Z]{2}$'),
    billing_zip text NOT NULL CHECK (billing_zip ~ '^[0-9]{5}(-[0-9]{4})?$'),
    declared_state text NOT NULL CHECK (declared_state ~ '^[A-Z]{2}$'),
    price_cents bigint NOT NULL CHECK (price_cents > 0),
    coupon_cents bigint NOT NULL CHECK (coupon_cents BETWEEN 0 AND price_cents),
    tax_cents bigint NOT NULL CHECK (tax_cents >= 0),
    total_cents bigint NOT NULL CHECK (total_cents > 0 AND total_cents = price_cents - coupon_cents + tax_cents),
    rate_bps bigint NOT NULL CHECK (rate_bps BETWEEN 0 AND 10000),
    coupon_id text,
    checkout_id text UNIQUE,
    closed_at timestamptz,
    CHECK ((coupon_id IS NOT NULL) = (coupon_cents > 0)),
    language text NOT NULL CHECK (language IN ('ja', 'en')),
    reserved_until timestamptz NOT NULL,
    stripe_expires_at timestamptz NOT NULL CHECK (stripe_expires_at >= reserved_until),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX commerce_us_checkouts_videos_idx ON commerce_us_checkouts USING gin (video_public_ids);
ALTER TABLE commerce_us_checkouts ENABLE ROW LEVEL SECURITY;

-- Serialize with the existing unused-media cleanup before accepting uploaded videos.
CREATE FUNCTION guard_retired_us_checkout_videos() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE media_id text;
BEGIN
    FOR media_id IN SELECT id FROM unnest(NEW.video_public_ids) AS video(id) ORDER BY id LOOP
        PERFORM pg_advisory_xact_lock(hashtextextended('media-retire:' || media_id, 0));
        IF EXISTS (SELECT 1 FROM cloudinary_retirements WHERE public_id = media_id) THEN
            RAISE EXCEPTION 'media has been retired' USING ERRCODE = '23514', CONSTRAINT = 'cloudinary_media_retired';
        END IF;
    END LOOP;
    RETURN NEW;
END;
$$;
CREATE TRIGGER guard_retired_media BEFORE INSERT OR UPDATE OF video_public_ids ON commerce_us_checkouts
    FOR EACH ROW EXECUTE FUNCTION guard_retired_us_checkout_videos();
