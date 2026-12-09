-- 000223 を戻す：招待コードの有効期限と宛先メモの列を外す（期限・宛先の値は失われる）。
ALTER TABLE coach_invite_codes
    DROP COLUMN intended_for,
    DROP COLUMN expires_at;
