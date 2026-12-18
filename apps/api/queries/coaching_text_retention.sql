-- name: TextRetentionTransitionStartedAt :one
SELECT started_at FROM coaching_text_retention_transition;

-- name: RecordCoachingTextRetentionConsent :exec
WITH eligible AS (
    SELECT now() AS accepted_at
    FROM coaching_text_retention_transition WHERE now() <= started_at + interval '30 days'
), contract_consent AS (
    UPDATE coaching_contracts ct SET
        text_retention_athlete_consent_at = CASE WHEN ct.requester_id = sqlc.arg(user_id) THEN COALESCE(ct.text_retention_athlete_consent_at, e.accepted_at) ELSE ct.text_retention_athlete_consent_at END,
        text_retention_coach_consent_at = CASE WHEN ct.coach_id = sqlc.arg(user_id) THEN COALESCE(ct.text_retention_coach_consent_at, e.accepted_at) ELSE ct.text_retention_coach_consent_at END,
        text_retention_policy = CASE WHEN
            (ct.requester_id = sqlc.arg(user_id) AND ct.text_retention_coach_consent_at IS NOT NULL)
            OR (ct.coach_id = sqlc.arg(user_id) AND ct.text_retention_athlete_consent_at IS NOT NULL)
            THEN 'until_withdrawal' ELSE ct.text_retention_policy END
    FROM eligible e
    WHERE ct.text_retention_policy='legacy1y' AND ct.messages_purged_at IS NULL
        AND (ct.requester_id = sqlc.arg(user_id) OR ct.coach_id = sqlc.arg(user_id))
), consultation_consent AS (
    UPDATE coaching_consultations c SET
        text_retention_athlete_consent_at = CASE WHEN c.requester_id = sqlc.arg(user_id) THEN COALESCE(c.text_retention_athlete_consent_at, e.accepted_at) ELSE c.text_retention_athlete_consent_at END,
        text_retention_coach_consent_at = CASE WHEN c.coach_id = sqlc.arg(user_id) THEN COALESCE(c.text_retention_coach_consent_at, e.accepted_at) ELSE c.text_retention_coach_consent_at END,
        text_retention_policy = CASE WHEN
            (c.requester_id = sqlc.arg(user_id) AND c.text_retention_coach_consent_at IS NOT NULL)
            OR (c.coach_id = sqlc.arg(user_id) AND c.text_retention_athlete_consent_at IS NOT NULL)
            THEN 'until_withdrawal' ELSE c.text_retention_policy END
    FROM eligible e
    WHERE c.text_retention_policy='legacy1y' AND c.purged_at IS NULL
        AND (c.requester_id = sqlc.arg(user_id) OR c.coach_id = sqlc.arg(user_id))
)
UPDATE coaching_contract_text_history h SET
    text_retention_athlete_consent_at = COALESCE(h.text_retention_athlete_consent_at, e.accepted_at),
    text_retention_policy = CASE WHEN h.text_retention_coach_consent_at IS NOT NULL THEN 'until_withdrawal' ELSE h.text_retention_policy END
FROM eligible e
WHERE h.requester_id = sqlc.arg(user_id) AND h.text_retention_policy='legacy1y';

-- name: ArchiveWithdrawnCoachContractText :exec
WITH contracts AS MATERIALIZED (
    SELECT contract.* FROM coaching_contracts contract
    WHERE contract.coach_id=sqlc.arg(coach_id)::uuid AND contract.status IN ('ended','refunded') AND contract.ends_at IS NOT NULL
    FOR UPDATE OF contract
)
INSERT INTO coaching_contract_text_history (
    id, requester_id, plan_title, ends_at, text_retention_policy, text_legacy_delete_at,
    text_retention_athlete_consent_at, text_retention_coach_consent_at, messages
)
SELECT ct.id, ct.requester_id, ct.plan_title, ct.ends_at, ct.text_retention_policy, ct.text_legacy_delete_at,
    ct.text_retention_athlete_consent_at, ct.text_retention_coach_consent_at,
    COALESCE((
        SELECT jsonb_agg(jsonb_build_object(
            'id',m.id,'sender_role',m.sender_role,'mine',m.sender_id=ct.requester_id,
            'body',m.body,'menu',m.menu,'created_at',m.created_at
        ) ORDER BY m.created_at,m.id)
        FROM coaching_messages m
        WHERE m.contract_id=ct.id AND (m.body<>'' OR m.menu IS NOT NULL)
    ), '[]'::jsonb)
FROM contracts ct
WHERE ct.requester_id<>ct.coach_id
    AND (
        EXISTS (SELECT 1 FROM coaching_messages m WHERE m.contract_id=ct.id AND (m.body<>'' OR m.menu IS NOT NULL))
        OR EXISTS (SELECT 1 FROM coaching_consultations c WHERE c.contract_id=ct.id AND c.purged_at IS NULL AND c.hidden_at IS NULL AND c.respond_by IS NOT NULL)
    )
ON CONFLICT (id) DO NOTHING;

-- name: ListArchivedContractTextHistory :many
SELECT h.id, h.plan_title, h.ends_at FROM coaching_contract_text_history h
CROSS JOIN coaching_text_retention_transition t
WHERE h.requester_id=$1
    AND ((h.text_retention_policy='until_withdrawal' OR h.ends_at >= t.started_at - interval '30 days') AND h.messages <> '[]'::jsonb
        OR EXISTS (
            SELECT 1 FROM coaching_consultations c
            WHERE c.contract_id=h.id AND c.requester_id=h.requester_id AND c.purged_at IS NULL
                AND c.hidden_at IS NULL AND c.respond_by IS NOT NULL
                AND (c.text_retention_policy='until_withdrawal' OR h.ends_at >= t.started_at - interval '30 days')
        ))
ORDER BY h.ends_at DESC, h.id;

-- name: GetArchivedContractTextHistory :one
SELECT h.* FROM coaching_contract_text_history h WHERE h.id=$1 AND h.requester_id=$2;

-- name: PurgeArchivedLegacyContractText :exec
UPDATE coaching_contract_text_history h SET messages='[]'::jsonb
FROM coaching_text_retention_transition t
WHERE h.text_retention_policy='legacy1y' AND h.text_legacy_delete_at <= now()
    AND now() > t.started_at + interval '30 days' AND h.messages <> '[]'::jsonb;

-- name: NeedsTextRetentionReconsent :one
SELECT EXISTS (
    SELECT 1 FROM profiles p CROSS JOIN coaching_text_retention_transition t
    WHERE p.id=$1 AND p.created_at < t.started_at
)::boolean;

-- name: HasCoachingTextRetentionConsentTarget :one
SELECT (
    EXISTS (SELECT 1 FROM coaching_contracts ct
        WHERE ct.messages_purged_at IS NULL AND (ct.requester_id=$1 OR ct.coach_id=$1))
    OR EXISTS (SELECT 1 FROM coaching_consultations c
        WHERE c.purged_at IS NULL AND c.respond_by IS NOT NULL AND (c.requester_id=$1 OR c.coach_id=$1))
    OR EXISTS (SELECT 1 FROM coaching_contract_text_history h WHERE h.requester_id=$1)
)::boolean;

-- name: EndWithdrawnAthleteConsultationTextRetention :exec
-- 相談の決済・保全記録は残し、選手の退会で恒久保持を終える。
-- 文章は「終了から1年」を待たず、日次の削除（ListConsultationsToPurge）の保護条件（未解決の通報・保全・
-- 進行中の兄弟相談・動画の保存期間）が外れた時点で消す（穴調査 6-7「選手退会後は双方見られなくなる」に合わせる）。
UPDATE coaching_consultations c SET text_retention_policy='legacy1y',
    text_legacy_delete_at=LEAST(COALESCE(c.text_legacy_delete_at, now()), now())
WHERE c.requester_id=sqlc.arg(user_id)::uuid AND c.text_retention_policy IN ('until_withdrawal','legacy1y');

-- name: AnonymizeWithdrawnReviewCoachName :exec
UPDATE review_requests SET requested_coach_name=''
WHERE requested_coach_id=sqlc.arg(user_id)::uuid AND requested_coach_name<>'';
