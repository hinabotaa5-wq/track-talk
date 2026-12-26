-- 削除した本文は復元しない。
DROP TRIGGER discard_health_review_item ON health_review_items;
DROP FUNCTION discard_health_review_item();
