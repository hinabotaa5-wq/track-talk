-- プレミアムの種目複数選択（本体 #1882）。申込で選んだ全種目を events に持ち、
-- 既存の event 列には先頭種目を残して候補判定・期限計算・旧表示との互換を保つ。
-- 既存行は単一種目として ARRAY[event] で埋める。ただし event 列には過去の他種目もあり得るため、
-- 現在受け付ける100m/200m/400mだけを埋め、それ以外は空配列のまま表示側で [event] に正規化する。
ALTER TABLE review_requests
    ADD COLUMN events text[] NOT NULL DEFAULT '{}';

UPDATE review_requests SET events = ARRAY[event]
WHERE cardinality(events) = 0 AND event IN ('100m', '200m', '400m');

ALTER TABLE review_requests
    ADD CONSTRAINT review_requests_events_check
    -- 空配列は旧経路（event列のみ）の互換として許し、表示側で [event] に正規化する。
    -- 制約の追加と検証は分ける決まりに従い、検証は 000266 で行う。
    CHECK (cardinality(events) <= 3 AND events <@ ARRAY['100m', '200m', '400m']) NOT VALID;

-- テーマ名はテンプレ名の固定表示になり、同じテーマのグループを複数作れる（本体 #1876）。
-- 返却の引用単位は group_position で特定するため、テーマ名の一意制約を外す。
DROP INDEX IF EXISTS review_request_video_groups_title_key;
