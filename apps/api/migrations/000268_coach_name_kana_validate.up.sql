-- 000267 で NOT VALID で追加した制約を検証する（制約の追加と検証は
-- 分ける決まり、docs/cloud-run-deploy.md）。既存行は空文字か 000267 で
-- 入れた読みだけのため違反はない。
ALTER TABLE coach_profiles
    VALIDATE CONSTRAINT coach_profiles_name_kana_format;
