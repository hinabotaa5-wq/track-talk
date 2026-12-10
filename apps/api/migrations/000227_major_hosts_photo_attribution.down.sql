ALTER TABLE major_hosts
    DROP COLUMN IF EXISTS image_author,
    DROP COLUMN IF EXISTS image_license,
    DROP COLUMN IF EXISTS image_license_url,
    DROP COLUMN IF EXISTS image_source_url,
    DROP COLUMN IF EXISTS image_title;
