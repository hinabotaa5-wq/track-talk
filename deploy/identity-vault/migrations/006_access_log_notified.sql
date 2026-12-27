ALTER TABLE identity_vault.access_log ADD COLUMN notified_at timestamptz;
UPDATE identity_vault.access_log SET notified_at = created_at;
