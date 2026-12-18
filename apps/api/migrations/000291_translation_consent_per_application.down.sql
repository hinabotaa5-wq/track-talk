-- 移行で写した申込単位の記録と、追加したインデックスだけを消す。元の全体同意記録は消さない。
DELETE FROM consent_logs
WHERE kind = 'translation' AND declared_value @> '{"migrated_from_global": true}'::jsonb;
DROP INDEX IF EXISTS consent_logs_translation_ref_idx;
