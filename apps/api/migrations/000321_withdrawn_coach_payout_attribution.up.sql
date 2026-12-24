-- 退会コーチの手動精算を人別に記録できるようにする（本体 #2406）。
-- アカウント退会で coach_id が外れた（profiles への ON DELETE SET NULL）報酬・送金にも、元のコーチを識別する
-- キーと、精算・会計に要る最小限のスナップショット（表示名・登録国）を残す。送金先の詳細（口座等）は持たない。
-- 既存行は自動では埋めない（帰属未特定のまま残る）。後から運営が1件ずつ埋められるよう、すべて NULL 可にする。
ALTER TABLE coach_earnings
    ADD COLUMN former_coach_id uuid,
    ADD COLUMN former_coach_name text CHECK (char_length(former_coach_name) <= 80),
    ADD COLUMN former_coach_country text CHECK (former_coach_country ~ '^[A-Z]{2}$');

ALTER TABLE coach_payouts
    ADD COLUMN former_coach_id uuid,
    ADD COLUMN former_coach_name text CHECK (char_length(former_coach_name) <= 80),
    ADD COLUMN former_coach_country text CHECK (former_coach_country ~ '^[A-Z]{2}$');

-- 退会済み分の人別集計・精算で使う。
CREATE INDEX coach_earnings_former_coach_idx ON coach_earnings (former_coach_id) WHERE coach_id IS NULL;
CREATE INDEX coach_payouts_former_coach_idx ON coach_payouts (former_coach_id) WHERE coach_id IS NULL;

-- 安全網：どの経路で coach_id が外れても（退会の削除手順の外でプロフィールが消えた場合も）、元のコーチの ID だけは残す。
-- 表示名・登録国は、コーチ行が消える前に退会の手順（RememberWithdrawnCoachPayoutIdentity）が写す。
CREATE FUNCTION remember_former_coach_id() RETURNS trigger
LANGUAGE plpgsql SET search_path = 'public' AS $$
BEGIN
    IF OLD.coach_id IS NOT NULL AND NEW.coach_id IS NULL AND NEW.former_coach_id IS NULL THEN
        NEW.former_coach_id := OLD.coach_id;
    END IF;
    RETURN NEW;
END
$$;

CREATE TRIGGER coach_earnings_remember_former_coach
    BEFORE UPDATE OF coach_id ON coach_earnings
    FOR EACH ROW EXECUTE FUNCTION remember_former_coach_id();

CREATE TRIGGER coach_payouts_remember_former_coach
    BEFORE UPDATE OF coach_id ON coach_payouts
    FOR EACH ROW EXECUTE FUNCTION remember_former_coach_id();

-- 退会の手順（公開 API の実行ロール track_talk_api、BYPASSRLS）が、コーチ行を消す前に報酬・送金の行へ
-- 帰属列を書く。coach_earnings の UPDATE は 000202 で付与済み。coach_payouts の UPDATE は本番では migration の
-- 外で付いている（送金の記録で使っている）が、migration として保証する（000202・000312 と同じ形。ロールが無い環境では何もしない）。
DO $$
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT UPDATE ON TABLE public.coach_earnings TO track_talk_api;
        GRANT UPDATE ON TABLE public.coach_payouts TO track_talk_api;
    END IF;
END
$$;
