-- name: ListNYPayments :many
WITH payments AS (
    SELECT paid_at AS paid, 'JPY'::text AS currency, amount_yen::bigint AS amount
    FROM coach_payouts WHERE coach_id = sqlc.arg(coach_id)::uuid AND status='paid'
    UNION ALL
    SELECT sent_at, currency, amount_minor
    FROM coach_remittances WHERE coach_id = sqlc.arg(coach_id)::uuid AND status='sent'
), dates AS (
    SELECT *, (paid AT TIME ZONE 'Asia/Tokyo')::date AS day_jst
    FROM payments WHERE paid BETWEEN sqlc.arg(as_of)::timestamptz - interval '2880 hours' AND sqlc.arg(as_of)::timestamptz
)
SELECT d.currency::text AS currency, d.amount::bigint AS amount,
    coalesce((SELECT t.rate_micros FROM ttm_rates t WHERE t.currency='USD'
       AND t.published_on BETWEEN d.day_jst-14 AND d.day_jst ORDER BY t.published_on DESC LIMIT 1),0)::bigint AS usd,
    coalesce((SELECT t.rate_micros FROM ttm_rates t WHERE t.currency='GBP'
       AND t.published_on BETWEEN d.day_jst-14 AND d.day_jst ORDER BY t.published_on DESC LIMIT 1),0)::bigint AS gbp
FROM dates d;

-- name: ClaimNYNotice :execrows
INSERT INTO ny_aggregate_notice_state(coach_id,kind,notified_at,effective_cents)
VALUES ($1,$2,$3,$4)
ON CONFLICT (coach_id) DO UPDATE SET kind=excluded.kind,notified_at=excluded.notified_at,effective_cents=excluded.effective_cents
WHERE ny_aggregate_notice_state.kind<>excluded.kind;

-- name: ClearNYNotice :exec
DELETE FROM ny_aggregate_notice_state WHERE coach_id=$1;
