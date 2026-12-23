-- Retained independently of profiles and order retention. One economic event,
-- even when Stripe delivers both refund.updated and charge.refunded.
CREATE TABLE usd_reward_events (
    event_key text PRIMARY KEY,
    order_id text NOT NULL,
    unit_id text NOT NULL DEFAULT '',
    kind text NOT NULL CHECK (kind IN ('unit','refund','lost','won','review')),
    cash_minor bigint NOT NULL CHECK (cash_minor >= 0),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX usd_reward_events_order_idx ON usd_reward_events(order_id);
ALTER TABLE usd_reward_events ENABLE ROW LEVEL SECURITY;

-- Keep automatic deductions separate from manual quality reductions, so
-- reversing a lost dispute cannot undo an unrelated manual adjustment.
CREATE TABLE usd_reward_adjustments (
    reward_id uuid PRIMARY KEY,
    applied_minor bigint NOT NULL CHECK (applied_minor >= 0),
    recovery_required boolean NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE usd_reward_adjustments ENABLE ROW LEVEL SECURITY;

DO $$
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT SELECT, INSERT, UPDATE ON TABLE public.usd_reward_events, public.usd_reward_adjustments TO track_talk_api;
    END IF;
END
$$;
