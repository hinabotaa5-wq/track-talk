-- One category per application or financial record. Copying the category
-- on checkout/capture lets each link expire with its own parent row.
CREATE TABLE purchase_sources (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    request_id uuid UNIQUE REFERENCES review_requests(id) ON DELETE CASCADE,
    payment_id uuid UNIQUE REFERENCES review_payments(id) ON DELETE CASCADE,
    checkout_order_id text UNIQUE REFERENCES commerce_us_checkouts(order_id) ON DELETE CASCADE,
    order_id text UNIQUE REFERENCES order_records(order_id) ON DELETE CASCADE,
    source text NOT NULL CHECK (source IN ('ad','dm','share')),
    CHECK (num_nonnulls(request_id, payment_id, checkout_order_id, order_id) = 1)
);
ALTER TABLE purchase_sources ENABLE ROW LEVEL SECURITY;
DO $$
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT SELECT, INSERT ON TABLE public.purchase_sources TO track_talk_api;
    END IF;
END
$$;
