-- 000157 の up で competition_news_checks 自体が削除され、その down は表を
-- 戻さないため、全件 down ではこの時点で表が無いことがある。その場合は何もしない。
DO $$
BEGIN
    IF to_regclass('competition_news_checks') IS NOT NULL THEN
        ALTER TABLE competition_news_checks DISABLE ROW LEVEL SECURITY;
    END IF;
END $$;
