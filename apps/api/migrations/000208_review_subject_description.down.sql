-- 注意：この down は、000208 で追加した「動画の中でどの選手か」（subject_description）の列を2つとも消す。値がある行があると、その値は失われ、戻せない。
ALTER TABLE review_request_videos
    DROP CONSTRAINT review_request_videos_subject_description_length;

ALTER TABLE review_request_videos
    DROP COLUMN subject_description;

ALTER TABLE review_requests
    DROP CONSTRAINT review_requests_subject_description_length;

ALTER TABLE review_requests
    DROP COLUMN subject_description;
