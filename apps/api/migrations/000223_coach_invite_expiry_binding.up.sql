-- 招待コードに有効期限と宛先メモを付ける（本体 #1465、次回監査フェーズ6 N14-2・フェーズ1 S2-05）。
-- expires_at：新規発行は発行から180日（API が入れる。列の既定値も同じにして、API を経ない INSERT でも期限なしにしない）。
--   既存の未使用コードは、この migration の適用時点から180日にする（発行日起点で過去日付にしない）。
--   既存の使用済みコードは、使った時点で期限を問わないので発行日＋180日をそのまま入れる（表示用）。
-- intended_for：誰に渡すかの運営用メモ（自由文・任意）。本人確認には使わず、記録と抑止のためだけに持つ。
ALTER TABLE coach_invite_codes
    ADD COLUMN expires_at timestamptz,
    ADD COLUMN intended_for text NOT NULL DEFAULT '' CHECK (char_length(intended_for) <= 200);

UPDATE coach_invite_codes
SET expires_at = CASE WHEN used_at IS NULL THEN now() + interval '180 days' ELSE created_at + interval '180 days' END;

ALTER TABLE coach_invite_codes
    ALTER COLUMN expires_at SET DEFAULT now() + interval '180 days',
    ALTER COLUMN expires_at SET NOT NULL;
