-- 旧版でも通報の分類を詳細の先頭に残す。
UPDATE reports SET detail = '[' || reason || '] ' || COALESCE(detail,''), reason = 'other'
WHERE reason IN ('off_platform_contact','child_safety');
ALTER TABLE reports DROP CONSTRAINT reports_reason_check,
    ADD CONSTRAINT reports_reason_check CHECK (reason IN ('spam','harassment','misinfo','other'));
ALTER TABLE minor_purchase_declarations
    DROP COLUMN guardian_email, DROP COLUMN guardian_payment_id,
    DROP COLUMN guardian_purchased_at, DROP COLUMN guardian_coach_name, DROP COLUMN guardian_sent_at;
