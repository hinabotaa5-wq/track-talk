CREATE TABLE coaching_text_retention_transition (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    started_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO coaching_text_retention_transition DEFAULT VALUES;
ALTER TABLE coaching_text_retention_transition ENABLE ROW LEVEL SECURITY;

ALTER TABLE review_requests
    ADD COLUMN text_retention_policy text NOT NULL DEFAULT 'until_withdrawal' CHECK (text_retention_policy = 'until_withdrawal'),
    ADD COLUMN text_legacy_delete_at timestamptz,
    ADD COLUMN text_retention_athlete_consent_at timestamptz,
    ADD COLUMN text_retention_coach_consent_at timestamptz;
UPDATE review_requests r SET requested_coach_name=''
WHERE r.requested_coach_name <> ''
    AND EXISTS (SELECT 1 FROM deleted_accounts d WHERE d.id=r.requested_coach_id);

ALTER TABLE coaching_contracts
    ADD COLUMN text_retention_policy text NOT NULL DEFAULT 'legacy1y' CHECK (text_retention_policy IN ('legacy1y','until_withdrawal')),
    ADD COLUMN text_legacy_delete_at timestamptz,
    ADD COLUMN text_retention_athlete_consent_at timestamptz,
    ADD COLUMN text_retention_coach_consent_at timestamptz;
ALTER TABLE coaching_consultations
    ADD COLUMN text_retention_policy text NOT NULL DEFAULT 'legacy1y' CHECK (text_retention_policy IN ('legacy1y','until_withdrawal')),
    ADD COLUMN text_legacy_delete_at timestamptz,
    ADD COLUMN text_retention_athlete_consent_at timestamptz,
    ADD COLUMN text_retention_coach_consent_at timestamptz;

CREATE FUNCTION set_contract_legacy_text_deadline() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog AS $$
BEGIN
    NEW.text_legacy_delete_at = NEW.ends_at + interval '1 year';
    RETURN NEW;
END;
$$;
CREATE TRIGGER contract_legacy_text_deadline BEFORE INSERT OR UPDATE OF ends_at
    ON coaching_contracts FOR EACH ROW EXECUTE FUNCTION set_contract_legacy_text_deadline();

CREATE FUNCTION set_consultation_legacy_text_deadline() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog AS $$
BEGIN
    NEW.text_legacy_delete_at = GREATEST(NEW.closed_at, NEW.clarified_at, NEW.clarify_requested_at) + interval '1 year';
    RETURN NEW;
END;
$$;
CREATE TRIGGER consultation_legacy_text_deadline
    BEFORE INSERT OR UPDATE OF closed_at, clarified_at, clarify_requested_at
    ON coaching_consultations FOR EACH ROW EXECUTE FUNCTION set_consultation_legacy_text_deadline();

UPDATE coaching_contracts SET text_legacy_delete_at = ends_at + interval '1 year' WHERE ends_at IS NOT NULL;
UPDATE coaching_consultations SET text_legacy_delete_at = GREATEST(closed_at, clarified_at, clarify_requested_at) + interval '1 year'
WHERE GREATEST(closed_at, clarified_at, clarify_requested_at) IS NOT NULL;

-- 契約自体は退会処理で従来どおり削除する。選手専用の履歴には文章だけを移す。
CREATE TABLE coaching_contract_text_history (
    id uuid PRIMARY KEY,
    requester_id uuid NOT NULL REFERENCES profiles(id) ON DELETE CASCADE,
    plan_title text NOT NULL,
    ends_at timestamptz NOT NULL,
    text_retention_policy text NOT NULL CHECK (text_retention_policy IN ('legacy1y','until_withdrawal')),
    text_legacy_delete_at timestamptz NOT NULL,
    text_retention_athlete_consent_at timestamptz,
    text_retention_coach_consent_at timestamptz,
    messages jsonb NOT NULL
);
CREATE INDEX coaching_contract_text_history_requester_idx
    ON coaching_contract_text_history(requester_id, ends_at DESC);
ALTER TABLE coaching_contract_text_history ENABLE ROW LEVEL SECURITY;

WITH participants AS (
    SELECT p.id, p.locale
    FROM profiles p
    JOIN (
        SELECT requester_id AS id FROM coaching_contracts WHERE messages_purged_at IS NULL
        UNION SELECT coach_id FROM coaching_contracts WHERE messages_purged_at IS NULL
        UNION SELECT requester_id FROM coaching_consultations WHERE purged_at IS NULL AND respond_by IS NOT NULL
        UNION SELECT coach_id FROM coaching_consultations WHERE purged_at IS NULL AND respond_by IS NOT NULL
    ) recipients ON recipients.id = p.id
)
INSERT INTO notifications (id, recipient_id, kind, title, body, url)
SELECT gen_random_uuid(), p.id, 'message',
    CASE WHEN p.locale='en' THEN 'Consent deadline for keeping coaching text' ELSE '指導の文章を保持するための再同意期限' END,
    CASE WHEN p.locale='en' THEN
        'Both participants must accept the updated terms by ' || to_char((t.started_at + interval '30 days') AT TIME ZONE 'Asia/Tokyo', 'YYYY-MM-DD HH24:MI') || ' JST to keep eligible contract and consultation text until the athlete closes their account. Otherwise the original deletion schedule applies.'
    ELSE
        '契約・相談の文章を選手の退会まで保持するには、' || to_char((t.started_at + interval '30 days') AT TIME ZONE 'Asia/Tokyo', 'YYYY年MM月DD日 HH24:MI') || '（日本時間）までに選手とコーチ双方の再同意が必要です。揃わない場合は従来の期限で削除します。'
    END,
    '/consent'
FROM participants p CROSS JOIN coaching_text_retention_transition t;

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname='track_talk_api') THEN
        GRANT SELECT ON public.coaching_text_retention_transition TO track_talk_api;
        GRANT SELECT, INSERT, UPDATE ON public.coaching_contract_text_history TO track_talk_api;
        GRANT UPDATE (text_retention_policy, text_retention_athlete_consent_at, text_retention_coach_consent_at)
            ON public.coaching_contracts, public.coaching_consultations TO track_talk_api;
        GRANT UPDATE (requested_coach_name) ON public.review_requests TO track_talk_api;
    END IF;
END $$;
