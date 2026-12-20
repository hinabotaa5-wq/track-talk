-- 本体 #2095：選手が回答の届いた依頼詳細を開いた時刻。依頼一覧で「開封済み」と出すために持つ。
-- 回答が届く前（添削中など）に詳細を開いても入れない。入れるのは詳細取得のときだけ（API 側）。
-- 既存の返却済み依頼は、開いたかどうか分からないので NULL のまま（次に開いたときに入る）。
ALTER TABLE review_requests ADD COLUMN athlete_opened_at timestamptz;
