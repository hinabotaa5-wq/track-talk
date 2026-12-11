-- 000152 の巻き戻し。残っている rate_limited は transient に倒してから制約を戻す。
-- 000157 の up で competition_import_attempts 自体が削除され、その down は表を
-- 戻さないため、全件 down ではこの時点で表が無いことがある。その場合は何もしない。
DO $$
BEGIN
    IF to_regclass('competition_import_attempts') IS NOT NULL THEN
        UPDATE competition_import_attempts SET outcome = 'transient' WHERE outcome = 'rate_limited';
        ALTER TABLE competition_import_attempts DROP CONSTRAINT IF EXISTS competition_import_attempts_outcome_chk;
        ALTER TABLE competition_import_attempts ADD CONSTRAINT competition_import_attempts_outcome_chk
            CHECK (outcome IN ('success', 'partial', 'transient', 'permanent', 'skipped'));
    END IF;
END $$;
