-- 注意：この down は、000207 で追加した見本動画の「見どころ」（demo_video_note）の列を消す。値がある行があると、その値は失われ、戻せない。
ALTER TABLE review_responses
    DROP CONSTRAINT review_responses_demo_video_note_length;

ALTER TABLE review_responses
    DROP COLUMN demo_video_note;
