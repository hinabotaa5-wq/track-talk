ALTER TABLE domestic_majors
    ADD COLUMN country text NOT NULL DEFAULT 'jp' CHECK (country IN ('jp', 'us')),
    DROP CONSTRAINT domestic_majors_pkey,
    ADD PRIMARY KEY (country, slug, year);
