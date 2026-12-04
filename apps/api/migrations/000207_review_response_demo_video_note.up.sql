-- 見本動画の「見どころ」（本体 #1177）。コーチが見本動画を付けるとき、どこを・何に注目して見るかを書く欄。
-- 動画を付ける返答では必須、動画なしでは空（どちらも API で検証する）。既存の返答は NULL のまま残し、表示側で文だけ出さない。
-- 翻訳の対象には含めない（hitokoto と同じく原文のまま表示する）。
ALTER TABLE review_responses
    ADD COLUMN demo_video_note text;

ALTER TABLE review_responses
    ADD CONSTRAINT review_responses_demo_video_note_length CHECK (demo_video_note IS NULL OR char_length(demo_video_note) BETWEEN 1 AND 300);
