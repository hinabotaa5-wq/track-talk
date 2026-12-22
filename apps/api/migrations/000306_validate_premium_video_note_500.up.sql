-- migration 000305 で NOT VALID のまま付けた review_request_video_groups_focus_note_length を、
-- 既存行についても検証する（本体 #2285）。制約の追加と検証は別の migration に分ける決まり
-- （docs/cloud-run-deploy.md）の後半。新しい制約は旧制約（300文字）を広げるだけなので既存行は
-- すべて満たす。それでも違反行があったときにデプロイを止めないよう、違反があれば WARNING を
-- 残して未検証のままにする（000300 と同じ形）。
DO $$
BEGIN
    BEGIN
        ALTER TABLE review_request_video_groups VALIDATE CONSTRAINT review_request_video_groups_focus_note_length;
    EXCEPTION WHEN check_violation THEN
        RAISE WARNING 'constraint review_request_video_groups.review_request_video_groups_focus_note_length has existing violating rows; left NOT VALID';
    END;
END
$$;
