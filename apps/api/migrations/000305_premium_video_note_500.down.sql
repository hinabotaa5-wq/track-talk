-- 本体 #2285 の戻し。500文字を超える記入がある依頼があると制約追加に失敗する（その場合は戻さない）。
ALTER TABLE review_request_video_groups
    DROP CONSTRAINT review_request_video_groups_focus_note_length,
    ADD CONSTRAINT review_request_video_groups_focus_note_length
        CHECK (focus_note IS NULL OR char_length(focus_note) BETWEEN 1 AND 300);
