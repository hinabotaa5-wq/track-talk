ALTER TABLE coach_price_applications
    DROP COLUMN operator_notice_sent_at;

ALTER TABLE review_requests
    DROP COLUMN operator_notice_sent_at;

ALTER TABLE fraud_disputes
    DROP COLUMN operator_notice_sent_at;

ALTER TABLE coach_profiles
    DROP COLUMN payout_notice_sent_at;
