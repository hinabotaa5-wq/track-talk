-- 翻訳同意を申込みごとの記録にする（本体 #2023）。
-- 記録は consent_logs の kind=translation、judgment_result=consented に、
-- declared_value = {"ref_type": "review|contract|consultation", "ref_id": "...", "coach_id": "..."} で残す。
-- 翻訳の生成・表示は、この申込単位の記録があるかで判定し、全体同意の最新行はもう見ない。

-- 申込単位の記録を ref_type:ref_id で引くための部分式インデックス。
CREATE INDEX consent_logs_translation_ref_idx ON consent_logs
    (user_id, ((declared_value ->> 'ref_type') || ':' || (declared_value ->> 'ref_id')))
    WHERE kind = 'translation';

-- 既存データの移行：全体同意（declared_value に ref_id の無い kind=translation 行）の最新行が
-- consented の利用者について、既存の申込みごとに記録を写す。版・言語・同意日時は元の行のまま。
-- withdrawn / declined / 記録なしの利用者には写さない（撤回済みの人を黙って翻訳再開にしない）。
WITH latest AS (
    SELECT DISTINCT ON (user_id) user_id, version, language, judgment_result, consented_at
    FROM consent_logs
    WHERE kind = 'translation' AND (declared_value IS NULL OR NOT (declared_value ? 'ref_id'))
    ORDER BY user_id, consented_at DESC, id DESC
), granted AS (
    SELECT * FROM latest WHERE judgment_result = 'consented'
), refs AS (
    SELECT rr.requester_id AS user_id, 'review' AS ref_type, rr.id AS ref_id,
           coalesce(rr.coach_id, rr.requested_coach_id) AS coach_id
    FROM review_requests rr
    UNION ALL
    SELECT c.requester_id, 'consultation', c.id, c.coach_id
    FROM coaching_consultations c
    WHERE c.requester_id IS NOT NULL
    UNION ALL
    SELECT ct.requester_id, 'contract', ct.id, ct.coach_id
    FROM coaching_contracts ct
)
INSERT INTO consent_logs (user_id, kind, version, language, declared_value, judgment_result, consented_at)
SELECT g.user_id, 'translation', g.version, g.language,
       jsonb_strip_nulls(jsonb_build_object(
           'ref_type', r.ref_type, 'ref_id', r.ref_id::text, 'coach_id', r.coach_id::text,
           'migrated_from_global', true)),
       'consented', g.consented_at
FROM granted g
JOIN refs r ON r.user_id = g.user_id;
