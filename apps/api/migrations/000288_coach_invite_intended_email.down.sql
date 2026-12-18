ALTER TABLE coach_invite_codes
    ALTER COLUMN expires_at SET DEFAULT now() + interval '180 days',
    DROP COLUMN intended_email;
