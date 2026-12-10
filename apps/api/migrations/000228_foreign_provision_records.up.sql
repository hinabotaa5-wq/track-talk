-- 海外コーチへの選手データ提供の特定同意と、個人情報保護法29条の記録（本体 #1557）。
-- 1行＝1申込×1コーチへの提供。選手・コーチの退会後も最後の提供から3年残すため、
-- profiles へ FK を張らない（document_consents と同じ流儀）。
-- コーチの本名・住所は身元保管庫（identity vault）にだけ置き、ここへ複写しない。
-- 記録表は coach_id で保管庫へ辿れる形にし、保存期間内は保管庫側でも消えないよう
-- identity_boundary.foreign_provision_active で照会できるようにする。

CREATE TABLE foreign_provision_records (
    id uuid PRIMARY KEY,
    -- 選手のユーザーID（本人特定事項）。退会後も残すため FK なし。
    user_id uuid NOT NULL,
    -- 提供先コーチのユーザーID。コーチ退会後も残すため FK なし。
    coach_id uuid NOT NULL,
    -- 将来、委託先への送信も記録することになった場合に備える。現行はコーチのみ。
    recipient_kind text NOT NULL DEFAULT 'coach' CHECK (recipient_kind IN ('coach')),
    -- 同意時点のコーチ表示名と所在国の写し（あとで変わっても記録は同意時点のまま）。
    coach_display_name text NOT NULL,
    coach_country_code text NOT NULL CHECK (coach_country_code ~ '^[A-Z]{2}$'),
    ref_type text NOT NULL CHECK (ref_type IN ('review', 'contract', 'consultation')),
    ref_id uuid NOT NULL,
    -- 特定同意文の版と、チェック文言の写し（未成年購入宣言が文言を写す流儀に揃える）。
    consent_version text NOT NULL,
    consent_label text NOT NULL,
    -- 提供データ項目の列挙（項目コードだけ。自由記述の実データは入れない）。
    data_items text[] NOT NULL,
    -- 同意したアカウント（本人申込は本人）。FK なし。
    consented_by uuid NOT NULL,
    consented_at timestamptz NOT NULL DEFAULT now(),
    -- コーチが見られるようになった最初の時刻。未提供は NULL。
    provided_at timestamptz,
    -- 補足・追加質問・チャット等で新たなデータが渡るたびに更新する。
    last_provided_at timestamptz,
    -- 選手退会の時刻。記録自体は消さない。
    account_deleted_at timestamptz,
    UNIQUE (ref_type, ref_id, coach_id)
);
CREATE INDEX foreign_provision_records_user_id_idx ON foreign_provision_records (user_id);
CREATE INDEX foreign_provision_records_coach_id_idx ON foreign_provision_records (coach_id);
CREATE INDEX foreign_provision_records_last_provided_at_idx ON foreign_provision_records (last_provided_at);
ALTER TABLE foreign_provision_records ENABLE ROW LEVEL SECURITY;

-- 身元保管庫の cleanup が、未期限切れの提供記録があるコーチの氏名・住所を消さないための照会。
-- 期限の判定は主DB側の日次削除と同じ（最後の提供、未提供なら同意から3年。ちょうど3年は残る）。
CREATE FUNCTION identity_boundary.foreign_provision_active(coach uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = pg_catalog AS $$
    SELECT EXISTS (
        SELECT 1 FROM public.foreign_provision_records
        WHERE coach_id = coach
          AND COALESCE(last_provided_at, consented_at) >= statement_timestamp() - interval '3 years'
    )
$$;
REVOKE ALL ON FUNCTION identity_boundary.foreign_provision_active(uuid) FROM PUBLIC;
DO $$
DECLARE
    r text;
BEGIN
    -- Supabase が既定で関数に付ける API 用ロールと、公開 API の実行ロールからは外す（ロールがある環境だけ）。
    FOREACH r IN ARRAY ARRAY['anon', 'authenticated', 'service_role', 'track_talk_api'] LOOP
        IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = r) THEN
            EXECUTE format('REVOKE ALL ON FUNCTION identity_boundary.foreign_provision_active(uuid) FROM %I', r);
        END IF;
    END LOOP;
    -- 実行を許すのは身元専用サービスの本体読み取りロールだけ（000154 と同じ流儀。
    -- identity_boundary.mark_retired の実行権を明示で付与されたログイン可能なロールにだけ付与する）。
    FOR r IN
        SELECT DISTINCT g.rolname
        FROM pg_proc p
        CROSS JOIN LATERAL aclexplode(p.proacl) a
        JOIN pg_roles g ON g.oid = a.grantee
        WHERE p.oid = 'identity_boundary.mark_retired(uuid)'::regprocedure
          AND a.privilege_type = 'EXECUTE'
          AND a.grantee <> p.proowner
          AND g.rolcanlogin
          AND NOT g.rolsuper
          AND g.rolname NOT IN ('anon', 'authenticated', 'service_role', 'track_talk_api')
    LOOP
        EXECUTE format('GRANT EXECUTE ON FUNCTION identity_boundary.foreign_provision_active(uuid) TO %I', r);
    END LOOP;
END
$$;
