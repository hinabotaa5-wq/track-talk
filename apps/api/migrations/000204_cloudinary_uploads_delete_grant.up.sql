-- 未使用資産回収（日次 storage cleanup）が #1152 で cloudinary_uploads の行を消すようになったが、
-- 公開 API の実行ロール（track_talk_api）には cloudinary_uploads の DELETE 権限が無く
-- （手順書の付与は SELECT・INSERT のみ。本番でも DELETE は未付与を確認済み）、
-- cleanup が冒頭の削除で 42501 になり全体が止まる問題を、#1152 のデプロイ前に塞ぐ（#1157）。
-- 000200・000202 と同じ形。ロールが無い環境では何もしない。
-- 付与する権限は、#1152 の差分が実行する書き込み（cloudinary_uploads の DELETE の2経路）だけに限る。
-- 読み取りと、#1152 より前からある書き込みは対象にしない。
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT DELETE ON public.cloudinary_uploads TO track_talk_api;
    END IF;
END $$;
