-- 退会で使われなくなった Cloudinary のファイルを、回収テーブル（cloudinary_retirements）経由で消す（本体 #1422）。
-- これまで退会のファイル削除は応答後のゴルーチンだけで、失敗や打ち切り（Cloud Run の CPU 配分）で取り残されると、
-- 日次 storage cleanup の一覧走査（作成7日超・1回10件まで）でしか拾えなかった。
-- 退会のトランザクションで「回収済み（再利用禁止）＋削除待ち」として記録し、削除できたら削除待ちだけを外す。
-- purge_resource／purge_delivery が両方 NULL の行は、従来どおりの「回収済み」（削除待ちなし）。
ALTER TABLE cloudinary_retirements
    ADD COLUMN purge_resource text,
    ADD COLUMN purge_delivery text,
    -- 片方だけ NULL の行は CHECK が NULL（通過）にならないよう、組み合わせを COALESCE で比べる。
    ADD CONSTRAINT cloudinary_retirements_purge_kind CHECK (
        COALESCE(purge_resource, '') || '/' || COALESCE(purge_delivery, '')
            IN ('/', 'image/upload', 'video/upload', 'video/authenticated')
    );

CREATE INDEX cloudinary_retirements_purge_pending ON cloudinary_retirements (retired_at, public_id)
    WHERE purge_resource IS NOT NULL;

-- 公開 API の実行ロール（track_talk_api）が、退会のトランザクションで削除待ちを積み（INSERT … ON CONFLICT DO UPDATE）、
-- 削除後に外す（UPDATE）ための権限。UPDATE は削除待ちの2列だけに限る。
-- SELECT・INSERT は既存の回収（storage cleanup）が使っているものと同じで、付与済みなら何も変わらない。
-- 000202・000204 と同じ形。ロールが無い環境では何もしない。
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT SELECT, INSERT ON public.cloudinary_retirements TO track_talk_api;
        GRANT UPDATE (purge_resource, purge_delivery) ON public.cloudinary_retirements TO track_talk_api;
    END IF;
END $$;
