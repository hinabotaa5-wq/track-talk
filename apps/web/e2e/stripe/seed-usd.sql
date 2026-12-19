-- USD 決済 E2E（Stripe テストモード）専用。CI の使い捨て DB にだけ流す。本番・ステージングの DB には流さない。
-- 米国居住の申込者が、米国向けに販売できるコーチへスタンダードをドルで申し込める状態を作る。
-- ここで入れる開放ゲート・判定マトリクス・年齢判定はテスト用の記録で、実際の確認結果ではない。
-- 何度流しても同じ結果になる。
BEGIN;

-- 米国在住のコーチ（受付中・報酬口座あり）。米国の選手から見ると海外コーチなので、申込みで提供先の同意を取る。
INSERT INTO profiles (id, event, events)
VALUES ('33333333-3333-4333-8333-333333333333', '100m', ARRAY['100m'])
ON CONFLICT (id) DO NOTHING;

INSERT INTO coach_profiles (profile_id, tier, events, best_record, achievements, years, status, reviewed_at, on_duty, payouts_enabled, name, country_code)
VALUES ('33333333-3333-4333-8333-333333333333', 'coach', ARRAY['100m'], '10.50', 'E2E coach for USD checkout.', 10, 'approved', now(), true, true, 'E2E USD Coach', 'US')
ON CONFLICT (profile_id) DO UPDATE SET status = 'approved', on_duty = true, payouts_enabled = true, country_code = 'US';

-- 確定済みのドル建て基礎価格（CM-02）。スタンダード $50.00。
INSERT INTO coach_base_prices (coach_id, plan, currency, amount_minor)
VALUES ('33333333-3333-4333-8333-333333333333', 'standard', 'USD', 5000)
ON CONFLICT (coach_id, plan) DO UPDATE SET currency = EXCLUDED.currency, amount_minor = EXCLUDED.amount_minor;

-- 米国向け販売の判定マトリクス（US配線 A18）の完了記録。Go の統合テスト（usd_checkout_test.go）と同じ内容。
INSERT INTO coach_matrix_records
  (coach_id, work_country, work_state, work_city, tax_status,
   abc, irs, flsa, insurance, freelance, contract, final_consent,
   final_consent_version, final_consent_at)
VALUES ('33333333-3333-4333-8333-333333333333', 'US', 'FL', 'Orlando', 'us_person',
   'pass', 'pass', 'pass', 'pass', 'pass', 'pass', 'pass', 'e2e-v1', now())
ON CONFLICT (coach_id) DO UPDATE SET
   work_country = EXCLUDED.work_country, work_state = EXCLUDED.work_state,
   tax_status = EXCLUDED.tax_status, abc = 'pass', irs = 'pass', flsa = 'pass',
   insurance = 'pass', freelance = 'pass', contract = 'pass',
   final_consent = 'pass', final_consent_version = 'e2e-v1',
   final_consent_at = now(), reassessment_pending = false;

-- 米国販売の開放ゲート（A23）。この使い捨て DB の中だけで、全項目を満たし Tier1 は止めていない状態にする。
-- 項目の一覧は Go の統合テスト（server_test.go）と同じ。項目が増えたら両方を直す。
INSERT INTO launch_gate_checks (gate_id, status, evidence, checked_by)
SELECT gate_id, 'pass', 'e2e fixture (not a real check)', 'e2e'
FROM unnest(ARRAY[
  'seven_coaches_sellable', 'sales_tax_table_and_registration',
  'abc_and_work_states', 'coach_tax_status', 'ein_1042_path',
  'insurance', 'vendor_dpa_disclosure', 'delegate_stop_authority',
  'real_payment_verification', 'ci_all_green']) AS gate_id
ON CONFLICT (gate_id) DO UPDATE SET status = 'pass', evidence = EXCLUDED.evidence;

INSERT INTO launch_gate_state (id, tier1_stopped, updated_by)
VALUES (1, false, 'e2e')
ON CONFLICT (id) DO UPDATE SET tier1_stopped = false;

-- 米国の注文は露出期間の起点が記録されていないと作れない（本体 #2067）。本番の ON 手順と同じく、先に起点を記録する。
UPDATE us_exposure_state SET started_at = now(), warned_at = NULL WHERE id = 1;

-- 取引記録のドルのイベント（支払い・返金）は、円換算に TTM（運営者が取り込む仲値）を使い、無ければ記録しない（本体 #2075 で判明）。
-- この使い捨て DB にはテスト用の値（1ドル=150円）を入れる。実際の公表値ではない。
INSERT INTO ttm_rates (currency, published_on, rate_micros, source)
SELECT 'USD', d::date, 150000000, 'mufg'
FROM generate_series(current_date - 7, current_date + 1, interval '1 day') AS d
ON CONFLICT (currency, published_on) DO NOTHING;

-- 申込者（auth-stub.mjs の固定ユーザー）は、オレゴン州に住む成人として申告済みにする。
-- オレゴン州は sales tax がない州なので、税額は 0 で Stripe Tax を使わない。
-- 申告直後の24時間は USD の決済に進めない（本体 #1988）ので、申告は2日前にしておく。
INSERT INTO profile_residences (user_id, country, state, declared_at)
VALUES ('11111111-1111-4111-8111-111111111111', 'US', 'OR', now() - interval '2 days')
ON CONFLICT (user_id) DO UPDATE SET country = 'US', state = 'OR', reassessment_pending = false,
  declared_at = now() - interval '2 days';

INSERT INTO age_assessments (user_id, declared_country, declared_state, threshold_age, result, method, terms_version)
SELECT '11111111-1111-4111-8111-111111111111', 'US', 'OR', 18, 'adult', 'self_declared_dob', 'e2e'
WHERE NOT EXISTS (SELECT 1 FROM age_assessments WHERE user_id = '11111111-1111-4111-8111-111111111111');

COMMIT;
