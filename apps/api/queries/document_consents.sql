-- name: RecordDocumentConsents :exec
-- One statement records the complete displayed set atomically; retries preserve the first timestamp.
INSERT INTO document_consents (user_id, document, version)
VALUES (sqlc.arg(user_id)::uuid, 'terms', sqlc.arg(terms_version)::text),
       (sqlc.arg(user_id)::uuid, 'guidelines', sqlc.arg(guidelines_version)::text),
       (sqlc.arg(user_id)::uuid, 'privacy', sqlc.arg(privacy_version)::text)
ON CONFLICT (user_id, document, version) DO NOTHING;

-- name: HasAnyDocumentConsents :one
-- 初回同意の有無。規約変更は通知＋継続利用で同意とみなすため（#1864）、
-- 版が古くても3文書そろって同意記録があれば true。
SELECT count(DISTINCT document) = 3 FROM document_consents
WHERE user_id = sqlc.arg(user_id)::uuid
  AND document IN ('terms', 'guidelines', 'privacy');

-- name: KeepDocumentConsentsOnWithdraw :exec
-- Same transaction sources and timestamp as KeepGuardianRecordsOnWithdraw, before profiles/payments lose their user.
-- USD 注文は KeepGuardianRecordsOnWithdraw には入れない（未成年は米国購入の対象外のため）。こちらだけに足す（#2157）。
UPDATE document_consents dc SET account_deleted_at = now(),
    last_transaction_at = (
        SELECT max(t) FROM (
            SELECT max(GREATEST(p.captured_at, p.refunded_at)) AS t FROM review_payments p
            WHERE p.payer_id = dc.user_id AND p.status IN ('captured', 'partially_refunded', 'refunded')
            UNION ALL
            SELECT max(GREATEST(c.paid_at, CASE WHEN c.payment_state = 'refunded' THEN c.updated_at END)) FROM coaching_consultations c
            WHERE c.requester_id = dc.user_id AND c.contract_id IS NULL AND c.payment_state <> 'unpaid'
            UNION ALL
            SELECT max(n.purchased_at) FROM guardian_notices n
            WHERE n.minor_id = dc.user_id AND n.kind = 'purchase'
            UNION ALL
            -- 米国（USD）の注文（#2157）: 支払い・提供完了・返金／チャージバックの最も遅い時刻。テスト注文は含めない。
            SELECT max(GREATEST(o.paid_at, o.provision_completed_at,
                (SELECT max(e.occurred_at) FROM order_record_events e
                 WHERE e.order_id = o.order_id AND e.kind IN ('refund', 'chargeback'))))
            FROM commerce_orders o
            WHERE o.user_id = dc.user_id AND o.paid_at IS NOT NULL AND NOT o.is_test
        ) x
    )
WHERE dc.user_id = sqlc.arg(user_id)::uuid;

-- name: DeleteExpiredDocumentConsents :execrows
DELETE FROM document_consents
WHERE account_deleted_at IS NOT NULL
  AND COALESCE(last_transaction_at, consented_at) < sqlc.arg(cutoff)::timestamptz;

-- name: DeleteExpiredConsentLogs :execrows
-- 同意ログ（文書同意の複製と米国・コーチ・健康関連の同意）は、退会してプロフィールが無く、文書同意の記録も
-- 消えた人の分だけ、同意から5年を過ぎたら消す（document_consents と同じ5年、穴調査 6-3）。
DELETE FROM consent_logs cl
WHERE cl.consented_at < sqlc.arg(cutoff)::timestamptz
  AND NOT EXISTS (SELECT 1 FROM profiles p WHERE p.id = cl.user_id)
  AND NOT EXISTS (SELECT 1 FROM document_consents dc WHERE dc.user_id = cl.user_id);

-- name: DeleteExpiredAgeAssessments :execrows
-- 年齢判定の記録も同じ条件で消す（user_id が無い行は判定から5年）（穴調査 6-3）。
DELETE FROM age_assessments a
WHERE a.assessed_at < sqlc.arg(cutoff)::timestamptz
  AND (a.user_id IS NULL OR (
    NOT EXISTS (SELECT 1 FROM profiles p WHERE p.id = a.user_id)
    AND NOT EXISTS (SELECT 1 FROM document_consents dc WHERE dc.user_id = a.user_id)));
