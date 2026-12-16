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

-- チャージバックと口座登録完了の通知も、送信済みの印で二重送信を防ぐ。
-- 既存の異議と、既に受け取り可能なコーチは通知済みとして埋める。
ALTER TABLE fraud_disputes
    ADD COLUMN operator_notice_sent_at timestamptz;

UPDATE fraud_disputes
SET operator_notice_sent_at = created_at;

ALTER TABLE coach_profiles
    ADD COLUMN payout_notice_sent_at timestamptz;

UPDATE coach_profiles
SET payout_notice_sent_at = now()
WHERE payouts_enabled;
