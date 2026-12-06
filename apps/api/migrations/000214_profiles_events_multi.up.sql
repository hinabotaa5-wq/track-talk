ALTER TABLE profiles ADD COLUMN events text[];

UPDATE profiles SET events = ARRAY[event] WHERE event IS NOT NULL;

ALTER TABLE profiles
    ADD CONSTRAINT profiles_events_check CHECK (
        events IS NULL OR (
            cardinality(events) BETWEEN 1 AND 23
            AND events <@ ARRAY[
                '100m', '200m', '400m', '800m', '1500m', '5000m', '10000m', '110mh',
                '100mh', '400mh', '3000msc', 'high-jump', 'pole-vault', 'long-jump',
                'triple-jump', 'shot-put', 'discus', 'hammer', 'javelin', 'race-walk',
                'relay', 'heptathlon', 'decathlon'
            ]::text[]
        )
    );
