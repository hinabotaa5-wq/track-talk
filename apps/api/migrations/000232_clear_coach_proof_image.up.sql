-- 公式プロフィール切り抜き画像（証拠画像）の撤去（本体 #1576）。
-- 特集ページ・管理画面から証拠画像の表示と設定を外すのに合わせ、既存の設定値を全件消す。
-- 列自体は休眠として残す（API の proof_image_url 返却も残すが、値が無いため空になる）。
UPDATE coach_profiles SET proof_image_public_id = NULL WHERE proof_image_public_id IS NOT NULL;
