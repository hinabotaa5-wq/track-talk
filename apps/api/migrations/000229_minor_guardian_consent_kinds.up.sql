-- B2: 16歳未満の利用者のケガ参加・外国提供同意に、保護者宣言の別記録を残す。
ALTER TABLE privacy_consents DROP CONSTRAINT privacy_consents_kind_check;
ALTER TABLE privacy_consents
  ADD CONSTRAINT privacy_consents_kind_check CHECK (
    kind IN ('overseas', 'overseas-guardian', 'injury-health')
  ) NOT VALID;
ALTER TABLE privacy_consents VALIDATE CONSTRAINT privacy_consents_kind_check;
