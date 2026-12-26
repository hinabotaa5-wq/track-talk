-- #2562 S-5: 最終対応から2年後に匿名化。旧通知・監査記録の請求IDからも切り離す。
ALTER TABLE privacy_rights_requests
    ALTER COLUMN user_id DROP NOT NULL,
    ADD COLUMN anonymized_at timestamptz,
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

-- 旧版は異議の再却下時に appeal_decided_at を入れないため、最新の denied_at も見る。
-- 親をロックしてから伝播記録を処理し、異議受付や子行追加との競合を直列化する。
CREATE FUNCTION anonymize_privacy_requests(as_of timestamptz) RETURNS bigint
LANGUAGE plpgsql SET timezone = 'UTC' AS $$
DECLARE
    request uuid;
    affected bigint := 0;
BEGIN
    FOR request IN
        SELECT id FROM privacy_rights_requests
        WHERE anonymized_at IS NULL
          AND ((status = 'completed' AND completed_at IS NOT NULL)
            OR (status = 'denied' AND denied_at IS NOT NULL))
          AND greatest(completed_at, denied_at, appeal_decided_at) + interval '2 years' <= as_of
          AND (appeal_received_at IS NULL OR
               greatest(completed_at, denied_at, appeal_decided_at) >= appeal_received_at)
        ORDER BY id FOR UPDATE
    LOOP
        -- 保持の有無・期限は維持。税務証拠や取引記録自体は操作しない。
        UPDATE privacy_propagation_records
        SET vendor_name = '', executor = '', method = '',
            legal_hold_reason = CASE WHEN legal_hold_reason <> '' THEN 'redacted' ELSE '' END,
            completed_at = date_trunc('month', completed_at),
            created_at = date_trunc('month', created_at)
        WHERE request_id = request;

        UPDATE privacy_rights_requests
        SET id = gen_random_uuid(), user_id = NULL, detail = '', denial_note = '',
            received_at = date_trunc('month', received_at),
            created_at = date_trunc('month', created_at),
            denied_at = date_trunc('month', denied_at),
            completed_at = date_trunc('month', completed_at),
            appeal_received_at = date_trunc('month', appeal_received_at),
            appeal_decided_at = date_trunc('month', appeal_decided_at),
            reminded_deadline = NULL, overdue_notified_deadline = NULL,
            updated_at = as_of, anonymized_at = as_of
        WHERE id = request;
        affected := affected + 1;
    END LOOP;
    RETURN affected;
END
$$;

REVOKE EXECUTE ON FUNCTION anonymize_privacy_requests(timestamptz) FROM PUBLIC;
DO $$
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT EXECUTE ON FUNCTION anonymize_privacy_requests(timestamptz) TO track_talk_api;
        GRANT UPDATE (vendor_name, executor, method, legal_hold_reason, completed_at, created_at)
            ON privacy_propagation_records TO track_talk_api;
    END IF;
END $$;

SELECT anonymize_privacy_requests(now());
