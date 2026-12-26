-- 元の個人情報は復元できない。旧形式には各行独立の無関係なUUIDを入れる。
DROP FUNCTION anonymize_privacy_requests(timestamptz);
ALTER TABLE privacy_propagation_records
    DROP CONSTRAINT privacy_propagation_records_request_id_fkey,
    ADD FOREIGN KEY (request_id) REFERENCES privacy_rights_requests(id) ON DELETE CASCADE;
ALTER TABLE privacy_rights_requests DROP CONSTRAINT privacy_anonymous;
UPDATE privacy_rights_requests SET user_id = gen_random_uuid() WHERE user_id IS NULL;
ALTER TABLE privacy_rights_requests ALTER COLUMN user_id SET NOT NULL, DROP COLUMN anonymized_at;
