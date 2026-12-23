-- 本体 #2344（同種バグ調査 B-2）：退会後に届いたチャージバック（異議の申立て）でも納品の事実を示せるよう、
-- 退会で依頼行（review_requests）が消える前に、確定済みの支払いへ最小限の納品要約を写して残す。
-- 写すのは ID・区分・時刻だけ。質問文・回答文・動画・氏名・連絡先は写さない（従来どおり退会で消える）。
-- 支払い行（会計証憑）の子として持ち、支払い行が消えれば一緒に消える（ON DELETE CASCADE。単独では残さない）。
-- 番号：open の PR #2352（#2349）が 000310 を使うため 000311 にした。本 PR を先にマージするなら 000310 に繰り上げる
-- （直列マージ時に番号衝突があれば後続側を繰り下げる慣例）。
-- 動画添削の円支払い（review_payments）か、米国の注文の取引記録（order_records）のどちらか一方にだけ付く。
CREATE TABLE withdraw_delivery_summaries (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    review_payment_id uuid UNIQUE REFERENCES review_payments (id) ON DELETE CASCADE,
    order_id text UNIQUE REFERENCES order_records (order_id) ON DELETE CASCADE,
    -- 元の依頼の ID（依頼行は消えているので外部キーにしない）。
    request_id uuid NOT NULL,
    product text NOT NULL CHECK (product IN ('standard', 'premium')),
    requested_at timestamptz NOT NULL,
    delivered_at timestamptz,
    athlete_opened_at timestamptz,
    -- 担当コーチの ID だけ（氏名・連絡先は写さない）。
    coach_id uuid,
    -- 要約を最初に写した日時（＝退会日時）。後から写し直しても変えない。
    withdrawn_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT withdraw_delivery_summaries_one_payment CHECK (num_nonnulls(review_payment_id, order_id) = 1)
);
CREATE INDEX withdraw_delivery_summaries_request ON withdraw_delivery_summaries (request_id);
ALTER TABLE withdraw_delivery_summaries ENABLE ROW LEVEL SECURITY;
DO $$
BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = 'track_talk_api') THEN
        GRANT SELECT, INSERT, UPDATE ON TABLE public.withdraw_delivery_summaries TO track_talk_api;
    END IF;
END
$$;
