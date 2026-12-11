-- 選手ニックネームを完全廃止する（本体 #1577、運営者決定 2026-12-11）。
-- コーチの公開名は coach_profiles.name が実体であり、名前が空のコーチの表示は
-- 「コーチ」に統一する（審査一覧だけ空のまま）。選手側の表示名は持たない。

-- 1. 名前が空のコーチの公表名が profiles.nickname に倒れる前提が消えるため、
--    nickname 変更で Wise 本人確認の印を失効させる T3 トリガーと関数を落とす。
--    coach_profiles.name / status に紐づく T1・T2（expire_wise_identity）は残す。
DROP TRIGGER IF EXISTS expire_coach_wise_identity ON public.profiles;
DROP FUNCTION IF EXISTS public.expire_coach_wise_identity_on_nickname();

-- 2. 選手ニックネームの列を落とす。既存の値はここで消える（意図した削除）。
--    運営用固定プロフィール行そのものは残る。
ALTER TABLE public.profiles
    DROP CONSTRAINT IF EXISTS profiles_nickname_length_check,
    DROP COLUMN nickname,
    DROP COLUMN nickname_public;

-- 3. コーチ名の英訳列を実態に合わせて改名する。リネームなので既存の訳は保持される。
ALTER TABLE public.coach_profile_translations
    RENAME COLUMN nickname_en TO name_en;
