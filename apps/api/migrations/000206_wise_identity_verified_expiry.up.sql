-- Wise 本人確認の印（coach_profiles.wise_identity_verified_at、000203／#1155）を、
-- 確認の根拠が崩れたときに失効させる（#1161、防御監査 API-4031-15）。
-- 印は「送金画面の Wise 登録名がコーチの公表名と一致することを運営が目視確認した」記録だが、
-- 確認後に公表名が変わっても、再応募で別の登録期間に入っても残り続け、
-- 買い手側に「Wise による本人確認が完了しています」と出続けていた。
--
-- 失効させるのは次の3つだけ（運営者確定 2026-12-04）。全ての再提出で消す形は採らない
-- （審査中に運営が付けた印まで消え、名前以外の変更でも確認をやり直すことになるため）。
--   T1 実効の公表名（coach_profiles.name）が変わったとき（UpdateCoachProfile・SubmitCoachApplication のどちらでも、
--      COALESCE 適用後の値が変わった場合だけ。空欄で既存名が保持される場合は消さない）
--   T2 rejected／withdrawn から pending へ戻る再応募のとき（名前が同じでも消す。登録期間が切り替わるため）
--   T3 coach_profiles.name が空のコーチが profiles.nickname を変えたとき（公表名が nickname に倒れるため）
-- 名前以外のプロフィール項目、承認・停止・再開・やめる・登録終了、nickname_public・locale の変更、
-- Stripe 側の変化では消さない。Wise の送金先そのものの変更はシステム内に経路が無く、ここでは扱わない。
--
-- 書き手が API の2クエリと汎用の UpdateProfile に分かれているため、アプリ側ではなく DB トリガーで守る
-- （000100 guard_retired_media・000145 identity_coach_change と同じ考え方）。直接の SQL 更新でも失効する。

-- T1・T2：coach_profiles 自身の更新で、書き込まれる行（NEW）の印を消す。INSERT … ON CONFLICT DO UPDATE でも発火する。
CREATE FUNCTION public.expire_coach_wise_identity() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog AS $$
BEGIN
    IF NEW.wise_identity_verified_at IS NOT NULL
       AND (OLD.name IS DISTINCT FROM NEW.name
            OR (OLD.status IN ('rejected', 'withdrawn') AND NEW.status = 'pending')) THEN
        NEW.wise_identity_verified_at := NULL;
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER expire_wise_identity
BEFORE UPDATE OF name, status ON public.coach_profiles
FOR EACH ROW EXECUTE FUNCTION public.expire_coach_wise_identity();

-- T3：nickname の変更で、名前が空（表示名が nickname に倒れる）コーチの印だけを消す。updated_at は変えない。
-- 書き手（PATCH /me）の実行ロールに coach_profiles の更新権限があるかに依らず失効させるため、所有者権限で動かす。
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

REVOKE EXECUTE ON FUNCTION public.expire_coach_wise_identity(), public.expire_coach_wise_identity_on_nickname() FROM PUBLIC;
