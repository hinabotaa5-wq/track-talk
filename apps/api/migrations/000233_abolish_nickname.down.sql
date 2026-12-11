-- 000233 を戻す。注意：削除されたニックネームの値は戻らない（列は空で再追加される）。
-- nickname_public の公開設定も戻らず、全員 false になる。

ALTER TABLE public.coach_profile_translations
    RENAME COLUMN name_en TO nickname_en;

ALTER TABLE public.profiles
    ADD COLUMN nickname varchar(10),
    ADD COLUMN nickname_public boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT profiles_nickname_length_check
    CHECK (
        nickname IS NULL
        OR char_length(btrim(nickname)) BETWEEN 1 AND 10
    );

-- T3 トリガーと関数を 000206 の定義どおり再作成する。
CREATE FUNCTION public.expire_coach_wise_identity_on_nickname() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog AS $$
BEGIN
    UPDATE public.coach_profiles
    SET wise_identity_verified_at = NULL
    WHERE profile_id = NEW.id
      AND COALESCE(name, '') = ''
      AND wise_identity_verified_at IS NOT NULL;
    RETURN NULL;
END;
$$;

CREATE TRIGGER expire_coach_wise_identity
AFTER UPDATE OF nickname ON public.profiles
FOR EACH ROW
WHEN (OLD.nickname IS DISTINCT FROM NEW.nickname)
EXECUTE FUNCTION public.expire_coach_wise_identity_on_nickname();

REVOKE EXECUTE ON FUNCTION public.expire_coach_wise_identity_on_nickname() FROM PUBLIC;
