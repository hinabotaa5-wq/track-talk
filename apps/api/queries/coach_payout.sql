-- name: SetCoachStripeAccount :one
-- 受け取り用の Stripe アカウントを紐づける。すでにあれば、そのまま返す。
UPDATE coach_profiles
SET stripe_account_id = COALESCE(stripe_account_id, sqlc.arg(stripe_account_id)),
    updated_at = now()
WHERE profile_id = sqlc.arg(profile_id)
RETURNING *;

-- name: SetCoachIsTest :one
-- テスト用コーチのフラグ（#1814）。true のコーチは実送金対象から外れる。
-- true にしたら特集からも外す（本体 #2101。公開一覧・特集に出さず、運営だけが申込みを試せる形）。
UPDATE coach_profiles
SET is_test = sqlc.arg(is_test),
    is_featured = CASE WHEN sqlc.arg(is_test)::boolean THEN false ELSE is_featured END,
    featured_order = CASE WHEN sqlc.arg(is_test)::boolean THEN NULL ELSE featured_order END,
    updated_at = now()
WHERE profile_id = sqlc.arg(profile_id)
RETURNING *;

-- name: SetCoachPayoutsEnabled :one
UPDATE coach_profiles
SET payouts_enabled = sqlc.arg(payouts_enabled),
    payout_notice_sent_at = CASE WHEN sqlc.arg(payouts_enabled) THEN payout_notice_sent_at ELSE NULL END,
    updated_at = now()
WHERE profile_id = sqlc.arg(profile_id)
RETURNING *;

-- name: SetCoachPayoutsEnabledByAccount :one
-- Stripe から口座の状態が変わったと届いた。登録が済んだ時も、あとから送金を受け取れなくなった時も反映する。
UPDATE coach_profiles
SET payouts_enabled = sqlc.arg(payouts_enabled),
    payout_notice_sent_at = CASE WHEN sqlc.arg(payouts_enabled) THEN payout_notice_sent_at ELSE NULL END,
    updated_at = now()
WHERE stripe_account_id = sqlc.arg(stripe_account_id)
RETURNING *;

-- name: InsertReviewEarnings :many
-- 返却して代金が確定した添削の、コーチの取り分を記録する。
-- NOT r.use_tickets は履歴ガード：廃止前のチケット払いの過去依頼に、価格70%の報酬を二重記録しないため（本体 #1909）。
-- クーポンを使った添削は、割引前の価格（選手の支払額＋運営負担のクーポン額）で計算し、運営負担分を platform_subsidy_yen に残す（本体 #1031）。
INSERT INTO coach_earnings (id, coach_id, source, review_request_id, gross_yen, share_percent, amount_yen, confirmed_at, platform_subsidy_yen)
SELECT gen_random_uuid(), r.coach_id, 'review', r.id, pay.amount_yen + r.coupon_discount_yen, sqlc.arg(share_percent)::smallint,
       (pay.amount_yen + r.coupon_discount_yen) * sqlc.arg(share_percent)::int / 100, r.returned_at, r.coupon_discount_yen
FROM review_payments pay
JOIN review_requests r ON r.id = pay.request_id
WHERE pay.status IN ('captured', 'partially_refunded') AND r.returned_at IS NOT NULL AND r.coach_id IS NOT NULL
  AND NOT r.use_tickets
  AND NOT EXISTS (SELECT 1 FROM coach_earnings e WHERE e.review_request_id = r.id)
LIMIT 100
ON CONFLICT DO NOTHING
RETURNING *;

-- name: InsertPersonalEarnings :many
-- 期間が終わった（途中で返金して閉じた）パーソナル指導の、手数料を引いたコーチの取り分を記録する。
INSERT INTO coach_earnings (id, coach_id, source, contract_id, gross_yen, share_percent, amount_yen, confirmed_at)
SELECT gen_random_uuid(), x.coach_id, 'personal', x.contract_id, x.gross, x.share, x.gross * x.share / 100, x.confirmed_at
FROM (
    SELECT DISTINCT ON (ct.id)
        ct.id AS contract_id, ct.coach_id,
        CASE WHEN ct.status = 'refunded' THEN pay.refunded_at ELSE ct.ends_at END AS confirmed_at,
        pay.amount_yen - pay.refunded_yen AS gross,
        100 - sqlc.arg(fee_percent)::int AS share
    FROM coaching_contracts ct
    JOIN coaching_payments pay ON pay.contract_id = ct.id
    WHERE ct.status IN ('ended', 'refunded') AND (ct.fulfillment_version=0 OR ct.fulfillment_state='settled')
      AND pay.status IN ('paid', 'partially_refunded')
      AND pay.refund_reason IS DISTINCT FROM 'not_started'
      AND NOT pay.must_refund
      -- 無料相談から成立した大会までプラン（動画が無制限）は、仮払いとの差額で確定する（finalizeSupportEarnings）。
      AND NOT (ct.fulfillment_version = 1 AND COALESCE(ct.video_reviews, -1) = 0 AND COALESCE(ct.service_type, '') = 'competition_support')
      AND NOT EXISTS (SELECT 1 FROM coach_earnings e WHERE e.contract_id = ct.id)
    ORDER BY ct.id, pay.paid_at
) x
-- 取り分が0円になる行（1円だけ残った返金など）は記録しない。amount_yen > 0 の制約で全体が失敗するため。
WHERE x.gross * x.share / 100 > 0
LIMIT 100
ON CONFLICT DO NOTHING
RETURNING *;

-- name: LockCoachPayouts :exec
-- 送金をまとめる処理が同時に2つ動かないようにする。
SELECT pg_advisory_xact_lock(hashtext('coach_payouts'));

-- name: ListPayableCoachEarnings :many
-- 今月（日本時間）より前の、まだ送金していない報酬。受け取りの準備ができたコーチの分だけ。
-- 送金ごとに Stripe の費用がかかるので、合計が min_yen に届かない分は翌月に繰り越す。
-- 繰り越しは1回まで。前の前の月より前の報酬が残っていれば、届かなくても送る。
-- 活動を終えた（承認済みでなくなった）コーチには、届かなくても残りを送る。
-- 運営が止めている（suspended）コーチには送らない。戻したあとの送金でまとめて送る。戻さずに登録を終えた（ended）コーチには、ここで残りを送る（最終精算）。
WITH candidates AS (
    SELECT e.coach_id::uuid AS coach_id, cp.status, e.confirmed_at,
           e.amount_yen - COALESCE((SELECT sum(a.amount_yen) FROM coach_refund_applications a WHERE a.earning_id=e.id AND NOT EXISTS(SELECT 1 FROM coach_refund_application_reversals v WHERE v.application_id=a.id)),0)
           - COALESCE((sqlc.narg(projected_offsets)::jsonb ->> e.id::text)::int, 0) AS net_yen
    FROM coach_earnings e
    JOIN coach_profiles cp ON cp.profile_id = e.coach_id
    WHERE e.payout_id IS NULL
      AND (sqlc.narg(coach_id)::uuid IS NULL OR e.coach_id = sqlc.narg(coach_id))
      AND NOT EXISTS (SELECT 1 FROM chargeback_holds h WHERE h.earning_id=e.id)
      AND NOT EXISTS (SELECT 1 FROM captured_payment_refunds rf WHERE rf.status='pending' AND rf.reason_category IS DISTINCT FROM 'other' AND ((rf.source='review' AND e.source='review' AND rf.payment_id IN (SELECT payment_id FROM review_payment_earning_links WHERE earning_id=e.id)) OR (rf.source='consultation' AND rf.payment_id=e.consultation_id)))
      AND NOT EXISTS (SELECT 1 FROM captured_refund_earnings f WHERE f.earning_id=e.id AND f.excluded)
      AND e.confirmed_at < date_trunc('month', now() AT TIME ZONE 'Asia/Tokyo') AT TIME ZONE 'Asia/Tokyo'
      AND cp.payouts_enabled AND cp.stripe_account_id IS NOT NULL
      AND cp.status <> 'suspended'
      AND NOT cp.is_test
), batches AS (
    SELECT coach_id, sum(net_yen)::int AS amount_yen,
           (sum(net_yen) >= sqlc.arg(min_yen)::int OR status <> 'approved'
            OR min(confirmed_at) < (date_trunc('month', now() AT TIME ZONE 'Asia/Tokyo') - interval '1 month') AT TIME ZONE 'Asia/Tokyo') AS payable_now
    FROM candidates
    WHERE net_yen > 0
    GROUP BY coach_id, status
)
SELECT b.coach_id, b.amount_yen, b.payable_now::boolean AS payable_now, now()::timestamptz AS evaluated_at,
       (sqlc.arg(include_deferred)::boolean AND EXISTS (
           SELECT 1 FROM coach_payouts p
           WHERE p.coach_id = b.coach_id AND p.status = 'paid' AND p.method = 'stripe'
             AND p.month = (date_trunc('month', now() AT TIME ZONE 'Asia/Tokyo') - interval '1 month')::date
       ))::boolean AS batch_already_paid
FROM batches b
WHERE sqlc.arg(include_deferred)::boolean OR b.payable_now;

-- name: UpsertCoachPayout :one
-- 前の月の分の送金。同じ月の送金がまだ済んでいなければ、そこに足す。
INSERT INTO coach_payouts (id, coach_id, month, amount_yen)
VALUES (sqlc.arg(id), sqlc.arg(coach_id),
        (date_trunc('month', now() AT TIME ZONE 'Asia/Tokyo') - interval '1 month')::date, sqlc.arg(amount_yen))
ON CONFLICT (coach_id, month) WHERE method = 'stripe' DO UPDATE
SET amount_yen = coach_payouts.amount_yen + EXCLUDED.amount_yen,
    status = 'pending',
    failure = NULL
WHERE coach_payouts.status <> 'paid'
RETURNING *;

-- name: AttachEarningsToPayout :execrows
UPDATE coach_earnings e
SET payout_id = sqlc.arg(payout_id)
WHERE coach_id = sqlc.arg(coach_id) AND payout_id IS NULL
  AND NOT EXISTS (SELECT 1 FROM coach_profiles cp WHERE cp.profile_id = e.coach_id AND cp.is_test)
  AND NOT EXISTS (SELECT 1 FROM chargeback_holds h WHERE h.earning_id=e.id)
      AND NOT EXISTS (SELECT 1 FROM captured_payment_refunds rf WHERE rf.status='pending' AND rf.reason_category IS DISTINCT FROM 'other' AND ((rf.source='review' AND e.source='review' AND rf.payment_id IN (SELECT payment_id FROM review_payment_earning_links WHERE earning_id=e.id)) OR (rf.source='consultation' AND rf.payment_id=e.consultation_id)))
  AND NOT EXISTS (SELECT 1 FROM captured_refund_earnings f WHERE f.earning_id=e.id AND f.excluded)
  AND confirmed_at < date_trunc('month', now() AT TIME ZONE 'Asia/Tokyo') AT TIME ZONE 'Asia/Tokyo';

-- name: ListUnpaidCoachPayouts :many
-- まだ送金していない（前に失敗した）送金と、送り先のアカウント。運営が止めているコーチの分は、戻すまで送らない。
SELECT p.*, cp.stripe_account_id::text AS stripe_account_id
FROM coach_payouts p
JOIN coach_profiles cp ON cp.profile_id = p.coach_id
WHERE p.status IN ('pending', 'failed') AND p.method = 'stripe' AND cp.payouts_enabled AND cp.stripe_account_id IS NOT NULL
  AND cp.status <> 'suspended' AND NOT cp.is_test
ORDER BY p.created_at
LIMIT 100;

-- name: MarkCoachPayoutPaid :one
UPDATE coach_payouts
SET status = 'paid', stripe_transfer_id = sqlc.arg(stripe_transfer_id), failure = NULL, paid_at = now()
WHERE id = sqlc.arg(id) AND status <> 'paid'
RETURNING *;

-- name: MarkCoachPayoutFailed :exec
UPDATE coach_payouts
SET status = 'failed', failure = sqlc.arg(failure)
WHERE id = sqlc.arg(id) AND status <> 'paid';

-- name: ListCoachPayouts :many
SELECT * FROM coach_payouts
WHERE coach_id = $1
ORDER BY month DESC, created_at DESC, id
LIMIT 24;

-- name: ListRecentCoachEarnings :many
SELECT * FROM coach_earnings
WHERE coach_id = $1
ORDER BY confirmed_at DESC
LIMIT 30;

-- name: GetCoachEarningsSummary :one
SELECT
 COALESCE(sum(e.amount_yen) FILTER (WHERE e.confirmed_at >= date_trunc('month',now() AT TIME ZONE 'Asia/Tokyo') AT TIME ZONE 'Asia/Tokyo'),0)::int AS this_month_yen,
 COALESCE(sum(e.amount_yen - COALESCE((SELECT sum(a.amount_yen) FROM coach_refund_applications a WHERE a.earning_id=e.id AND NOT EXISTS(SELECT 1 FROM coach_refund_application_reversals v WHERE v.application_id=a.id)),0)) FILTER (WHERE e.payout_id IS NULL),0)::int AS unpaid_yen
FROM coach_earnings e WHERE e.coach_id=$1 AND NOT EXISTS(SELECT 1 FROM captured_refund_earnings f WHERE f.earning_id=e.id AND f.excluded);

-- name: AdminListPayoutCoaches :many
-- 承認済みのコーチと、精算が残っている非承認のコーチ。未払い額には返金保留分も含む。
SELECT cp.profile_id, cp.name, cp.tier, cp.status, cp.country_code, cp.is_test,
       (cp.stripe_account_id IS NOT NULL)::boolean AS stripe_linked, cp.payouts_enabled,
       totals.unpaid_yen,
       GREATEST(totals.eligible_yen - COALESCE((
           SELECT sum(a.amount_yen - a.applied_yen)
           FROM coach_refund_adjustments a
           WHERE a.coach_id=cp.profile_id AND a.applied_yen < a.amount_yen AND NOT EXISTS (SELECT 1 FROM chargeback_holds h WHERE h.adjustment_id=a.id)
             AND NOT EXISTS (SELECT 1 FROM coach_refund_cancellations c WHERE c.adjustment_id=a.id)
       ), 0), 0)::int AS settleable_yen
FROM coach_profiles cp
CROSS JOIN LATERAL (
    SELECT COALESCE(sum(e.net_yen), 0)::int AS unpaid_yen,
           COALESCE(sum(e.net_yen) FILTER (WHERE NOT e.refund_pending), 0)::int AS eligible_yen
    FROM (
        SELECT e.amount_yen - COALESCE((SELECT sum(a.amount_yen) FROM coach_refund_applications a WHERE a.earning_id=e.id AND NOT EXISTS(SELECT 1 FROM coach_refund_application_reversals v WHERE v.application_id=a.id)),0) AS net_yen,
               EXISTS (SELECT 1 FROM chargeback_holds h WHERE h.earning_id=e.id) OR EXISTS (SELECT 1 FROM captured_payment_refunds rf WHERE rf.status='pending' AND rf.reason_category IS DISTINCT FROM 'other' AND ((rf.source='review' AND e.source='review' AND rf.payment_id IN (SELECT payment_id FROM review_payment_earning_links WHERE earning_id=e.id)) OR (rf.source='consultation' AND rf.payment_id=e.consultation_id))) AS refund_pending
        FROM coach_earnings e
        WHERE e.coach_id=cp.profile_id AND e.payout_id IS NULL
          AND NOT EXISTS (SELECT 1 FROM captured_refund_earnings f WHERE f.earning_id=e.id AND f.excluded)
    ) e
) totals
WHERE cp.status = 'approved' OR totals.unpaid_yen > 0
   OR EXISTS (SELECT 1 FROM coach_payouts p WHERE p.coach_id=cp.profile_id AND p.status IN ('pending', 'failed'))
ORDER BY totals.unpaid_yen DESC, cp.reviewed_at, cp.profile_id
LIMIT 200;

-- name: HasOpenCoachPayout :one
SELECT EXISTS (SELECT 1 FROM coach_payouts WHERE coach_id=$1 AND status IN ('pending', 'failed'));

-- name: LockCoachPayoutCountry :one
SELECT country_code FROM coach_profiles WHERE profile_id=$1 FOR SHARE;

-- name: RecordWiseCoachPayout :one
-- LockCoachPayouts を取得してから実行する。金額を確認した報酬行だけを同じ文で紐づける。
-- 月で絞らず、返金差し引き後に0円となる行もまとめて紐づける。
WITH eligible AS (
    SELECT e.id, e.amount_yen - COALESCE((SELECT sum(a.amount_yen) FROM coach_refund_applications a WHERE a.earning_id=e.id AND NOT EXISTS(SELECT 1 FROM coach_refund_application_reversals v WHERE v.application_id=a.id)),0) AS net_yen
    FROM coach_earnings e
    JOIN coach_profiles cp ON cp.profile_id = e.coach_id AND NOT cp.is_test
    WHERE e.coach_id=sqlc.arg(coach_id) AND e.payout_id IS NULL
      AND NOT EXISTS (SELECT 1 FROM chargeback_holds h WHERE h.earning_id=e.id)
      AND NOT EXISTS (SELECT 1 FROM captured_payment_refunds rf WHERE rf.status='pending' AND rf.reason_category IS DISTINCT FROM 'other' AND ((rf.source='review' AND e.source='review' AND rf.payment_id IN (SELECT payment_id FROM review_payment_earning_links WHERE earning_id=e.id)) OR (rf.source='consultation' AND rf.payment_id=e.consultation_id)))
      AND NOT EXISTS (SELECT 1 FROM captured_refund_earnings f WHERE f.earning_id=e.id AND f.excluded)
), recorded AS (
    INSERT INTO coach_payouts (id, coach_id, month, amount_yen, method, status, paid_at, external_reference)
    SELECT sqlc.arg(id), sqlc.arg(coach_id), date_trunc('month', now() AT TIME ZONE 'Asia/Tokyo')::date,
           sum(net_yen)::int, 'wise', 'paid', now(), sqlc.narg(external_reference)
    FROM eligible
    HAVING sum(net_yen) = sqlc.arg(expected_unpaid_yen)::int AND sum(net_yen) > 0
    RETURNING id
), attached AS (
    UPDATE coach_earnings e SET payout_id = r.id
    FROM recorded r, eligible x
    WHERE e.id = x.id
)
SELECT id FROM recorded;

-- name: AttachCoachRefundApplicationsToPayout :exec
UPDATE coach_refund_applications a
SET payout_id = sqlc.arg(payout_id)
FROM coach_earnings e
WHERE e.id=a.earning_id AND e.payout_id=sqlc.arg(payout_id) AND a.payout_id IS NULL
  AND NOT EXISTS (SELECT 1 FROM coach_refund_application_reversals v WHERE v.application_id=a.id);

-- name: AdminListCoachPayouts :many
SELECT cpo.*, COALESCE(cp.name, '')::text AS name
FROM coach_payouts cpo
LEFT JOIN coach_profiles cp ON cp.profile_id = cpo.coach_id
ORDER BY cpo.created_at DESC
LIMIT 100;

-- name: GetContractEarning :one
SELECT * FROM coach_earnings WHERE contract_id = $1;

-- name: DeleteUnpaidContractEarning :exec
-- 期間が終わってから全額を返金した指導の、まだ送金に含めていない報酬を消す。
DELETE FROM coach_earnings WHERE contract_id = $1 AND payout_id IS NULL;

-- name: CoachStripeAccountExists :one
SELECT EXISTS (SELECT 1 FROM coach_profiles WHERE stripe_account_id = sqlc.arg(stripe_account_id)::text);

-- name: OverdueCoachEarnings :many
-- 支払期日を過ぎた未送金の報酬（穴調査 4-6）。国内は確定月の翌々月15日（繰り越し1回まで＋翌々月15日に全額、本体 #1501）、
-- 海外（Wise）は確定月の翌月15日と確定から30日の早い方（本体 #2486）。ListPayableCoachEarnings と同じく、異議・返金の保留中、精算対象外、
-- 運営が止めている（suspended、留保）コーチ、テスト用コーチは除く。運営への知らせ用の集計で、送金はしない。
-- アカウント退会で coach_id が外れた報酬（coach_id IS NULL）は送金先情報も消えているため、
-- 通常の期限超過と分けて withdrawn として数える。期日は国内・海外それぞれの上の基準で見る。
-- 退会済み分は、送金待ち・失敗の送金に紐づいたまま再送経路が無い分も含める。
SELECT COALESCE(cp.country_code = 'JP', false)::boolean AS domestic,
       (e.coach_id IS NULL)::boolean AS withdrawn,
       count(*)::bigint AS earnings,
       count(DISTINCT COALESCE(e.coach_id, e.former_coach_id))::bigint AS coaches,
       -- 退会済みのうち元のコーチが分からない（000321 より前に coach_id が外れた）報酬の件数。人数（coaches）には入らない（本体 #2406）。
       count(*) FILTER (WHERE e.coach_id IS NULL AND e.former_coach_id IS NULL)::bigint AS unattributed_earnings,
       COALESCE(sum(e.amount_yen), 0)::bigint AS amount_yen,
       min(e.confirmed_at)::timestamptz AS oldest
FROM coach_earnings e
LEFT JOIN coach_profiles cp ON cp.profile_id = e.coach_id
LEFT JOIN coach_payouts po ON po.id = e.payout_id
WHERE (e.payout_id IS NULL OR (e.coach_id IS NULL AND po.status IN ('pending', 'failed')))
  AND (cp.profile_id IS NULL OR (NOT cp.is_test AND cp.status <> 'suspended'))
  AND NOT EXISTS (SELECT 1 FROM chargeback_holds h WHERE h.earning_id=e.id)
  AND NOT EXISTS (SELECT 1 FROM captured_payment_refunds rf WHERE rf.status='pending' AND rf.reason_category IS DISTINCT FROM 'other' AND ((rf.source='review' AND e.source='review' AND rf.payment_id IN (SELECT payment_id FROM review_payment_earning_links WHERE earning_id=e.id)) OR (rf.source='consultation' AND rf.payment_id=e.consultation_id)))
  AND NOT EXISTS (SELECT 1 FROM captured_refund_earnings f WHERE f.earning_id=e.id AND f.excluded)
  AND ((cp.country_code = 'JP'
        AND date_trunc('month', e.confirmed_at AT TIME ZONE 'Asia/Tokyo') + interval '2 months 15 days'
            <= sqlc.arg(now)::timestamptz AT TIME ZONE 'Asia/Tokyo')
    -- 海外は「確定月の翌月15日」と「確定から30日目」の早い方が期日（取引条件・コーチ規約・報酬画面の約束、本体 #2486）。
    -- 翌月15日は JST の暦で数え、16日 0:00 JST から超過とする（国内の翌々月15日と同じ数え方）。
    OR (COALESCE(cp.country_code, '') <> 'JP'
        AND (e.confirmed_at <= sqlc.arg(now)::timestamptz - interval '30 days'
             OR date_trunc('month', e.confirmed_at AT TIME ZONE 'Asia/Tokyo') + interval '1 month 15 days'
                <= sqlc.arg(now)::timestamptz AT TIME ZONE 'Asia/Tokyo')))
GROUP BY 1, 2
ORDER BY 2, 1 DESC;

-- name: AdminWithdrawnUnpaidSummary :one
-- アカウント退会で coach_id が外れた未送金報酬の集計（管理画面用）。
-- settleable は異議・返金保留中でない分。open_payout は送金待ち・失敗の送金に
-- 紐づいた分で、再送経路が無いため精算対象に含める。
SELECT
  count(*) FILTER (WHERE e.payout_id IS NULL)::bigint AS earnings,
  COALESCE(sum(e.net_yen) FILTER (WHERE e.payout_id IS NULL), 0)::bigint AS unpaid_yen,
  COALESCE(sum(e.net_yen) FILTER (WHERE e.payout_id IS NULL AND NOT e.held), 0)::bigint AS settleable_yen,
  COALESCE(sum(e.net_yen) FILTER (WHERE e.payout_id IS NOT NULL), 0)::bigint AS open_payout_yen,
  COALESCE(min(e.confirmed_at), 'epoch'::timestamptz)::timestamptz AS oldest
FROM (
    SELECT e.payout_id, e.confirmed_at,
           e.amount_yen - COALESCE((SELECT sum(a.amount_yen) FROM coach_refund_applications a WHERE a.earning_id=e.id AND NOT EXISTS(SELECT 1 FROM coach_refund_application_reversals v WHERE v.application_id=a.id)),0) AS net_yen,
           EXISTS (SELECT 1 FROM chargeback_holds h WHERE h.earning_id=e.id)
             OR EXISTS (SELECT 1 FROM captured_payment_refunds rf WHERE rf.status='pending' AND rf.reason_category IS DISTINCT FROM 'other' AND ((rf.source='review' AND e.source='review' AND rf.payment_id IN (SELECT payment_id FROM review_payment_earning_links WHERE earning_id=e.id)) OR (rf.source='consultation' AND rf.payment_id=e.consultation_id))) AS held
    FROM coach_earnings e
    LEFT JOIN coach_payouts po ON po.id = e.payout_id
    WHERE e.coach_id IS NULL
      AND (e.payout_id IS NULL OR po.status IN ('pending', 'failed'))
      AND NOT EXISTS (SELECT 1 FROM captured_refund_earnings f WHERE f.earning_id=e.id AND f.excluded)
) e;

-- name: AdminWithdrawnUnpaidByCoach :many
-- 退会済み未送金を元のコーチ（former_coach_id）ごとに分けた一覧（管理画面用、本体 #2406）。
-- 列の意味は AdminWithdrawnUnpaidSummary と同じ。former_coach_id が NULL の行は帰属未特定
-- （000321 より前に coach_id が外れた分）で、人別の精算には混ぜず、明示したときだけまとめて精算する。表示名・登録国は退会時のスナップショット。
SELECT
  e.former_coach_id,
  COALESCE(max(e.former_coach_name), '')::text AS name,
  COALESCE(max(e.former_coach_country), '')::text AS country_code,
  count(*) FILTER (WHERE e.payout_id IS NULL)::bigint AS earnings,
  COALESCE(sum(e.net_yen) FILTER (WHERE e.payout_id IS NULL), 0)::bigint AS unpaid_yen,
  COALESCE(sum(e.net_yen) FILTER (WHERE e.payout_id IS NULL AND NOT e.held), 0)::bigint AS settleable_yen,
  COALESCE(sum(e.net_yen) FILTER (WHERE e.payout_id IS NOT NULL), 0)::bigint AS open_payout_yen,
  COALESCE(min(e.confirmed_at), 'epoch'::timestamptz)::timestamptz AS oldest
FROM (
    SELECT e.payout_id, e.confirmed_at, e.former_coach_id, e.former_coach_name, e.former_coach_country,
           e.amount_yen - COALESCE((SELECT sum(a.amount_yen) FROM coach_refund_applications a WHERE a.earning_id=e.id AND NOT EXISTS(SELECT 1 FROM coach_refund_application_reversals v WHERE v.application_id=a.id)),0) AS net_yen,
           EXISTS (SELECT 1 FROM chargeback_holds h WHERE h.earning_id=e.id)
             OR EXISTS (SELECT 1 FROM captured_payment_refunds rf WHERE rf.status='pending' AND rf.reason_category IS DISTINCT FROM 'other' AND ((rf.source='review' AND e.source='review' AND rf.payment_id IN (SELECT payment_id FROM review_payment_earning_links WHERE earning_id=e.id)) OR (rf.source='consultation' AND rf.payment_id=e.consultation_id))) AS held
    FROM coach_earnings e
    LEFT JOIN coach_payouts po ON po.id = e.payout_id
    WHERE e.coach_id IS NULL
      AND (e.payout_id IS NULL OR po.status IN ('pending', 'failed'))
      AND NOT EXISTS (SELECT 1 FROM captured_refund_earnings f WHERE f.earning_id=e.id AND f.excluded)
) e
GROUP BY e.former_coach_id
ORDER BY (e.former_coach_id IS NULL), min(e.confirmed_at), e.former_coach_id;

-- name: AdminWithdrawnUnpaidForCoach :one
-- 退会済み未送金のうち、元のコーチ1人分（本体 #2406）。精算の記録で LockCoachPayouts のあとに読み、金額の照合に使う。
-- former_coach_id に NULL を渡すと帰属未特定の分だけを返す。
SELECT
  count(*) FILTER (WHERE e.payout_id IS NULL)::bigint AS earnings,
  COALESCE(sum(e.net_yen) FILTER (WHERE e.payout_id IS NULL), 0)::bigint AS unpaid_yen,
  COALESCE(sum(e.net_yen) FILTER (WHERE e.payout_id IS NULL AND NOT e.held), 0)::bigint AS settleable_yen,
  COALESCE(sum(e.net_yen) FILTER (WHERE e.payout_id IS NOT NULL), 0)::bigint AS open_payout_yen,
  COALESCE(min(e.confirmed_at), 'epoch'::timestamptz)::timestamptz AS oldest
FROM (
    SELECT e.payout_id, e.confirmed_at, e.former_coach_id, e.former_coach_name, e.former_coach_country,
           e.amount_yen - COALESCE((SELECT sum(a.amount_yen) FROM coach_refund_applications a WHERE a.earning_id=e.id AND NOT EXISTS(SELECT 1 FROM coach_refund_application_reversals v WHERE v.application_id=a.id)),0) AS net_yen,
           EXISTS (SELECT 1 FROM chargeback_holds h WHERE h.earning_id=e.id)
             OR EXISTS (SELECT 1 FROM captured_payment_refunds rf WHERE rf.status='pending' AND rf.reason_category IS DISTINCT FROM 'other' AND ((rf.source='review' AND e.source='review' AND rf.payment_id IN (SELECT payment_id FROM review_payment_earning_links WHERE earning_id=e.id)) OR (rf.source='consultation' AND rf.payment_id=e.consultation_id))) AS held
    FROM coach_earnings e
    LEFT JOIN coach_payouts po ON po.id = e.payout_id
    WHERE e.coach_id IS NULL
      AND (e.payout_id IS NULL OR po.status IN ('pending', 'failed'))
      AND NOT EXISTS (SELECT 1 FROM captured_refund_earnings f WHERE f.earning_id=e.id AND f.excluded)
) e
WHERE e.former_coach_id IS NOT DISTINCT FROM sqlc.narg(former_coach_id)::uuid;

-- name: RecordWithdrawnManualPayout :one
-- 退会済みコーチ1人分への外部送金（銀行振込・Wise等）を運営が記録する（本体 #2406 で人別に）。
-- LockCoachPayouts を取得してから実行する。その人（former_coach_id）の精算対象（保留中でない未紐づけ報酬）の
-- 純額合計が expected と一致するときだけ送金行を作り、同じ文で紐づける。ほかの退会者の報酬は触らない。
-- former_coach_id に NULL を渡すと帰属未特定の分だけをまとめて精算し、人の分には触らない。送金行にも元のコーチのキーとスナップショットを残す。
WITH eligible AS (
    SELECT e.id, e.former_coach_name, e.former_coach_country,
           e.amount_yen - COALESCE((SELECT sum(a.amount_yen) FROM coach_refund_applications a WHERE a.earning_id=e.id AND NOT EXISTS(SELECT 1 FROM coach_refund_application_reversals v WHERE v.application_id=a.id)),0) AS net_yen
    FROM coach_earnings e
    WHERE e.coach_id IS NULL AND e.payout_id IS NULL
      AND e.former_coach_id IS NOT DISTINCT FROM sqlc.narg(former_coach_id)::uuid
      AND NOT EXISTS (SELECT 1 FROM chargeback_holds h WHERE h.earning_id=e.id)
      AND NOT EXISTS (SELECT 1 FROM captured_payment_refunds rf WHERE rf.status='pending' AND rf.reason_category IS DISTINCT FROM 'other' AND ((rf.source='review' AND e.source='review' AND rf.payment_id IN (SELECT payment_id FROM review_payment_earning_links WHERE earning_id=e.id)) OR (rf.source='consultation' AND rf.payment_id=e.consultation_id)))
      AND NOT EXISTS (SELECT 1 FROM captured_refund_earnings f WHERE f.earning_id=e.id AND f.excluded)
), recorded AS (
    INSERT INTO coach_payouts (id, coach_id, former_coach_id, former_coach_name, former_coach_country,
                               month, amount_yen, method, status, paid_at, external_reference)
    SELECT sqlc.arg(id), NULL, sqlc.narg(former_coach_id)::uuid, max(former_coach_name), max(former_coach_country),
           date_trunc('month', now() AT TIME ZONE 'Asia/Tokyo')::date,
           sum(net_yen)::int, 'manual', 'paid', now(), sqlc.arg(external_reference)
    FROM eligible
    HAVING sum(net_yen) = sqlc.arg(expected_unpaid_yen)::int AND sum(net_yen) > 0
    RETURNING id
), attached AS (
    UPDATE coach_earnings e SET payout_id = r.id
    FROM recorded r, eligible x
    WHERE e.id = x.id
)
SELECT id FROM recorded;

-- name: MarkWithdrawnOpenPayoutsPaid :execrows
-- 退会で再送経路が無くなった送金待ち・失敗の送金のうち、元のコーチ1人分を、外部送金の記録で精算済みにする（本体 #2406）。
-- former_coach_id に NULL を渡すと帰属未特定の分だけが対象。
UPDATE coach_payouts
SET status = 'paid', method = 'manual', failure = NULL, paid_at = now(),
    external_reference = sqlc.arg(external_reference)
WHERE coach_id IS NULL AND status IN ('pending', 'failed')
  AND former_coach_id IS NOT DISTINCT FROM sqlc.narg(former_coach_id)::uuid;

-- name: ManualPayoutReferenceUsed :one
-- 手動送金の参照番号が既に使われているか（本体 #2406）。同じ番号を別の人・別の記録に使い回すと、
-- 1件の送金で複数の精算を記録できてしまうため、記録の前に LockCoachPayouts の下で確かめる。
SELECT EXISTS (
    SELECT 1 FROM coach_payouts WHERE method = 'manual' AND external_reference = sqlc.arg(external_reference)::text
)::boolean;
