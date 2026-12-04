-- 000212 を戻す。制約は列と一緒に落ちる。
ALTER TABLE coach_profiles DROP COLUMN IF EXISTS featured_order;
ALTER TABLE coach_profiles DROP COLUMN IF EXISTS is_featured;
