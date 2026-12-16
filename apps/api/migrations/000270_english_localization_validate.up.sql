-- 000269 で NOT VALID で追加した制約を検証する（制約の追加と検証は
-- 分ける決まり、docs/cloud-run-deploy.md）。既存行の system_kind は
-- 不在日の3値か NULL のみのため違反はない。
ALTER TABLE coaching_messages
    VALIDATE CONSTRAINT coaching_messages_system_kind_check;
