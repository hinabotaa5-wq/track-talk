-- 本体 #2052：コーチが選手動画のフレームに描き込んだ「注釈写真」を回答に添付する（運営者決定 2026-12-18）。
-- スタンダードは1回答に2枚まで、プレミアムはグループ（group_position）ごとに2枚まで（まとめには付けない）。枚数は API で確かめる。
-- 画像は Cloudinary の非公開（authenticated）の image に置き、署名付き URL でだけ配信する。
-- アップロードした時点では未添付（attached_at IS NULL）で、回答を返したときに添付にする。未添付のまま1日たったものは日次の storage cleanup が消す。
-- 添付した写真は選手動画と同じ保持（video_retention_assets、起算点は返却、30日）に乗せ、期限が来たら実体ごと消す。
CREATE TABLE review_annotation_photos (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    request_id uuid NOT NULL REFERENCES review_requests (id) ON DELETE CASCADE,
    coach_id uuid NOT NULL,
    public_id text NOT NULL UNIQUE,
    group_position smallint,
    width integer NOT NULL,
    height integer NOT NULL,
    bytes integer NOT NULL,
    attached_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT review_annotation_photos_public_id_format CHECK (public_id ~ '^track-talk-coaching-annotation/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'),
    CONSTRAINT review_annotation_photos_group_position_range CHECK (group_position IS NULL OR group_position BETWEEN 1 AND 6),
    CONSTRAINT review_annotation_photos_size CHECK (width BETWEEN 1 AND 2048 AND height BETWEEN 1 AND 2048 AND bytes BETWEEN 1 AND 5242880)
);
CREATE INDEX review_annotation_photos_request ON review_annotation_photos (request_id);
CREATE INDEX review_annotation_photos_unattached ON review_annotation_photos (created_at) WHERE attached_at IS NULL;
ALTER TABLE review_annotation_photos ENABLE ROW LEVEL SECURITY;
DO $$
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE public.review_annotation_photos TO track_talk_api;
    END IF;
END
$$;

-- 削除待ち（cloudinary_retirements）に非公開の image（注釈写真）も積めるようにする（退会・未添付の回収）。
ALTER TABLE cloudinary_retirements DROP CONSTRAINT cloudinary_retirements_purge_kind;
ALTER TABLE cloudinary_retirements
    ADD CONSTRAINT cloudinary_retirements_purge_kind CHECK (
        COALESCE(purge_resource, '') || '/' || COALESCE(purge_delivery, '')
            IN ('/', 'image/upload', 'video/upload', 'video/authenticated', 'image/authenticated')
    ) NOT VALID;
-- 既存行の検証は 000293 で行う（追加と検証は別の migration に分ける決まり）。

-- 保持の対象に、添付した注釈写真を足す（000245 の定義に1節足すだけ。持ち主はコーチ、鍵は annotation-<id>）。
CREATE OR REPLACE VIEW video_retention_assets WITH (security_invoker = true) AS
SELECT 'review'::text AS root_type, r.id AS root_id, r.video_public_id AS asset_id,
       'player'::text AS owner_role, 'video'::text AS asset_key, false AS shared
FROM review_requests r WHERE r.video_public_id IS NOT NULL
UNION ALL
SELECT 'review', v.request_id, v.video_public_id, 'player', 'video-' || v.position, false
FROM review_request_videos v
UNION ALL
SELECT 'review', rs.request_id, rs.demo_video_public_id, 'coach', 'demo',
       EXISTS (SELECT 1 FROM coach_offer_application_videos v JOIN coach_offer_applications a ON a.id = v.application_id
               WHERE v.video_public_id = rs.demo_video_public_id
                 AND (a.status IN ('pending', 'approved') OR EXISTS (SELECT 1 FROM coach_offers o WHERE o.application_id = a.id)))
FROM review_responses rs WHERE rs.demo_video_public_id IS NOT NULL
UNION ALL
SELECT 'contract', m.contract_id, m.video_public_id,
       CASE WHEN m.sender_role = 'coach' THEN 'coach' ELSE 'player' END, m.id::text, false
FROM coaching_messages m WHERE m.video_public_id IS NOT NULL AND m.sender_role IN ('requester', 'coach')
UNION ALL
SELECT 'consultation', c.id, c.video_public_id, 'player', 'video', false
FROM coaching_consultations c WHERE c.video_public_id IS NOT NULL
UNION ALL
SELECT 'consultation', c.id, c.answer_video_public_id, 'coach', 'answer-video', false
FROM coaching_consultations c WHERE c.answer_video_public_id IS NOT NULL
UNION ALL
SELECT 'review', p.request_id, p.public_id, 'coach', 'annotation-' || p.id, false
FROM review_annotation_photos p WHERE p.attached_at IS NOT NULL;
