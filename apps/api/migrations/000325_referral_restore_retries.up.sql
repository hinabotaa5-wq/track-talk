-- 異議（チャージバック）に勝ったあとの紹介特典の復元に失敗した支払いを残し、毎分の処理で
-- 成功するまで復元し直すための表（本体 #2489）。これまでは失敗を捨てて Webhook に 200 を返し、
-- Stripe も再送しないため、特典が取り消されたまま残ることがあった。
-- 復元に成功した行は消す。再試行の上限を超えたら運営へ1回だけ知らせ（alerted_at）、その後も間隔をあけて試す。
-- 個人を特定する列は持たない（支払いの payment_intent と dispute の ID だけ）。
CREATE TABLE referral_restore_retries (
    payment_intent_id text PRIMARY KEY,
    dispute_id text NOT NULL DEFAULT '',
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    last_error text NOT NULL DEFAULT '',
    alerted_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE referral_restore_retries ENABLE ROW LEVEL SECURITY;
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE public.referral_restore_retries TO track_talk_api;
    END IF;
END $$;
