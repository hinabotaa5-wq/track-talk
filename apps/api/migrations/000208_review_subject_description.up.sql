-- 申込で選手が書く「動画の中でどの選手か」（本体 #1175）。レーン・服装・位置など、コーチが動画の中で依頼者を特定するための情報。
-- スタンダードは依頼全体で1つ（review_requests）、プレミアムは動画1本ごと（review_request_videos）。
-- 新規作成時の必須化は API の検証で担保する（000198 の focus_note と同じ方式）。既存行は NULL のまま（遡及入力はしない）。
ALTER TABLE review_requests
    ADD COLUMN subject_description text;

ALTER TABLE review_requests
    ADD CONSTRAINT review_requests_subject_description_length CHECK (subject_description IS NULL OR char_length(subject_description) BETWEEN 1 AND 100);

ALTER TABLE review_request_videos
    ADD COLUMN subject_description text;

ALTER TABLE review_request_videos
    ADD CONSTRAINT review_request_videos_subject_description_length CHECK (subject_description IS NULL OR char_length(subject_description) BETWEEN 1 AND 100);
