-- DB ユーザーの用途別分割（ops #147）。冪等。何度実行しても同じ結果になる。
--
-- 使い方（運営者セッションのみ。本番適用はこのファイルの範囲外で、手順書に従う）:
--   psql "$ADMIN_DATABASE_URL" -v ON_ERROR_STOP=1 -v migrate_role=<マイグレーション所有ロール名> -f roles.sql
-- パスワード等の値はこのファイルに含めない。ロールはパスワード未設定で作られ、
-- 値の設定と保管先への登録は運営者操作として分離する（手順書参照）。
-- 共有プーラー（Supavisor）経由の接続では、ユーザー名は [ROLE].[PROJECT-REF] 形式になる
-- （Supabase 公式ドキュメント「Connect to your database」）。ロール名自体にドットは含めない。
--
-- 用途区分:
--   track_talk_api            API ランタイム（既存。本番で運営者作成済み）。DML のみ、DDL 不可。
--   <migrate_role>            マイグレーション所有者（既存）。DDL はこのロールだけ。
--   track_talk_counts_ro      payment-counts 集計。対象テーブルへの SELECT のみ。
--   track_talk_monthly_rates  月次レート確定ジョブ。対象2テーブルへの限定 DML。
--   track_talk_imports        大会インポート。対象3テーブルへの限定 DML。
-- バックアップ用ロールと identity 系ロールは現行のまま触らない。
--
-- 注意（デフォルト権限）: public スキーマに将来作られるテーブルには、API ロールへ
-- DML、集計ロールへ SELECT が自動で付く。機微なテーブルを新設する migration では、
-- 同じ migration 内で対象ロールから REVOKE すること（既存の signup_proof 等と同じ作法）。

\set ON_ERROR_STOP on

BEGIN;

-- ロール作成（無ければ作る。パスワードは設定しない）と属性の固定。
DO $$
DECLARE
    r text;
BEGIN
    FOREACH r IN ARRAY ARRAY['track_talk_api', 'track_talk_counts_ro',
                             'track_talk_monthly_rates', 'track_talk_imports'] LOOP
        IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = r) THEN
            EXECUTE format('CREATE ROLE %I LOGIN', r);
        END IF;
        -- BYPASSRLS: API は現行設計（RLS 方針0件の表を読み書きする）どおり。
        -- 集計は row_security=off で正確な件数を数えるため必要。
        -- それ以外（スーパーユーザー・DB作成・ロール作成・複製）は全区分で禁止。
        EXECUTE format(
            'ALTER ROLE %I LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION BYPASSRLS', r);
    END LOOP;
END
$$;

-- スキーマ: USAGE のみ。CREATE は誰にも付けない（所有者ロールは所有権で DDL 可能）。
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
REVOKE CREATE ON SCHEMA public FROM track_talk_api, track_talk_counts_ro,
    track_talk_monthly_rates, track_talk_imports;
GRANT USAGE ON SCHEMA public TO track_talk_api, track_talk_counts_ro,
    track_talk_monthly_rates, track_talk_imports;

-- API ランタイム: 既存のテーブル別付与（migration 管理）は壊さない。
-- ここでは DDL 経路を塞ぐことと、将来テーブルへのデフォルト権限だけを扱う。
-- （既存テーブルへの一括 GRANT はしない。最小権限の現行モデルを維持する。）

-- 集計ロール: 対象テーブルへの SELECT のみ。正確に一致させるため一度全て外してから付ける。
REVOKE ALL ON ALL TABLES IN SCHEMA public FROM track_talk_counts_ro;
REVOKE ALL ON ALL SEQUENCES IN SCHEMA public FROM track_talk_counts_ro;
GRANT SELECT ON TABLE
    public.review_payments,
    public.coaching_payments,
    public.coaching_consultations,
    public.coaching_contracts,
    public.captured_payment_refunds,
    public.captured_refund_earnings,
    public.coaching_consultation_refunds,
    public.coach_payouts,
    public.coaching_coupons,
    public.review_requests,
    public.coach_earnings,
    public.review_payment_earning_links,
    public.coach_refund_adjustments,
    public.coach_refund_applications,
    public.coach_refund_cancellations,
    public.coach_refund_compensations,
    public.coach_refund_application_reversals,
    public.schema_migrations
TO track_talk_counts_ro;

-- 月次レート: 記録の追加と状態の更新だけ。削除は付けない。
REVOKE ALL ON ALL TABLES IN SCHEMA public FROM track_talk_monthly_rates;
REVOKE ALL ON ALL SEQUENCES IN SCHEMA public FROM track_talk_monthly_rates;
GRANT SELECT, INSERT ON TABLE public.monthly_price_rate_records TO track_talk_monthly_rates;
GRANT SELECT, UPDATE ON TABLE public.monthly_price_rate_state TO track_talk_monthly_rates;

-- 大会インポート: 対象3テーブルの入れ替え（削除・追加・更新）だけ。
REVOKE ALL ON ALL TABLES IN SCHEMA public FROM track_talk_imports;
REVOKE ALL ON ALL SEQUENCES IN SCHEMA public FROM track_talk_imports;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE
    public.competitions, public.domestic_majors, public.major_hosts
TO track_talk_imports;
-- 対象3テーブルは uuid / 複合キーでシーケンスを使わないため、シーケンス権限は付けない。

-- デフォルト権限: マイグレーション所有ロールが将来作るオブジェクトに自動で付く。
-- ALTER DEFAULT PRIVILEGES は「作ったロール」ごとに効くため、所有ロール名を変数で受ける。
SELECT set_config('tracktalk.migrate_role', :'migrate_role', false);
DO $$
DECLARE
    migrate_role text := current_setting('tracktalk.migrate_role', true);
BEGIN
    IF migrate_role IS NULL OR migrate_role = '' THEN
        RAISE EXCEPTION 'migrate_role variable is required';
    END IF;
    EXECUTE format(
        'ALTER DEFAULT PRIVILEGES FOR ROLE %I IN SCHEMA public '
        'GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO track_talk_api', migrate_role);
    EXECUTE format(
        'ALTER DEFAULT PRIVILEGES FOR ROLE %I IN SCHEMA public '
        'GRANT USAGE, SELECT ON SEQUENCES TO track_talk_api', migrate_role);
    EXECUTE format(
        'ALTER DEFAULT PRIVILEGES FOR ROLE %I IN SCHEMA public '
        'GRANT EXECUTE ON FUNCTIONS TO track_talk_api', migrate_role);
    EXECUTE format(
        'ALTER DEFAULT PRIVILEGES FOR ROLE %I IN SCHEMA public '
        'GRANT SELECT ON TABLES TO track_talk_counts_ro', migrate_role);
END
$$;

COMMIT;
