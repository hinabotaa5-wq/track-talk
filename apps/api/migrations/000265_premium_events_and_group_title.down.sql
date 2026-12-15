-- 本体 #1882 の巻き戻し。同じテーマ名のグループが複数ある依頼があると
-- 一意インデックスの再作成は失敗する（その場合は重複を解消してから戻す）。
CREATE UNIQUE INDEX review_request_video_groups_title_key
    ON review_request_video_groups (request_id, title);

ALTER TABLE review_requests
    DROP CONSTRAINT review_requests_events_check,
    DROP COLUMN events;
