-- 000265 で NOT VALID で追加した制約を検証する（制約の追加と検証は
-- 分ける決まり、docs/cloud-run-deploy.md）。既存行は 000265 で
-- 100m/200m/400m の単一種目だけを埋め、それ以外は空配列のため違反はない。
ALTER TABLE review_requests
    VALIDATE CONSTRAINT review_requests_events_check;
