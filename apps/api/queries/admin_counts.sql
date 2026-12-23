-- name: CountAdminUnhandled :one
-- 管理画面（/admin）のタブに出す赤バッジの未対応数（本体 #2384）。一覧 API の meta.total（全件数）とは別に、
-- 対応が残っている件数だけを1回で返す。通報は status='open'（reviewed/actioned/dismissed は対応済み）、
-- 問い合わせ系は source 別に responded_at IS NULL（未返信）を数える。
SELECT
  (SELECT count(*) FROM reports WHERE status = 'open')::bigint AS reports_open,
  (SELECT count(*) FROM inquiries WHERE source = 'feedback' AND responded_at IS NULL)::bigint AS feedback_unresponded,
  (SELECT count(*) FROM inquiries WHERE source = 'contact' AND responded_at IS NULL)::bigint AS contact_unresponded,
  (SELECT count(*) FROM inquiries WHERE source = 'product_request' AND responded_at IS NULL)::bigint AS requests_unresponded,
  -- コーチタブの要対応（本体 #2385）：審査待ちのコーチ応募と、承認待ちの価格申請。
  -- 応募時の希望価格（source='coach_apply'）は応募側で数えるので、価格申請には入れない（二重に数えない）。
  -- 価格申請は運営者通知の10分遅延とは別に、申請直後から数える。
  (SELECT count(*) FROM coach_profiles WHERE status = 'pending')::bigint AS coach_applications_pending,
  (SELECT count(*) FROM coach_price_applications a JOIN coach_profiles cp ON cp.profile_id = a.coach_id
    WHERE a.status = 'pending' AND a.source <> 'coach_apply')::bigint AS coach_prices_pending;
