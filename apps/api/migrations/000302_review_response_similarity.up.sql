-- #2185：同じコーチの過去の回答とよく似た回答を、運営者が確認できるよう記録する。
-- 記録だけで、返却・確定・報酬・表示は変えない（判定は運営者）。本文は持たず、依頼の ID と似ている度合いだけを持つ。
-- 依頼が消えたら記録も消える。比べた相手の依頼が消えたら相手の欄だけ空にする。
CREATE TABLE review_response_similarities (
    request_id uuid PRIMARY KEY REFERENCES review_requests (id) ON DELETE CASCADE,
    coach_id uuid REFERENCES profiles (id) ON DELETE SET NULL,
    similar_request_id uuid REFERENCES review_requests (id) ON DELETE SET NULL,
    score real NOT NULL CHECK (score >= 0 AND score <= 1),
    compared integer NOT NULL CHECK (compared >= 1),
    detected_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX review_response_similarities_detected ON review_response_similarities (detected_at DESC);
ALTER TABLE review_response_similarities ENABLE ROW LEVEL SECURITY;
DO $$
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT SELECT, INSERT ON TABLE public.review_response_similarities TO track_talk_api;
    END IF;
END
$$;
