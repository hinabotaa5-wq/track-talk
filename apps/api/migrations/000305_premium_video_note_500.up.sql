-- プレミアム動画単位化（本体 #2285）。選手記入欄は動画ごと500文字。
-- 内部保存は既存のグループ行を1動画1行で再利用するため、focus_note の上限だけを300から500へ広げる。
-- 既存行は変換しない（300文字以内のまま）。制約の追加と検証は分ける決まりのため NOT VALID で付け、
-- 検証は 000306 で行う。
ALTER TABLE review_request_video_groups
    DROP CONSTRAINT review_request_video_groups_focus_note_length,
    ADD CONSTRAINT review_request_video_groups_focus_note_length
        CHECK (focus_note IS NULL OR char_length(focus_note) BETWEEN 1 AND 500) NOT VALID;
