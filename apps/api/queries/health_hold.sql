-- All mutations run after LockReviewRequest in the audit transaction.
-- name: HoldReview :exec
UPDATE review_requests
SET health_hold_at = statement_timestamp(), health_hold_by = sqlc.arg(actor)::uuid,
    health_hold_reason = sqlc.arg(reason)::text
WHERE id = sqlc.arg(id) AND health_hold_at IS NULL;

-- name: ReleaseReviewHold :exec
UPDATE review_requests r
SET due_at = CASE WHEN status IN ('queued','offered','in_review','awaiting_payment') AND due_at > health_hold_at
                  THEN due_at + (statement_timestamp() - health_hold_at) ELSE due_at END,
    unpaid_cleanup_at = CASE WHEN status = 'awaiting_payment'
        THEN COALESCE(unpaid_cleanup_at, created_at + interval '2 hours') + (statement_timestamp() - health_hold_at)
        ELSE unpaid_cleanup_at END,
    resubmit_by = CASE WHEN status = 'needs_info' AND resubmit_by > health_hold_at
                       THEN resubmit_by + (statement_timestamp() - health_hold_at) ELSE resubmit_by END,
    clarification_deadline = CASE WHEN status = 'clarifying' THEN (
        SELECT CASE WHEN COALESCE(r.clarification_deadline, rs.clarify_requested_at + interval '168 hours') > r.health_hold_at
            THEN COALESCE(r.clarification_deadline, rs.clarify_requested_at + interval '168 hours') + (statement_timestamp() - r.health_hold_at)
            ELSE r.clarification_deadline END
        FROM review_responses rs WHERE rs.request_id = r.id
    ) ELSE clarification_deadline END,
    health_hold_at = NULL, health_hold_by = NULL, health_hold_reason = NULL
WHERE r.id = $1 AND health_hold_at IS NOT NULL;

-- name: MaskReview :exec
UPDATE review_requests
SET health_masked_at = statement_timestamp(), health_masked_by = sqlc.arg(actor)::uuid,
    question = sqlc.arg(marker)::text,
    original_question = CASE WHEN original_question IS NOT NULL THEN sqlc.arg(marker) END,
    info_request = CASE WHEN info_request IS NOT NULL THEN sqlc.arg(marker) END,
    pb = CASE WHEN pb IS NOT NULL THEN sqlc.arg(marker) END,
    goal_time = CASE WHEN goal_time IS NOT NULL THEN sqlc.arg(marker) END,
    wind_speed = CASE WHEN wind_speed IS NOT NULL THEN sqlc.arg(marker) END,
    body_condition = CASE WHEN body_condition IS NOT NULL THEN sqlc.arg(marker) END,
    focus_note = CASE WHEN focus_note IS NOT NULL THEN sqlc.arg(marker) END,
    subject_description = CASE WHEN subject_description IS NOT NULL THEN sqlc.arg(marker) END
WHERE id = sqlc.arg(id) AND health_hold_at IS NOT NULL;

-- name: MaskReviewGroups :exec
UPDATE review_request_video_groups
SET title = sqlc.arg(marker)::text,
    focus_note = CASE WHEN focus_note IS NOT NULL THEN sqlc.arg(marker) END
WHERE request_id = sqlc.arg(id);

-- name: MaskReviewVideos :exec
UPDATE review_request_videos
SET race_time = CASE WHEN race_time IS NOT NULL THEN sqlc.arg(marker)::text END,
    wind_speed = CASE WHEN wind_speed IS NOT NULL THEN sqlc.arg(marker) END,
    body_condition = CASE WHEN body_condition IS NOT NULL THEN sqlc.arg(marker) END,
    subject_description = CASE WHEN subject_description IS NOT NULL THEN sqlc.arg(marker) END
WHERE request_id = sqlc.arg(id);

-- name: MaskReviewConsultations :exec
-- 依頼に紐づく追加質問（coaching_consultations）の文章も同じ印に置き換える。
-- 選手の質問・補足、コーチの確認質問・回答のどれにも健康情報が写りうるため4欄とも対象。
-- 空欄・NULL（未記入や保持期限で消えた分）はそのまま残す。動画は依頼本体と同じく残す（表示停止で隠れる）。
UPDATE coaching_consultations
SET question = CASE WHEN question <> '' THEN sqlc.arg(marker)::text ELSE question END,
    answer = CASE WHEN answer <> '' THEN sqlc.arg(marker) ELSE answer END,
    clarify_body = CASE WHEN clarify_body IS NOT NULL THEN sqlc.arg(marker) END,
    clarification = CASE WHEN clarification IS NOT NULL THEN sqlc.arg(marker) END,
    updated_at = now()
WHERE review_request_id = sqlc.arg(id)::uuid;

-- name: DeleteReviewConsultationTranslations :exec
-- 追加質問の訳（現行の項目行と旧形式 consultation_translations）を消す。訳は原文の写しのため。
WITH del_legacy AS (
    DELETE FROM consultation_translations t
    USING coaching_consultations c
    WHERE c.id = t.consultation_id AND c.review_request_id = $1
)
DELETE FROM coaching_translation_items i
USING coaching_consultations c
WHERE i.ref_type = 'consultation' AND i.ref_id = c.id AND c.review_request_id = $1;

-- name: DeleteReviewTranslations :exec
DELETE FROM review_translations WHERE request_id = $1;

-- name: DeleteReviewTranslationItems :exec
DELETE FROM coaching_translation_items WHERE ref_type = 'review' AND ref_id = $1;

-- name: ReviewTranslationAllowed :one
SELECT EXISTS (SELECT 1 FROM review_requests WHERE id = sqlc.arg(id)
    AND health_hold_at IS NULL AND health_masked_at IS NOT DISTINCT FROM sqlc.narg(masked_at)::timestamptz);
