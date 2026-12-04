-- コーチの記録ピルの表示モード（本体 #1191、運営者決定 2026-12-04）。
-- 'best_record'（既定）= 従来どおり記録ピルを表示する。'active_coach' = 記録の代わりに「現役コーチ」タグを表示する。
-- 記録の値自体は残し、表示だけを差し替える。既存行はすべて 'best_record' で表示不変。
-- 応募は coach_profiles 行そのもの（状態で区別）なので、列を足す先は coach_profiles と、
-- 招待コードの束ねを保持する coach_invite_codes の2テーブル。
ALTER TABLE coach_profiles
    ADD COLUMN best_record_display text NOT NULL DEFAULT 'best_record'
    CHECK (best_record_display IN ('best_record', 'active_coach'));

ALTER TABLE coach_invite_codes
    ADD COLUMN best_record_display text NOT NULL DEFAULT 'best_record'
    CHECK (best_record_display IN ('best_record', 'active_coach'));
