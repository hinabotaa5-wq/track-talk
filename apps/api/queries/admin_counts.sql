-- name: CountAdminUnhandled :one
-- 管理画面（/admin）のタブに出す赤バッジの未対応数（本体 #2384）。一覧 API の meta.total（全件数）とは別に、
-- 対応が残っている件数だけを1回で返す。通報は status='open'（reviewed/actioned/dismissed は対応済み）、
-- 問い合わせ系は source 別に responded_at IS NULL（未返信）を数える。
SELECT
  (SELECT count(*) FROM reports WHERE status = 'open')::bigint AS reports_open,
  (SELECT count(*) FROM inquiries WHERE source = 'feedback' AND responded_at IS NULL)::bigint AS feedback_unresponded,
  (SELECT count(*) FROM inquiries WHERE source = 'contact' AND responded_at IS NULL)::bigint AS contact_unresponded,
  (SELECT count(*) FROM inquiries WHERE source = 'product_request' AND responded_at IS NULL)::bigint AS requests_unresponded;
