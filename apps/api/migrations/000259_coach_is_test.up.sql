-- Issue #1814: テスト用コーチを実送金対象から外すためのフラグ。
-- テスト用コーチと、最終精算で送るべき正規の終了コーチは状態だけでは
-- 判別できないため、運営が明示的に付ける is_test で分ける。
-- 既存行はすべて false（正規扱い）。対象への付与は管理画面/APIで行う。
ALTER TABLE coach_profiles
    ADD COLUMN is_test boolean NOT NULL DEFAULT false;
