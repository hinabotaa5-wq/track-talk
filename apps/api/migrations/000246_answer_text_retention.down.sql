DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='track_talk_api') THEN
        REVOKE UPDATE (requested_coach_name) ON public.review_requests FROM track_talk_api;
    END IF;
END $$;

DROP TABLE coaching_contract_text_history;
DROP TRIGGER consultation_legacy_text_deadline ON coaching_consultations;
DROP FUNCTION set_consultation_legacy_text_deadline();
DROP TRIGGER contract_legacy_text_deadline ON coaching_contracts;
DROP FUNCTION set_contract_legacy_text_deadline();
ALTER TABLE coaching_consultations DROP COLUMN text_retention_coach_consent_at, DROP COLUMN text_retention_athlete_consent_at, DROP COLUMN text_legacy_delete_at, DROP COLUMN text_retention_policy;
ALTER TABLE coaching_contracts DROP COLUMN text_retention_coach_consent_at, DROP COLUMN text_retention_athlete_consent_at, DROP COLUMN text_legacy_delete_at, DROP COLUMN text_retention_policy;
ALTER TABLE review_requests DROP COLUMN text_retention_coach_consent_at, DROP COLUMN text_retention_athlete_consent_at, DROP COLUMN text_legacy_delete_at, DROP COLUMN text_retention_policy;
DROP TABLE coaching_text_retention_transition;
