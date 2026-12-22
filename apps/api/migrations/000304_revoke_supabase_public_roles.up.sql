-- Supabase の公開ロール（anon＝ブラウザに配る公開用キー、authenticated＝ログイン済みのトークン）に
-- 古い表・シーケンス・関数へ残っていた権限を外す。
--
-- 000082 で「これから作るもの」への既定の権限は外したが、それより前に作った表・シーケンス・関数には
-- Supabase の既定で付いた権限が残っていた。表はどれも RLS が有効で方針（policy）が無いため、いまは
-- Data API から読めないが、守りが RLS の1枚だけになっていた。権限そのものを外して2枚にする。
--
-- API は専用ロール（track_talk_api）で接続し、Web は DB の表を直接読まない（ログイン以外で
-- Supabase の Data API を使っていない）ので、この変更で動作は変わらない。
-- ロールが無い環境（ローカル・CI）では何もしない。
-- 照会テスト: internal/migrate/supabase_public_roles_test.go
DO $$
DECLARE
    r text;
BEGIN
    FOREACH r IN ARRAY ARRAY['anon', 'authenticated'] LOOP
        IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = r) THEN
            EXECUTE format('REVOKE ALL ON ALL TABLES IN SCHEMA public FROM %I', r);
            EXECUTE format('REVOKE ALL ON ALL SEQUENCES IN SCHEMA public FROM %I', r);
            EXECUTE format('REVOKE ALL ON ALL FUNCTIONS IN SCHEMA public FROM %I', r);
        END IF;
    END LOOP;
END
$$;
