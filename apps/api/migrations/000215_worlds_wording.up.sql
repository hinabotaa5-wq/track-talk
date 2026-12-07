-- 「世界選手権」「世界陸上選手権」の表記を「世界陸上」に揃える（本体 #1388）。
-- 長い方（世界陸上選手権）を先に置き換える。updated_at は変えない（表示順に影響させない）。
-- coach_profile_translations には触らない。原文が変わると source_hash が合わなくなり、
-- 英語表示は原文に倒れたうえで既存の再生成経路の対象になる。

UPDATE coach_profiles
SET achievements = replace(replace(achievements, '世界陸上選手権', '世界陸上'), '世界選手権', '世界陸上'),
    best_record = replace(replace(best_record, '世界陸上選手権', '世界陸上'), '世界選手権', '世界陸上'),
    hitokoto = replace(replace(hitokoto, '世界陸上選手権', '世界陸上'), '世界選手権', '世界陸上')
WHERE achievements LIKE '%世界選手権%' OR achievements LIKE '%世界陸上選手権%'
   OR best_record LIKE '%世界選手権%' OR best_record LIKE '%世界陸上選手権%'
   OR hitokoto LIKE '%世界選手権%' OR hitokoto LIKE '%世界陸上選手権%';

-- 使用済みの招待コードは発行履歴として残す。
UPDATE coach_invite_codes
SET achievements = replace(replace(achievements, '世界陸上選手権', '世界陸上'), '世界選手権', '世界陸上'),
    best_record = replace(replace(best_record, '世界陸上選手権', '世界陸上'), '世界選手権', '世界陸上'),
    hitokoto = replace(replace(hitokoto, '世界陸上選手権', '世界陸上'), '世界選手権', '世界陸上')
WHERE used_at IS NULL
  AND (achievements LIKE '%世界選手権%' OR achievements LIKE '%世界陸上選手権%'
    OR best_record LIKE '%世界選手権%' OR best_record LIKE '%世界陸上選手権%'
    OR hitokoto LIKE '%世界選手権%' OR hitokoto LIKE '%世界陸上選手権%');

-- competitions は対象外（本体 #1388）。description 列は無く、000001 のシード行は 000004 で消えている。
-- name を書き換えると、取り込み（UpsertCompetition の一意キーに name を含む）が元の名前で別行を作るおそれがある。
