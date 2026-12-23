-- name: InsertMinorPurchaseDeclaration :exec
-- 18歳未満の本人が、購入の前に「保護者に許可をもらいました」にチェックしたことを残す。
-- 文面・金額・コーチ・その時の生まれた年月・画面での表示とチェックの時刻もあわせて残す（証跡）。
INSERT INTO minor_purchase_declarations (
    id, minor_id, ref_type, ref_id, text_version, declaration_text, notice_text,
    amount_yen, coach_id, declared_birth_month, client_shown_at, client_checked_at, guardian_email, guardian_payment_id
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14);

-- name: KeepMinorPurchaseDeclarationsOnWithdraw :exec
-- 退会の時に、宣言の記録を残すための印を付ける。退会した日時と、その時点での最後の完了した取引の日時を書き留める
-- （KeepGuardianRecordsOnWithdraw と同じ数え方。退会のあとは支払いの記録から本人が外れるため）。
-- 保管期間を本人の年齢で数えるため、生まれた年月も書き写す（プロフィールはこのあと消える）。
-- 購入前チェック（purchase-notice-* の版。2026-11-26 版から未成年だけに表示、本体 #1045）は年齢で数えず、
-- 最後の完了した取引から数える（生まれた年月は写さない）。
UPDATE minor_purchase_declarations d
SET account_deleted_at = now(),
    birth_month = CASE
        WHEN d.text_version IN ('purchase-notice-2026-11-13', 'purchase-notice-2026-11-26') THEN NULL
        ELSE (
            SELECT COALESCE(pr.birth_month, CASE WHEN pr.birth_year IS NULL THEN NULL ELSE make_date(pr.birth_year::int, 12, 1)::date END)
            FROM profiles pr WHERE pr.id = d.minor_id
        )
    END,
    last_transaction_at = (
        SELECT max(t) FROM (
            SELECT max(GREATEST(p.captured_at, p.refunded_at)) AS t FROM review_payments p
            WHERE p.payer_id = d.minor_id AND p.status IN ('captured', 'partially_refunded', 'refunded')
            UNION ALL
            SELECT max(GREATEST(c.paid_at, CASE WHEN c.payment_state = 'refunded' THEN c.updated_at END)) FROM coaching_consultations c
            WHERE c.requester_id = d.minor_id AND c.contract_id IS NULL AND c.payment_state <> 'unpaid'
        ) x
    )
WHERE d.minor_id = sqlc.arg(user_id) AND d.account_deleted_at IS NULL;

-- name: DeleteExpiredMinorPurchaseDeclarations :execrows
-- 保管期間を過ぎた、退会した本人の宣言の記録を消す。退会していない本人の分は対象にしない。
-- 保管期間は、本人が keep_until_age 歳になる月の終わりまで（日本時間。now がそれを過ぎたら消す）。
-- 生まれた年月を書き写す前に退会した分は、従来どおり最後の完了した取引（なければ最後の宣言）が cutoff より前なら消す。
DELETE FROM minor_purchase_declarations d
WHERE d.account_deleted_at IS NOT NULL
  AND CASE WHEN d.birth_month IS NOT NULL THEN
        ((d.birth_month + make_interval(years => sqlc.arg(keep_until_age)::int, months => 1))::timestamp AT TIME ZONE 'Asia/Tokyo')
          <= sqlc.arg(now)::timestamptz
      ELSE
        COALESCE(d.last_transaction_at,
          (SELECT max(x.declared_at) FROM minor_purchase_declarations x WHERE x.minor_id = d.minor_id))
          < sqlc.arg(cutoff)::timestamptz
      END;

-- name: SummarizeMinorSelfPayRefunds :one
-- 18歳未満の本人が自分で払った動画添削・追加相談のうち、[since, until) に返金が済んだものの件数と金額。
-- admin_* は、そのうち管理画面の返金 API（captured_payment_refunds の origin = 'admin'）で返金したもの。
-- 期限切れなどの自動の返金も review_* / consultation_* に含む。
WITH refunds AS (
    -- 一部返金（partially_refunded）は1件として、金額は返金済みの累計（refunded_yen）で数える（本体 #1097）。
    -- 一部返金の日時は、その支払いで最後に成功した返金の日時。
    SELECT 'review'::text AS source, p.id,
           CASE WHEN p.status = 'refunded' THEN p.amount_yen ELSE p.refunded_yen END AS amount_yen,
           CASE WHEN p.status = 'refunded' THEN p.refunded_at ELSE (SELECT max(f.succeeded_at) FROM captured_payment_refunds f WHERE f.source = 'review' AND f.payment_id = p.id AND f.status = 'succeeded') END AS refunded_at
    FROM review_payments p
    WHERE p.minor AND (p.status = 'refunded' OR (p.status = 'partially_refunded' AND p.refunded_yen > 0))
    UNION ALL
    SELECT 'consultation'::text, c.id,
           CASE WHEN c.payment_state = 'refunded' THEN c.price_yen ELSE c.refunded_yen END,
           CASE WHEN c.payment_state = 'refunded' THEN c.updated_at ELSE (SELECT max(f.succeeded_at) FROM captured_payment_refunds f WHERE f.source = 'consultation' AND f.payment_id = c.id AND f.status = 'succeeded') END
    FROM coaching_consultations c
    WHERE c.minor AND c.contract_id IS NULL AND c.funding = 'cash' AND (c.payment_state = 'refunded' OR (c.payment_state = 'partially_refunded' AND c.refunded_yen > 0))
)
SELECT
    count(*) FILTER (WHERE r.source = 'review')::bigint AS review_count,
    COALESCE(sum(r.amount_yen) FILTER (WHERE r.source = 'review'), 0)::bigint AS review_amount_yen,
    count(*) FILTER (WHERE r.source = 'consultation')::bigint AS consultation_count,
    COALESCE(sum(r.amount_yen) FILTER (WHERE r.source = 'consultation'), 0)::bigint AS consultation_amount_yen,
    count(cr.id)::bigint AS admin_count,
    COALESCE(sum(cr.amount_yen), 0)::bigint AS admin_amount_yen
FROM refunds r
LEFT JOIN captured_payment_refunds cr
    ON cr.source = r.source AND cr.payment_id = r.id AND cr.origin = 'admin' AND cr.status = 'succeeded'
WHERE r.refunded_at >= sqlc.arg(since)::timestamptz AND r.refunded_at < sqlc.arg(until)::timestamptz;

-- name: SumMonthlyCoachingSpend :one
-- 保護者同意のある未成年の月額上限判定に使う、当月（日本時間）の申込み支払いの合計。
SELECT COALESCE(sum(x.amount),0)::bigint FROM (
 SELECT (amount_yen-refunded_yen)::bigint AS amount FROM review_payments WHERE payer_id = sqlc.arg(owner_id)::uuid
 AND request_id IS DISTINCT FROM sqlc.arg(exclude_review_id)::uuid
 AND created_at >= date_trunc('month',now() AT TIME ZONE 'Asia/Tokyo') AT TIME ZONE 'Asia/Tokyo'
 AND (status IN ('authorized','captured','partially_refunded','refund_pending') OR (status='pending' AND session_expires_at>now()))
 UNION ALL
 SELECT (pay.amount_yen-pay.refunded_yen)::bigint FROM coaching_payments pay JOIN coaching_contracts ct ON ct.id=pay.contract_id
 WHERE ct.requester_id = sqlc.arg(owner_id)::uuid AND ct.id IS DISTINCT FROM sqlc.arg(exclude_contract_id)::uuid
 AND pay.created_at >= date_trunc('month',now() AT TIME ZONE 'Asia/Tokyo') AT TIME ZONE 'Asia/Tokyo'
 AND (pay.status IN ('paid','partially_refunded') OR (pay.status='pending' AND pay.session_expires_at>now()))
 UNION ALL
 SELECT (c.price_yen-c.refunded_yen)::bigint FROM coaching_consultations c WHERE c.requester_id=sqlc.arg(owner_id)::uuid
 AND c.funding='cash' AND c.id IS DISTINCT FROM sqlc.arg(exclude_consultation_id)::uuid
 AND COALESCE(c.paid_at,c.updated_at)>=date_trunc('month',now() AT TIME ZONE 'Asia/Tokyo') AT TIME ZONE 'Asia/Tokyo'
 AND (c.payment_state IN ('paid','partially_refunded','refund_pending') OR (c.status='awaiting_payment' AND c.expires_at>now() AND (c.session_expires_at IS NULL OR c.session_expires_at>now())))
) x;

-- name: ClearExpiredGuardianEmails :execrows
-- 在籍中は現在のプロフィール、退会後は退会時に保存した生年月を使う。宣言自体は変更しない。
WITH contacts AS (
    SELECT d.id, COALESCE(d.birth_month, p.birth_month, make_date(p.birth_year::int,12,1)) AS born,
           COALESCE(d.last_transaction_at,d.declared_at) AS fallback
    FROM minor_purchase_declarations d LEFT JOIN profiles p ON p.id=d.minor_id
    WHERE d.guardian_email IS NOT NULL
)
UPDATE minor_purchase_declarations d SET guardian_email=NULL
FROM contacts c WHERE c.id=d.id AND COALESCE(
    (c.born + interval '23 years 1 month') AT TIME ZONE 'Asia/Tokyo',
    c.fallback + interval '5 years'
) <= sqlc.arg(as_of)::timestamptz;

-- name: ConfirmGuardianPurchase :exec
-- 同じ決済画面を再利用した場合は、成立時点の最後の宣言だけを通知対象にする。
UPDATE minor_purchase_declarations SET guardian_purchased_at=now(), guardian_coach_name=sqlc.arg(coach)::text
WHERE id=(SELECT d.id FROM minor_purchase_declarations d
          WHERE d.guardian_payment_id=sqlc.arg(payment)::uuid
          ORDER BY d.declared_at DESC, d.id DESC LIMIT 1);

-- name: GuardianPurchaseByPayment :one
SELECT id, ref_id, guardian_email::text AS email, guardian_purchased_at, guardian_coach_name, guardian_sent_at, amount_yen
FROM minor_purchase_declarations WHERE guardian_payment_id=$1 AND guardian_purchased_at IS NOT NULL AND guardian_email IS NOT NULL;

-- name: MarkGuardianPurchaseSent :exec
UPDATE minor_purchase_declarations SET guardian_sent_at=now() WHERE id=$1;
