-- 経路を記録する動画添削（JPY）と米国注文（USD）だけを集計し、継続プラン・相談は対象外とする。
-- 動画添削は担当・指名先がテスト用コーチの依頼を除く。依頼が消えた確定済み決済はテスト判別ができないため、決済側に経路が残っていても unknown に数える。
-- 米国のテスト注文は除く。返金後も元の件数・金額を維持し、通貨をまたいで足さない。
-- Gross captured sales before refunds. Amounts in yen or US cents, including tax.
WITH purchases AS (
    SELECT s.source, 'JPY' AS currency, p.amount_yen AS amount
    FROM review_payments p
    LEFT JOIN review_requests r ON r.id = p.request_id
    LEFT JOIN purchase_sources s ON s.payment_id = p.id AND r.id IS NOT NULL
    WHERE p.captured_at IS NOT NULL
      AND NOT EXISTS (
          SELECT 1 FROM coach_profiles c
          WHERE c.is_test AND c.profile_id IN (r.coach_id, r.requested_coach_id)
      )
    UNION ALL
    SELECT s.source, o.currency, o.charged_minor
    FROM order_records o
    LEFT JOIN purchase_sources s ON s.order_id = o.order_id
    WHERE o.currency = 'USD' AND NOT o.is_test
)
SELECT COALESCE(source, 'unknown') AS source, currency,
       count(*) AS purchases, sum(amount) AS gross_minor
FROM purchases
GROUP BY source, currency
ORDER BY currency, source;
