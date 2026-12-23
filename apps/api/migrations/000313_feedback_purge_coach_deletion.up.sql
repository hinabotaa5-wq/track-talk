-- コーチが退会したら、そのコーチ宛ての感想の本文を消す（実行プロンプト C、Issue 起票なし）。
-- 感想は担当コーチにだけ届く非公開のフィードバックで、読めるのは宛先のコーチ本人だけ
-- （ListVisibleCoachFeedbacks）。コーチの退会では review_requests が残る（coach_id は SET NULL）ため、
-- 依頼の CASCADE で消える感想は選手の退会分だけで、退会したコーチ宛ての本文は読む人も期限もないまま残っていた。
--
-- 行は消さず、本文だけを NULL にする。残すのは id・request_id・coach_id・anonymous・各時刻だけ。
-- 行があること（request_id の UNIQUE）が、選手側の「感想を送りました」表示（ReviewFeedbackSubmitted）と
-- 1添削1件の制限を支えているため、行ごと消すと選手の画面に送信フォームが出直してしまう。
-- 行そのものは従来どおり、依頼が消えるとき（選手の退会など）に CASCADE で消える。

-- 1. 本文を NULL にできるようにする。長さの制約（review_feedbacks_body_check、1〜500文字）は触らない。
-- CHECK は式が NULL なら通るので、NULL の本文はそのまま許され、本文がある行には今までどおり効く。
ALTER TABLE review_feedbacks ALTER COLUMN body DROP NOT NULL;

-- 2. 退会の実行ロールが本文を消せるようにする（ロールが無い環境では何もしない）。
DO $$
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT UPDATE ON TABLE public.review_feedbacks TO track_talk_api;
    END IF;
END
$$;

-- 3. 既存の残存分を消す。宛先のコーチの profiles 行がもう無い（＝退会済み）感想の本文だけを NULL にする。
-- coach_id は送信時に返却したコーチの profiles.id を写したもので、profiles 行が消えるのは退会（purgeAccount）だけ。
UPDATE review_feedbacks f
SET body = NULL
WHERE f.body IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM profiles p WHERE p.id = f.coach_id);

COMMENT ON COLUMN review_feedbacks.coach_id IS
    '返却時の担当コーチ。感想は依頼の削除に従い、コーチの退会ではこの控えを消さない（本文 body は退会時に NULL にする）。';
COMMENT ON COLUMN review_feedbacks.body IS
    '感想の本文。宛先のコーチが退会したら NULL にする（読む人がいなくなるため）。行は依頼の削除まで残す。';
