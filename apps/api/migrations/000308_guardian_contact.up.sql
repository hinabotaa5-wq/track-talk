-- 新しい通報理由を受け付け、既存行は 000309 で検証する。
ALTER TABLE reports DROP CONSTRAINT reports_reason_check,
    ADD CONSTRAINT reports_reason_check CHECK (reason IN ('spam','harassment','misinfo','other','off_platform_contact','child_safety')) NOT VALID;
ALTER TABLE minor_purchase_declarations
    ADD COLUMN guardian_email text,
    ADD COLUMN guardian_payment_id uuid,
    ADD COLUMN guardian_purchased_at timestamptz,
    ADD COLUMN guardian_coach_name text,
    ADD COLUMN guardian_sent_at timestamptz;
CREATE INDEX minor_guardian_payment_idx ON minor_purchase_declarations (guardian_payment_id, declared_at DESC)
    WHERE guardian_payment_id IS NOT NULL;
