-- M-13: look up promotional-email suppression by user_id as well as by
-- recipient hash, so an email-address change does not drop the opt-out.
CREATE INDEX IF NOT EXISTS promotional_email_suppressions_user_idx
    ON promotional_email_suppressions (user_id)
    WHERE user_id IS NOT NULL;
