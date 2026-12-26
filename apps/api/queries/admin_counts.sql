-- name: CountAdminUnhandled :one
-- 管理画面のバッジ用。通報は未対応、feedback と contact は未読（応答済みを除く）を数える。
SELECT
  (SELECT count(*) FROM reports WHERE status = 'open')::bigint AS reports_open,
  (SELECT count(*) FROM privacy_rights_requests WHERE status IN ('received', 'processing', 'appealed'))::bigint AS privacy_pending,
  (SELECT count(*) FROM inquiries WHERE source = 'feedback' AND admin_seen_at IS NULL AND responded_at IS NULL)::bigint AS feedback_unseen,
  (SELECT count(*) FROM inquiries WHERE source = 'contact' AND admin_seen_at IS NULL AND responded_at IS NULL)::bigint AS contact_unseen,
  (SELECT count(*) FROM inquiries WHERE source = 'product_request' AND responded_at IS NULL)::bigint AS requests_unresponded,
  -- コーチタブの要対応（本体 #2385）：審査待ちのコーチ応募と、承認待ちの価格申請。
  -- 応募時の希望価格（source='coach_apply'）は応募側で数えるので、価格申請には入れない（二重に数えない）。
  -- 価格申請は運営者通知の10分遅延とは別に、申請直後から数える。
  (SELECT count(*) FROM coach_profiles WHERE status = 'pending')::bigint AS coach_applications_pending,
  (SELECT count(*) FROM coach_price_applications a JOIN coach_profiles cp ON cp.profile_id = a.coach_id
    WHERE a.status = 'pending' AND a.source <> 'coach_apply')::bigint AS coach_prices_pending;
