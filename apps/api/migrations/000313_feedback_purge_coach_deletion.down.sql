-- 000313 を戻す：本文の NOT NULL を元に戻す（長さの制約は up で触っていない）。
-- 消した本文は戻らない（戻すべきでもない）。本文が NULL の行は NOT NULL に戻せないので、
-- 退会済みコーチ宛ての行ごと消す（読む人のいない行で、選手側の「送信済み」表示だけが変わる）。
-- 権限は他の経路（tick の通知済み印）でも使う可能性があるため外さない。
DELETE FROM review_feedbacks WHERE body IS NULL;
ALTER TABLE review_feedbacks ALTER COLUMN body SET NOT NULL;
COMMENT ON COLUMN review_feedbacks.body IS NULL;
COMMENT ON COLUMN review_feedbacks.coach_id IS
    '返却時の担当コーチ。感想は依頼の削除に従い、コーチの退会ではこの控えを消さない。';
