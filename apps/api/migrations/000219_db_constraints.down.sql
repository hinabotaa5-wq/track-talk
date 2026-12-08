COMMENT ON COLUMN injury_group_stage_log.note_id IS NULL;
COMMENT ON COLUMN reports.target_id IS NULL;
COMMENT ON COLUMN coach_refund_applications.earning_reference_id IS NULL;
COMMENT ON COLUMN review_feedbacks.coach_id IS NULL;
COMMENT ON COLUMN review_requests.requested_coach_id IS NULL;

ALTER TABLE coaching_messages DROP CONSTRAINT coaching_messages_review_submission_id_fkey;
ALTER TABLE coach_prices DROP CONSTRAINT coach_prices_application_id_fkey;
ALTER TABLE privacy_consents DROP CONSTRAINT privacy_consents_kind_check;
ALTER TABLE notification_jobs DROP CONSTRAINT notification_jobs_kind_check;
ALTER TABLE guardian_consent_events
    DROP CONSTRAINT guardian_consent_events_self_pay_limit_yen_check,
    DROP CONSTRAINT guardian_consent_events_previous_self_pay_limit_yen_check;
ALTER TABLE minor_purchase_declarations DROP CONSTRAINT minor_purchase_declarations_amount_yen_check;
ALTER TABLE guardian_notices DROP CONSTRAINT guardian_notices_amount_yen_check;
ALTER TABLE coaching_absence_extensions DROP CONSTRAINT coaching_absence_extensions_price_yen_check;
ALTER TABLE coaching_contracts
    DROP CONSTRAINT coaching_contracts_price_yen_check,
    DROP CONSTRAINT coaching_contracts_support_refund_amount_yen_check,
    DROP CONSTRAINT coaching_contracts_travel_fee_yen_check;
