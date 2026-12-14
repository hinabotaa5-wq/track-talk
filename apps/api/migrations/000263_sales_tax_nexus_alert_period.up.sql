-- Nexus alerts are per measurement period: a calendar-year state
-- (e.g. PA previous-year determination) must re-notify in a new
-- period even if a previous period reached a higher level.
ALTER TABLE sales_tax_nexus_alerts
    ADD COLUMN period_key text NOT NULL DEFAULT 'all';
ALTER TABLE sales_tax_nexus_alerts
    DROP CONSTRAINT sales_tax_nexus_alerts_pkey,
    ADD PRIMARY KEY (state, level, period_key);
