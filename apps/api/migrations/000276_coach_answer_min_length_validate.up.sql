-- 000275 で NOT VALID で追加した制約を検証する（制約の追加と検証は
-- 分ける決まり、docs/cloud-run-deploy.md）。既存行は各300字以内で
-- 新しい1000字上限に違反しない。
ALTER TABLE review_responses
    VALIDATE CONSTRAINT review_responses_good_point_length;
ALTER TABLE review_responses
    VALIDATE CONSTRAINT review_responses_drill_length;
ALTER TABLE review_responses
    VALIDATE CONSTRAINT review_responses_hitokoto_length;
