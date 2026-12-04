-- 000211 を戻す。
ALTER TABLE coach_invite_codes DROP COLUMN IF EXISTS best_record_display;
ALTER TABLE coach_profiles DROP COLUMN IF EXISTS best_record_display;
