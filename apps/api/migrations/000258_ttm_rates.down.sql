DROP INDEX IF EXISTS order_record_events_unit_idx;
ALTER TABLE order_record_events DROP COLUMN IF EXISTS ttm_published_on;
DROP TABLE IF EXISTS ttm_rates;
