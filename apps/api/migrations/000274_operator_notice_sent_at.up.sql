-- 運営者通知メール（価格申請は10分後、申し込みは1時間後）の送信済みの印。
-- 既存行のうち、適用時点で既に期限を過ぎているものは通知済みとして埋め、
-- デプロイ直後に過去分が一斉に送られないようにする。期限前の既存行は
-- operator_notice_sent_at が NULL のまま残り、期限が来たら通知される。
ALTER TABLE coach_price_applications
    ADD COLUMN operator_notice_sent_at timestamptz;

ALTER TABLE review_requests
    ADD COLUMN operator_notice_sent_at timestamptz;

UPDATE coach_price_applications
SET operator_notice_sent_at = updated_at
WHERE updated_at <= now() - interval '10 minutes';

UPDATE review_requests
SET operator_notice_sent_at = created_at
WHERE created_at <= now() - interval '1 hour';
