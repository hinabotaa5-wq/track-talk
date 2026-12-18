-- 公開 API の /health・/version（#1983・PR #2006）は、実行ロールで public.schema_migrations の版と dirty を読む。
-- この表は golang-migrate が最初期に作った既存表で、実行ロール（track_talk_api）には権限が付いていなかったため、
-- 本番で SELECT が失敗して /health が 503（schema_unavailable）になった（2026-12-18 デプロイ1回目）。
-- 読み取りだけを付ける。書き込み・削除は付けない（版の書き換えは db-migrate ジョブの所有ロールだけ）。
-- 実行ロールは BYPASSRLS のため、000075 で有効にした RLS（方針0件）のままで読める。
DO $$
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT SELECT ON TABLE public.schema_migrations TO track_talk_api;
    END IF;
END
$$;
