-- up で足したトリガーだけを落とす。関数 guard_retired_cloudinary_media() と cloudinary_retirements は 000100 の所有物なので残す。
DROP TRIGGER guard_retired_media ON review_request_videos;
