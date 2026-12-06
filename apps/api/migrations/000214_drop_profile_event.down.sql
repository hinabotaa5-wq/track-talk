-- 削除した種目の値は復元できないため、既存の行は NULL になる。
ALTER TABLE profiles ADD COLUMN event text;
ALTER TABLE profiles ADD CONSTRAINT profiles_event_check CHECK (
    event IS NULL OR event IN (
        '100m', '200m', '400m', '800m', '1500m', '5000m', '10000m', '110mh',
        '100mh', '400mh', '3000msc', 'high-jump', 'pole-vault', 'long-jump',
        'triple-jump', 'shot-put', 'discus', 'hammer', 'javelin', 'race-walk', 'relay',
        'heptathlon', 'decathlon'
    )
);
