-- USD 決済 E2E（Stripe テストモード）専用。CI の使い捨て DB にだけ流す。
-- 本番・ステージングの DB には流さない。何度流しても同じ結果になる。
--
-- 米国申告（CA・販売可州）の申込者が、USD 価格（$50.00、CA は sales tax 0）の
-- スタンダードを申し込める状態を作る。開放ゲートとコーチ判定マトリクスは
-- CI 内の使い捨て DB でのみ充足扱いにする fixture であり、実際の開放判定・
-- 本人確認の結果ではない（evidence / version にその旨を明記する）。
-- 本番の US_PURCHASE_ENABLED と開放ゲートには触れない。
BEGIN;

INSERT INTO profiles (id, event, events)
VALUES ('22222222-2222-4222-8222-222222222222', '100m', ARRAY['100m'])
ON CONFLICT (id) DO NOTHING;

INSERT INTO coach_profiles (profile_id, tier, events, best_record, achievements, years, status, reviewed_at, on_duty, payouts_enabled, name, country_code)
VALUES ('22222222-2222-4222-8222-222222222222', 'coach', ARRAY['100m'], '10秒50', 'E2E 用のコーチです。', 10, 'approved', now(), true, true, 'E2E コーチ', 'US')
ON CONFLICT (profile_id) DO UPDATE SET status = 'approved', on_duty = true, payouts_enabled = true, country_code = 'US';

-- USD 基準価格 $50.00。円建て価格は入れない（USD 経路の価格未確定判定を通す）。
INSERT INTO coach_base_prices (coach_id, plan, currency, amount_minor)
VALUES ('22222222-2222-4222-8222-222222222222', 'standard', 'USD', 5000)
ON CONFLICT (coach_id, plan) DO UPDATE SET currency = 'USD', amount_minor = 5000;

-- 米国販売のコーチ判定マトリクス（A18）。実コーチの確認結果ではない。
INSERT INTO coach_matrix_records
    (coach_id, work_country, work_state, work_city, tax_status,
     abc, irs, flsa, insurance, freelance, contract, final_consent,
     final_consent_version, final_consent_at)
VALUES ('22222222-2222-4222-8222-222222222222', 'US', 'FL', 'Orlando', 'us_person',
     'pass', 'pass', 'pass', 'pass', 'pass', 'pass', 'pass', 'e2e-fixture', now())
ON CONFLICT (coach_id) DO UPDATE SET
     work_country = 'US', work_state = 'FL', work_city = 'Orlando',
     tax_status = 'us_person', abc = 'pass', irs = 'pass', flsa = 'pass',
     insurance = 'pass', freelance = 'pass', contract = 'pass',
     final_consent = 'pass', final_consent_version = 'e2e-fixture',
     final_consent_at = now(), reassessment_pending = false;

-- 申込者（auth-stub.mjs の固定ユーザー）は米国 CA 居住の成人として扱う。
INSERT INTO profile_residences (user_id, country, state, reassessment_pending)
VALUES ('11111111-1111-4111-8111-111111111111', 'US', 'CA', false)
ON CONFLICT (user_id) DO UPDATE SET country = 'US', state = 'CA', reassessment_pending = false;

DELETE FROM age_assessments WHERE user_id = '11111111-1111-4111-8111-111111111111';
INSERT INTO age_assessments (user_id, declared_country, declared_state, threshold_age, result, method, terms_version)
VALUES ('11111111-1111-4111-8111-111111111111', 'US', 'CA', 18, 'adult', 'self_declared_dob', 'e2e-fixture');

-- 開放ゲート（A23）は使い捨て DB 内でのみ充足扱いにする。
-- 実際の開放判定の記録ではないため、evidence に fixture であることを明記する。
INSERT INTO launch_gate_checks (gate_id, status, evidence, checked_by)
SELECT gate_id, 'pass',
       'CI E2E fixture only (disposable DB): not a real launch-gate satisfaction',
       'e2e-fixture'
FROM unnest(ARRAY[
    'seven_coaches_sellable', 'sales_tax_table_and_registration',
    'abc_and_work_states', 'coach_tax_status', 'ein_1042_path',
    'insurance', 'vendor_dpa_disclosure', 'delegate_stop_authority',
    'real_payment_verification', 'ci_all_green']) AS gate_id
ON CONFLICT (gate_id) DO UPDATE SET status = 'pass', evidence = EXCLUDED.evidence, checked_by = 'e2e-fixture';

INSERT INTO launch_gate_state (id, tier1_stopped, reason, updated_by)
VALUES (1, false, 'CI E2E fixture only (disposable DB)', 'e2e-fixture')
ON CONFLICT (id) DO UPDATE SET tier1_stopped = false, reason = EXCLUDED.reason, updated_by = 'e2e-fixture';

COMMIT;
