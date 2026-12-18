-- 招待コードを渡す相手のメールアドレスに紐づける（穴調査 2026-12-17 中・2-6）。
-- intended_email：新規発行では必須（API が入れる）。使うアカウントのログイン用メールと一致したときだけ受け付ける。
--   小文字・前後空白なしで保存する。既存のコードは NULL（宛先なし）のまま、従来どおり期限まで使える。
-- 新規発行の有効期限は発行から30日（API が入れる。列の既定値も同じにする）。既存コードの期限は変えない。
ALTER TABLE coach_invite_codes
    ADD COLUMN intended_email text
        CHECK (intended_email IS NULL OR (intended_email = lower(btrim(intended_email)) AND char_length(intended_email) BETWEEN 3 AND 254)),
    ALTER COLUMN expires_at SET DEFAULT now() + interval '30 days';
