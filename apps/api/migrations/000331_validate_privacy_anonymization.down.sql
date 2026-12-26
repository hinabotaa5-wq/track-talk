-- 000330 適用直後と同じ未検証状態に戻す。
ALTER TABLE privacy_rights_requests
    DROP CONSTRAINT privacy_anonymous,
    ADD CONSTRAINT privacy_anonymous CHECK (
        (user_id IS NULL) = (anonymized_at IS NOT NULL)
        AND (anonymized_at IS NULL OR
             (status IN ('completed', 'denied') AND detail = '' AND denial_note = ''))
    ) NOT VALID;

ALTER TABLE privacy_propagation_records
    DROP CONSTRAINT privacy_propagation_records_request_id_fkey,
    ADD CONSTRAINT privacy_propagation_records_request_id_fkey
        FOREIGN KEY (request_id) REFERENCES privacy_rights_requests(id)
        ON UPDATE CASCADE ON DELETE CASCADE NOT VALID;
