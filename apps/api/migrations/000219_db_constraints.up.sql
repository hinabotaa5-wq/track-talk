-- 既存行の調査を済ませた列に制約を追加する。先に新しい書き込みに適用し、その後に既存行を検証する。
ALTER TABLE coaching_contracts
    ADD CONSTRAINT coaching_contracts_price_yen_check CHECK (price_yen > 0) NOT VALID,
    ADD CONSTRAINT coaching_contracts_support_refund_amount_yen_check CHECK (support_refund_amount_yen > 0) NOT VALID,
    ADD CONSTRAINT coaching_contracts_travel_fee_yen_check CHECK (travel_fee_yen BETWEEN 0 AND 100000) NOT VALID;
ALTER TABLE coaching_absence_extensions
    ADD CONSTRAINT coaching_absence_extensions_price_yen_check CHECK (price_yen > 0) NOT VALID;
ALTER TABLE guardian_notices
    ADD CONSTRAINT guardian_notices_amount_yen_check CHECK (amount_yen >= 0) NOT VALID;
ALTER TABLE minor_purchase_declarations
    ADD CONSTRAINT minor_purchase_declarations_amount_yen_check CHECK (amount_yen >= 0) NOT VALID;
ALTER TABLE guardian_consent_events
    ADD CONSTRAINT guardian_consent_events_self_pay_limit_yen_check CHECK (self_pay_limit_yen > 0) NOT VALID,
    ADD CONSTRAINT guardian_consent_events_previous_self_pay_limit_yen_check CHECK (previous_self_pay_limit_yen > 0) NOT VALID;
-- enqueuePostNotification の呼び出し元、coach.go の審査ジョブ、writeNotificationJob の review_offer。
ALTER TABLE notification_jobs
    ADD CONSTRAINT notification_jobs_kind_check CHECK (kind IN (
        'recruitment_post', 'practice_application', 'practice_accepted', 'practice_rate',
        'post_like', 'comment_reply', 'comment', 'coach_rejected', 'coach_identity_end', 'review_offer'
    )) NOT VALID;
ALTER TABLE privacy_consents
    ADD CONSTRAINT privacy_consents_kind_check CHECK (kind IN ('overseas')) NOT VALID;

-- 価格と回答本文は親が消えても利用できる。申請の来歴と動画へのリンクだけを外す。
ALTER TABLE coach_prices
    ADD CONSTRAINT coach_prices_application_id_fkey FOREIGN KEY (application_id)
        REFERENCES coach_price_applications (id) ON DELETE SET NULL NOT VALID;
ALTER TABLE coaching_messages
    ADD CONSTRAINT coaching_messages_review_submission_id_fkey FOREIGN KEY (review_submission_id)
        REFERENCES coaching_messages (id) ON DELETE SET NULL NOT VALID;

ALTER TABLE coaching_contracts
    VALIDATE CONSTRAINT coaching_contracts_price_yen_check,
    VALIDATE CONSTRAINT coaching_contracts_support_refund_amount_yen_check,
    VALIDATE CONSTRAINT coaching_contracts_travel_fee_yen_check;
ALTER TABLE coaching_absence_extensions VALIDATE CONSTRAINT coaching_absence_extensions_price_yen_check;
ALTER TABLE guardian_notices VALIDATE CONSTRAINT guardian_notices_amount_yen_check;
ALTER TABLE minor_purchase_declarations VALIDATE CONSTRAINT minor_purchase_declarations_amount_yen_check;
ALTER TABLE guardian_consent_events
    VALIDATE CONSTRAINT guardian_consent_events_self_pay_limit_yen_check,
    VALIDATE CONSTRAINT guardian_consent_events_previous_self_pay_limit_yen_check;
ALTER TABLE notification_jobs VALIDATE CONSTRAINT notification_jobs_kind_check;
ALTER TABLE privacy_consents VALIDATE CONSTRAINT privacy_consents_kind_check;
ALTER TABLE coach_prices VALIDATE CONSTRAINT coach_prices_application_id_fkey;
ALTER TABLE coaching_messages VALIDATE CONSTRAINT coaching_messages_review_submission_id_fkey;

COMMENT ON COLUMN review_requests.requested_coach_id IS
    '申込み時の指名先。退会後も指名の記録と、指名ありの場合の期限切れ処理を維持するため FK を張らない。';
COMMENT ON COLUMN review_feedbacks.coach_id IS
    '返却時の担当コーチ。感想は依頼の削除に従い、コーチの退会ではこの控えを消さない。';
COMMENT ON COLUMN coach_refund_applications.earning_reference_id IS
    '元報酬の照合用控え。報酬が削除され earning_id が NULL になっても精算履歴を残すため FK を張らない。';
COMMENT ON COLUMN reports.target_id IS
    'target_type に対応する多態 ID。対象が削除されたあとも通報の記録に残すため FK を張らない。';
COMMENT ON COLUMN injury_group_stage_log.note_id IS
    'この記録自身の次の人への一言を指す公開用 ID。他表の親 ID ではない。';
