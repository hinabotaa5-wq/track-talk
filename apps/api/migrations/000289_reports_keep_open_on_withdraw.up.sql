-- 未解決の通報は、申告者が退会しても運営の対応が終わるまで残す（穴調査 2026-12-17 中・6-5）。
-- 退会時は申告者IDだけを外す（NULL）。対応済みの通報は従来どおり退会で消す。
-- FK（ON DELETE RESTRICT）はそのまま。NULL は FK に当たらない。UNIQUE (reporter_id, target_type, target_id) は NULL 同士を区別しない。
ALTER TABLE reports ALTER COLUMN reporter_id DROP NOT NULL;
