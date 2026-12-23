-- name: InsertReviewFeedback :one
-- 返却された添削への感想（本体 #911、#1883 で即時・非匿名化）。1添削につき1件まで（request_id の UNIQUE）。
-- 新規分は anonymous=false で即時表示。既存の匿名分（anonymous=true）は送信から7日たつまでコーチには見せない。
INSERT INTO review_feedbacks (id, request_id, coach_id, body, visible_at, anonymous, notified_at)
VALUES (sqlc.arg(id), sqlc.arg(request_id), sqlc.arg(coach_id), sqlc.arg(body)::text, now(), false, now())
ON CONFLICT (request_id) DO NOTHING
RETURNING visible_at;

-- name: ReviewFeedbackSubmitted :one
-- 選手本人に、その依頼へ感想を送ったかどうかだけを返す。
SELECT EXISTS (
    SELECT 1 FROM review_feedbacks WHERE request_id = sqlc.arg(request_id)
)::boolean;

-- name: ListVisibleCoachFeedbacks :many
-- コーチに見せる感想。表示開始を過ぎた自分宛てのものだけ。
-- 匿名分（#1883 以前に送られたもの）は、ハンドラ側で依頼ID・種目・送信日を落として id と本文だけ返す。
-- 非匿名分は依頼ID・種目・送信日を返す。
-- 本文を消した行（宛先のコーチが退会したもの）は返さない。退会したコーチがここに来ることはないが、念のため除く。
SELECT f.id, f.body::text AS body, f.anonymous, f.created_at, f.request_id, r.event
FROM review_feedbacks f
LEFT JOIN review_requests r ON r.id = f.request_id
WHERE f.coach_id = sqlc.arg(coach_id)
  AND f.visible_at <= now()
  AND f.body IS NOT NULL
ORDER BY f.visible_at DESC, f.id DESC
LIMIT 200;

-- name: MarkReviewFeedbacksNotified :many
-- 匿名分のうち表示開始を過ぎて、まだ知らせていない感想に印をつけ、知らせる先のコーチを返す。tick から呼ぶ。
-- 非匿名分は送信時に即時通知し notified_at が入っているため対象にならない。
-- 印をつけた行だけを返すので、tick が重なっても同じ感想を二度知らせない。
UPDATE review_feedbacks
SET notified_at = now()
WHERE anonymous
  AND visible_at <= now()
  AND notified_at IS NULL
RETURNING coach_id;

-- name: ClearWithdrawnCoachFeedbackBodies :exec
-- 退会するコーチ宛ての感想の本文を消す（実行プロンプト C）。感想を読めるのは宛先のコーチ本人だけなので、
-- 退会で読む人がいなくなった本文を残さない。行は消さない（選手側の「感想を送りました」表示と
-- 1添削1件の制限が行の有無に依るため）。行は依頼が消えるとき（選手の退会など）に CASCADE で消える。
UPDATE review_feedbacks
SET body = NULL
WHERE coach_id = sqlc.arg(user_id)::uuid
  AND body IS NOT NULL;
