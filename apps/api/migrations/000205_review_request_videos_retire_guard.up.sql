-- プレミアムの動画を持つ review_request_videos は 000195 で後から作られた表で、そのとき退役ガード
-- （000100 の guard_retired_cloudinary_media()。000197 で coach_offer_application_videos にも付けた）を付け漏れていた。
-- 未使用資産回収（storedMediaInUse）が使用判定に見る11表のうち、この表だけにガードが無いため、
-- 回収の「未使用」判定・退役確定と、プレミアム申込（Tx 外の発行記録確認の後、coaching-video: ロックの下で挿入。
-- media-retire: ロックとは別名なので回収と直列化しない）が同時に走ると、退役済みの動画が依頼に紐づく窓が残る
-- （防御監査 API-4031-04、D-2233-08 の後継残件。#1159）。
-- 既存の関数をそのまま付けるだけで、関数・cloudinary_retirements・他の表のトリガーには触れない。
-- 発火時は 23514／制約名 cloudinary_media_retired になり、API は既存の MapDBError で 422 を返す。
CREATE TRIGGER guard_retired_media BEFORE INSERT OR UPDATE OF video_public_id ON review_request_videos
    FOR EACH ROW EXECUTE FUNCTION guard_retired_cloudinary_media('video_public_id');
