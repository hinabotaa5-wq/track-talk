-- 旧 API の INSERT ... RETURNING は切り替え中も成功させる。
-- 返却後まで写しを残さず、マスキング・依頼削除のタイミングに依存しない。
CREATE FUNCTION discard_health_review_item() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM health_review_items WHERE id = NEW.id;
    RETURN NULL;
END;
$$;

CREATE TRIGGER discard_health_review_item
AFTER INSERT ON health_review_items
FOR EACH ROW EXECUTE FUNCTION discard_health_review_item();

-- トリガー作成で書き込みを止めてから、孤児・判断済みを含めて消す。
DELETE FROM health_review_items;
