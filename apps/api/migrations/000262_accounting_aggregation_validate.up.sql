-- 000261 で NOT VALID で追加した制約を検証する（制約の追加と検証は
-- 分ける決まり、docs/cloud-run-deploy.md）。既存行の kind は旧値域内、
-- chargeback 行は存在しないため違反はない。
ALTER TABLE order_record_events
    VALIDATE CONSTRAINT order_record_events_kind_check;
ALTER TABLE order_record_events
    VALIDATE CONSTRAINT order_record_events_chargeback_object_check;
