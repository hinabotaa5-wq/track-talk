-- 000292 を戻す：保持の対象を 000245 の定義に戻し、注釈写真の表を消す（Cloudinary の実体は消さない）。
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
FROM coaching_consultations c WHERE c.answer_video_public_id IS NOT NULL;

DROP TABLE IF EXISTS review_annotation_photos;

-- 積まれたままの注釈写真の削除待ちは、戻す前の形に合わないので外す（実体は残る）。
UPDATE cloudinary_retirements SET purge_resource = NULL, purge_delivery = NULL
WHERE purge_resource = 'image' AND purge_delivery = 'authenticated';
ALTER TABLE cloudinary_retirements DROP CONSTRAINT cloudinary_retirements_purge_kind;
ALTER TABLE cloudinary_retirements
    ADD CONSTRAINT cloudinary_retirements_purge_kind CHECK (
        COALESCE(purge_resource, '') || '/' || COALESCE(purge_delivery, '')
            IN ('/', 'image/upload', 'video/upload', 'video/authenticated')
    ) NOT VALID;
ALTER TABLE cloudinary_retirements VALIDATE CONSTRAINT cloudinary_retirements_purge_kind;
