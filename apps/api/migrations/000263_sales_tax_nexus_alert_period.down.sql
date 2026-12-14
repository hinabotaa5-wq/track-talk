DELETE FROM sales_tax_nexus_alerts a
USING sales_tax_nexus_alerts b
WHERE a.state = b.state AND a.level = b.level
  AND a.period_key > b.period_key;
ALTER TABLE sales_tax_nexus_alerts
    DROP CONSTRAINT sales_tax_nexus_alerts_pkey,
    ADD PRIMARY KEY (state, level);
ALTER TABLE sales_tax_nexus_alerts DROP COLUMN period_key;
