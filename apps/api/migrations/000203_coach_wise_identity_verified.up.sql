-- コーチの Wise 口座の登録名を運営が確認した時刻（本体 #1155）。
-- 海外コーチの Wise 口座登録が完了し、送金画面の登録名がコーチの公表名と一致することを運営が目視で確認したときに、
-- 運営専用のエンドポイントで記録する。NULL は未確認。買い手側の「本人確認済み」表示だけに使い、公開ゲートには使わない。
ALTER TABLE coach_profiles
    ADD COLUMN wise_identity_verified_at timestamptz;
