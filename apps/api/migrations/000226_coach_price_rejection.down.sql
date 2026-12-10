-- 000226 を戻す。却下した申請は取り下げ（withdrawn）として残し（withdrawn_at = rejected_at）、却下の列と制約を外す。
ALTER TABLE coach_price_applications
    DROP CONSTRAINT coach_price_applications_rejection_reason_check,
    DROP CONSTRAINT coach_price_applications_rejected_at_check,
    DROP CONSTRAINT coach_price_applications_check,
    DROP CONSTRAINT coach_price_applications_status_check;

UPDATE coach_price_applications
SET status = 'withdrawn', withdrawn_at = rejected_at, updated_at = now()
WHERE status = 'rejected';

ALTER TABLE coach_price_applications
    ADD CONSTRAINT coach_price_applications_status_check
        CHECK (status IN ('pending', 'approved', 'applied', 'withdrawn', 'superseded')),
    ADD CONSTRAINT coach_price_applications_check
        CHECK ((status IN ('pending', 'withdrawn')) = (approved_at IS NULL)),
    DROP COLUMN rejection_reason,
    DROP COLUMN rejected_by,
    DROP COLUMN rejected_at;
