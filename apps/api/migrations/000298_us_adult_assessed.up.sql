-- 米国登録・居住変更で成人判定済みの人は、初期設定で生まれた年を聞かない。
-- 生年月日の実値は持たず、判定済みかどうかだけをプロフィールに写す。
ALTER TABLE profiles ADD COLUMN us_adult_assessed boolean NOT NULL DEFAULT false;

UPDATE profiles p
SET us_adult_assessed = true
FROM profile_residences r
WHERE r.user_id = p.id
  AND r.country = 'US'
  AND NOT r.reassessment_pending
  AND EXISTS (
    SELECT 1 FROM age_assessments a
    WHERE a.user_id = p.id
      AND a.declared_country = 'US'
      AND COALESCE(a.declared_state, '') = COALESCE(r.state, '')
      AND a.result = 'adult'
  );
