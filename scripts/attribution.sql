-- Gross captured sales before refunds. Amounts in yen or US cents, including tax.
WITH purchases AS (
    SELECT s.source, 'JPY' AS currency, p.amount_yen AS amount
    FROM review_payments p
    LEFT JOIN purchase_sources s ON s.payment_id = p.id
    WHERE p.captured_at IS NOT NULL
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
