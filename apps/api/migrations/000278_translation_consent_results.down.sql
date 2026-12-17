ALTER TABLE consent_logs DROP CONSTRAINT consent_logs_judgment_result_check;
ALTER TABLE consent_logs ADD CONSTRAINT consent_logs_judgment_result_check
    CHECK (judgment_result IN ('consented', 'adult', 'underage')) NOT VALID;
