-- 特集ページの証拠リンク・証拠画像と、コーチが選ぶ写真（本体 #1413）。
-- proof_url／proof_image_public_id は運営だけが設定する（POST /v1/admin/coaching/coaches/{id}/proof）。
-- コーチ本人のプロフィール更新・応募の経路からは変えられない。
-- profile_photo_public_ids はコーチ本人が PUT /v1/coach/me/photos で全置換する。配列順＝表示順、最大4枚。
ALTER TABLE coach_profiles
    ADD COLUMN proof_url text,
    ADD COLUMN proof_image_public_id text,
    ADD COLUMN profile_photo_public_ids text[] NOT NULL DEFAULT '{}'
        CONSTRAINT coach_profiles_profile_photo_public_ids_max CHECK (cardinality(profile_photo_public_ids) <= 4);

-- 回収済み（cloudinary_retirements）のファイルを付け直せないようにする（000100 の guard_retired_media と同じ守り）。
CREATE TRIGGER guard_retired_proof_media BEFORE INSERT OR UPDATE OF proof_image_public_id ON coach_profiles
    FOR EACH ROW EXECUTE FUNCTION guard_retired_cloudinary_media('proof_image_public_id');

-- 配列の列は、新しく加わった ID ごとに同じロックと確認をする。
CREATE FUNCTION guard_retired_cloudinary_media_array() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    media_id text;
    old_ids text[] := '{}';
BEGIN
    IF TG_OP = 'UPDATE' THEN
        old_ids := COALESCE(ARRAY(SELECT jsonb_array_elements_text(to_jsonb(OLD)->TG_ARGV[0])), '{}');
    END IF;
    FOR media_id IN SELECT jsonb_array_elements_text(COALESCE(to_jsonb(NEW)->TG_ARGV[0], '[]'::jsonb)) LOOP
        IF media_id IS NULL OR media_id = '' OR media_id = ANY(old_ids) THEN CONTINUE; END IF;
        PERFORM pg_advisory_xact_lock(hashtextextended('media-retire:' || media_id, 0));
        IF EXISTS (SELECT 1 FROM cloudinary_retirements WHERE public_id = media_id) THEN
            RAISE EXCEPTION 'media has been retired' USING ERRCODE = '23514', CONSTRAINT = 'cloudinary_media_retired';
        END IF;
    END LOOP;
    RETURN NEW;
END;
$$;

CREATE TRIGGER guard_retired_profile_photos BEFORE INSERT OR UPDATE OF profile_photo_public_ids ON coach_profiles
    FOR EACH ROW EXECUTE FUNCTION guard_retired_cloudinary_media_array('profile_photo_public_ids');
