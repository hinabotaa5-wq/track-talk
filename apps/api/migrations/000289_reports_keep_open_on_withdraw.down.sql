-- 申告者IDを外した未解決通報があると戻せない（NOT NULL に違反する）。その場合は前進修正で扱う。
ALTER TABLE reports ALTER COLUMN reporter_id SET NOT NULL;
