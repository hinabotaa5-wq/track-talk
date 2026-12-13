-- 決済 E2E（Stripe テストモード、#1423 項目1）専用。CI の使い捨て DB にだけ流す。本番・ステージングの DB には流さない。
-- 申込みで選べるコーチを1人だけ入れる（受付中・報酬口座の条件を満たす国内コーチ）。
-- 何度流しても同じ結果になる。
BEGIN;

INSERT INTO profiles (id, event, events)
VALUES ('22222222-2222-4222-8222-222222222222', '100m', ARRAY['100m'])
ON CONFLICT (id) DO NOTHING;

INSERT INTO coach_profiles (profile_id, tier, events, best_record, achievements, years, status, reviewed_at, on_duty, payouts_enabled, name)
VALUES ('22222222-2222-4222-8222-222222222222', 'coach', ARRAY['100m'], '10秒50', 'E2E 用のコーチです。', 10, 'approved', now(), true, true, 'E2E コーチ')
ON CONFLICT (profile_id) DO UPDATE SET status = 'approved', on_duty = true, payouts_enabled = true;

-- 申込者（auth-stub.mjs の固定ユーザー）は日本居住の既存ユーザーとして扱う。
-- 購入資格判定（A02）で居住未申告のまま止まらないよう、日本申告を入れておく。
INSERT INTO profile_residences (user_id, country)
VALUES ('11111111-1111-4111-8111-111111111111', 'JP')
ON CONFLICT (user_id) DO NOTHING;

COMMIT;

-- CM-02: a purchase fixture needs an explicitly confirmed price. The legacy
-- writer's trigger records this as a JPY base, without a sale-price fallback.
INSERT INTO coach_prices(coach_id, plan, price_yen)
VALUES ('22222222-2222-4222-8222-222222222222', 'standard', 1000)
ON CONFLICT (coach_id, plan) DO UPDATE SET price_yen=EXCLUDED.price_yen;
