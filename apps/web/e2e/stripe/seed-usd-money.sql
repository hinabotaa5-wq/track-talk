-- 返金・部分返金・チャージバック演習の USD E2E（本体 #2075）専用。CI の使い捨て DB にだけ流す。本番・ステージングの DB には流さない。
-- seed-usd.sql のあとに流す。シナリオごとに別の米国コーチを使う（同じ利用者と同じコーチの同時進行は1件までのため）。
--   44444444-…：B 請求先の州の不一致（全額返金）
--   55555555-…：C プレミアム（部分返金）。プレミアム $80.00 も持つ
--   66666666-…：D1 チャージバック（異議の間の凍結と証拠提出）
--   77777777-…：D2 チャージバック（決着）
-- 管理者（99999999-…）は、運営の証拠提出 API を呼ぶためのテスト用の利用者。money-drill.mjs が二段階認証済み（aal2）のトークンを作る。
-- 何度流しても同じ結果になる。
BEGIN;

INSERT INTO profiles (id, event, events)
SELECT id::uuid, '100m', ARRAY['100m']
FROM unnest(ARRAY[
  '44444444-4444-4444-8444-444444444444', '55555555-5555-4555-8555-555555555555',
  '66666666-6666-4666-8666-666666666666', '77777777-7777-4777-8777-777777777777',
  '99999999-9999-4999-8999-999999999999']) AS id
ON CONFLICT (id) DO NOTHING;

UPDATE profiles SET is_admin = true WHERE id = '99999999-9999-4999-8999-999999999999';

INSERT INTO coach_profiles (profile_id, tier, events, best_record, achievements, years, status, reviewed_at, on_duty, payouts_enabled, name, country_code)
SELECT id::uuid, 'coach', ARRAY['100m'], '10.50', 'E2E coach for USD refunds and disputes.', 10, 'approved', now(), true, true, name, 'US'
FROM (VALUES
  ('44444444-4444-4444-8444-444444444444', 'E2E USD Coach B'),
  ('55555555-5555-4555-8555-555555555555', 'E2E USD Coach C'),
  ('66666666-6666-4666-8666-666666666666', 'E2E USD Coach D1'),
  ('77777777-7777-4777-8777-777777777777', 'E2E USD Coach D2')) AS c(id, name)
ON CONFLICT (profile_id) DO UPDATE SET status = 'approved', on_duty = true, payouts_enabled = true, country_code = 'US';

-- スタンダード $50.00（4人とも）。C だけプレミアム $80.00 も持つ。
INSERT INTO coach_base_prices (coach_id, plan, currency, amount_minor)
SELECT id::uuid, 'standard', 'USD', 5000
FROM unnest(ARRAY[
  '44444444-4444-4444-8444-444444444444', '55555555-5555-4555-8555-555555555555',
  '66666666-6666-4666-8666-666666666666', '77777777-7777-4777-8777-777777777777']) AS id
ON CONFLICT (coach_id, plan) DO UPDATE SET currency = EXCLUDED.currency, amount_minor = EXCLUDED.amount_minor;

INSERT INTO coach_base_prices (coach_id, plan, currency, amount_minor)
VALUES ('55555555-5555-4555-8555-555555555555', 'premium', 'USD', 8000)
ON CONFLICT (coach_id, plan) DO UPDATE SET currency = EXCLUDED.currency, amount_minor = EXCLUDED.amount_minor;

-- 米国向け販売の判定マトリクスの完了記録（seed-usd.sql と同じ内容）。
INSERT INTO coach_matrix_records
  (coach_id, work_country, work_state, work_city, tax_status,
   abc, irs, flsa, insurance, freelance, contract, final_consent,
   final_consent_version, final_consent_at)
SELECT id::uuid, 'US', 'FL', 'Orlando', 'us_person',
   'pass', 'pass', 'pass', 'pass', 'pass', 'pass', 'pass', 'e2e-v1', now()
FROM unnest(ARRAY[
  '44444444-4444-4444-8444-444444444444', '55555555-5555-4555-8555-555555555555',
  '66666666-6666-4666-8666-666666666666', '77777777-7777-4777-8777-777777777777']) AS id
ON CONFLICT (coach_id) DO UPDATE SET
   work_country = EXCLUDED.work_country, work_state = EXCLUDED.work_state,
   tax_status = EXCLUDED.tax_status, abc = 'pass', irs = 'pass', flsa = 'pass',
   insurance = 'pass', freelance = 'pass', contract = 'pass',
   final_consent = 'pass', final_consent_version = 'e2e-v1',
   final_consent_at = now(), reassessment_pending = false;

COMMIT;
