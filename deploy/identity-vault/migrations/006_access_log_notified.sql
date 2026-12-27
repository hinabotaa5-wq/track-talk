-- migrationジョブは全ファイルを毎回流し直すため、列追加と既存行の埋め戻しは初回だけ行う。
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM information_schema.columns
        WHERE table_schema = 'identity_vault'
          AND table_name = 'access_log'
          AND column_name = 'notified_at'
    ) THEN
        ALTER TABLE identity_vault.access_log ADD COLUMN notified_at timestamptz;
        UPDATE identity_vault.access_log SET notified_at = created_at;
    END IF;
END
$$;

-- 通知済みの印は金庫サービスのアプリ用ロールが付ける。追記専用ロールでも付けられるよう、
-- notified_at 列だけの UPDATE を、004と同じ選び方のアプリ用ロールへ与える。
DO $$
DECLARE
    r text;
BEGIN
    FOR r IN
        SELECT DISTINCT g.rolname
        FROM pg_class c
        CROSS JOIN LATERAL aclexplode(c.relacl) a
        JOIN pg_roles g ON g.oid = a.grantee
        WHERE c.oid = 'identity_vault.identities'::regclass
          AND a.privilege_type = 'INSERT'
          AND a.grantee <> c.relowner
          AND g.rolcanlogin
          AND NOT g.rolsuper
          AND g.rolname NOT IN ('anon', 'authenticated', 'service_role', 'identity_export', 'identity_dbping')
    LOOP
        EXECUTE format('GRANT UPDATE (notified_at) ON identity_vault.access_log TO %I', r);
    END LOOP;
END
$$;
