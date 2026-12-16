-- 'support_status' の記録が残っている場合は制約の復元で失敗する
-- （記録を消してまで戻さない。000261 の巻き戻しと同じ扱い）。
ALTER TABLE coaching_messages
    DROP CONSTRAINT coaching_messages_system_kind_check;
ALTER TABLE coaching_messages
    ADD CONSTRAINT coaching_messages_system_kind_check
    CHECK (system_kind IN ('absence_declared', 'absence_agreed', 'absence_closed'));

ALTER TABLE competitions
    DROP COLUMN location_en,
    DROP COLUMN name_en;

ALTER TABLE announcements
    DROP COLUMN body_en,
    DROP COLUMN title_en;
