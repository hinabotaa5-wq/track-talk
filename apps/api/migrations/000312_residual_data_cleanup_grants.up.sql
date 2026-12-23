-- 掃除経路のなかった残留データ（コーチのログイン確認コード・動画の検査状態）を、
-- 日次の storage cleanup で消せるようにする（実行プロンプト E、Issue 起票なし）。
-- 消す条件はクエリ側（queries/coach_email_code.sql の DeleteStaleCoachEmailCodes、
-- queries/video_scan.sql の DeleteStaleVideoScanStates）にある。この migration は
-- 公開 API の実行ロール（track_talk_api）に DELETE を足すだけで、行は消さない。
-- promotional_email_suppressions（配信停止リスト）は意図的に保持するので触れない。
DO $$
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT DELETE ON TABLE public.coach_email_login_codes TO track_talk_api;
        CREATE POLICY coach_email_login_codes_api_delete ON public.coach_email_login_codes
            FOR DELETE TO track_talk_api USING (true);
        GRANT DELETE ON TABLE public.video_scan_states TO track_talk_api;
    END IF;
END
$$;
