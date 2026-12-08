-- 列を消すと列単位の UPDATE 権限も消える。SELECT・INSERT は 000220 より前から使っているので外さない。
DROP INDEX IF EXISTS cloudinary_retirements_purge_pending;
ALTER TABLE cloudinary_retirements
    DROP CONSTRAINT IF EXISTS cloudinary_retirements_purge_kind,
    DROP COLUMN IF EXISTS purge_delivery,
    DROP COLUMN IF EXISTS purge_resource;
