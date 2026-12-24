-- 管理画面で「なんでも書いてね」「お問い合わせ」タブを開いても赤い印が消えなかった問題の修正（#2460）。
-- 000322 で admin_seen_at 列を足したが、公開 API の実行ロール（track_talk_api）に
-- inquiries への UPDATE 権限が無く、既読化（MarkAdminInquiriesSeen）が 42501 で失敗していた。
-- 応答記録（RecordInquiryResponse：responded_at／response_body／responder_id）も同じ理由で
-- 本番では成功していない可能性が高いため、表単位で UPDATE を付与する（000202 と同じ形。
-- ロールが無い環境では何もしない）。
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT UPDATE ON TABLE public.inquiries TO track_talk_api;
    END IF;
END $$;
