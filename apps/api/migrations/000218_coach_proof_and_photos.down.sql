DROP TRIGGER IF EXISTS guard_retired_profile_photos ON coach_profiles;
DROP FUNCTION IF EXISTS guard_retired_cloudinary_media_array();
DROP TRIGGER IF EXISTS guard_retired_proof_media ON coach_profiles;
ALTER TABLE coach_profiles
    DROP COLUMN profile_photo_public_ids,
    DROP COLUMN proof_image_public_id,
    DROP COLUMN proof_url;
