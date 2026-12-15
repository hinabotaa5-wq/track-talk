-- コーチ名のカタカナ読み（本体 #1888）。名前の下に読みを出すために使う。
-- コーチ本人は入力・変更しない。運営が管理画面から一方的に設定する（国コード #932 と同じ形）。
-- 空文字は読みなし。既存の読み（表示側の固定対応表 #1386）と Nigel Green 分を名前の完全一致で移す。
ALTER TABLE coach_profiles
    ADD COLUMN name_kana text NOT NULL DEFAULT '';

ALTER TABLE coach_profiles
    -- 制約の追加と検証は分ける決まりに従い、検証は 000268 で行う。
    ADD CONSTRAINT coach_profiles_name_kana_format CHECK (
        char_length(name_kana) <= 50
        AND name_kana ~ '^[ァ-ヶー・ 　]*$'
    ) NOT VALID;

UPDATE coach_profiles SET name_kana = 'マツオ ユウキ' WHERE name = '松尾祐輝';
UPDATE coach_profiles SET name_kana = 'グレン・スミス' WHERE name = 'Glenn Smith';
UPDATE coach_profiles SET name_kana = 'クレイボン・ギレスピー' WHERE name = 'Cravon Gillespie';
UPDATE coach_profiles SET name_kana = 'エリオット・ジョーンズ' WHERE name = 'Elliot Jones';
UPDATE coach_profiles SET name_kana = 'ナイジェル・グリーン' WHERE name = 'Nigel Green';
