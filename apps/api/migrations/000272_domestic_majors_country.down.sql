DELETE FROM domestic_majors WHERE country = 'us';
ALTER TABLE domestic_majors DROP CONSTRAINT domestic_majors_pkey;
ALTER TABLE domestic_majors ADD PRIMARY KEY (slug, year);
ALTER TABLE domestic_majors DROP COLUMN country;
