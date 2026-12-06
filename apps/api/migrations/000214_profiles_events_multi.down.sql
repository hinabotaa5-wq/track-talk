-- 旧列には先頭の種目だけを戻す。2件目以降は失われる。
UPDATE profiles SET event = events[1] WHERE events IS NOT NULL AND cardinality(events) >= 1;

ALTER TABLE profiles
    DROP CONSTRAINT profiles_events_check,
    DROP COLUMN events;
