ALTER TABLE privacy_consents DROP CONSTRAINT privacy_consents_kind_check;
ALTER TABLE privacy_consents
  ADD CONSTRAINT privacy_consents_kind_check CHECK (kind IN ('overseas')) NOT VALID;
ALTER TABLE privacy_consents VALIDATE CONSTRAINT privacy_consents_kind_check;
