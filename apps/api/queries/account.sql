-- name: ReleaseCommentThreadsForUser :exec
UPDATE comments
SET parent_id = NULL
WHERE parent_id IN (
    SELECT c.id
    FROM comments c
    WHERE c.author_id = sqlc.arg('user_id')
       OR c.post_id IN (SELECT id FROM posts WHERE author_id = sqlc.arg('user_id'))
);

-- name: ReleaseCommentReplyTosForUser :exec
UPDATE comments
SET reply_to_id = NULL
WHERE reply_to_id IN (
    SELECT c.id
    FROM comments c
    WHERE c.author_id = sqlc.arg('user_id')
       OR c.post_id IN (SELECT id FROM posts WHERE author_id = sqlc.arg('user_id'))
);

-- name: DecrementCommentCountsForUser :exec
UPDATE posts AS p
SET comment_count = GREATEST(p.comment_count - removed.n, 0),
    updated_at = now()
FROM (
    SELECT post_id, count(*)::int AS n
    FROM comments
    WHERE author_id = sqlc.arg('user_id')
      AND deleted_at IS NULL
    GROUP BY post_id
) AS removed
WHERE p.id = removed.post_id
  AND p.author_id <> sqlc.arg('user_id');

-- name: DecrementLikeCountsForUser :exec
UPDATE posts AS p
SET like_count = GREATEST(p.like_count - 1, 0),
    updated_at = now()
WHERE p.id IN (
    SELECT post_id FROM post_likes WHERE user_id = sqlc.arg('user_id')
)
  AND p.author_id <> sqlc.arg('user_id');

-- name: DeletePracticeRatingsForUser :exec
DELETE FROM practice_ratings
WHERE rater_id = sqlc.arg('user_id')
   OR ratee_id = sqlc.arg('user_id');

-- name: DeletePracticeApplicationsForUser :exec
DELETE FROM practice_applications
WHERE user_id = sqlc.arg('user_id');

-- name: KeepOpenReportsOnWithdraw :exec
-- 退会した人の未解決（open）の通報は、申告者IDだけ外して運営の対応が終わるまで残す（穴調査 6-5）。
UPDATE reports SET reporter_id = NULL
WHERE reporter_id = sqlc.arg('user_id')::uuid AND status = 'open';

-- name: DeleteReportsForUser :exec
-- 対応済みの通報は退会で消す（未解決は KeepOpenReportsOnWithdraw で先に申告者IDを外している）。
DELETE FROM reports
WHERE reporter_id = sqlc.arg('user_id')::uuid;

-- name: DeleteCommentsForUser :exec
DELETE FROM comments
WHERE author_id = sqlc.arg('user_id');

-- name: DeletePostsForUser :exec
DELETE FROM posts
WHERE author_id = sqlc.arg('user_id');

-- name: RememberDeletedAccount :exec
INSERT INTO deleted_accounts (id) VALUES (sqlc.arg('user_id'))
ON CONFLICT (id) DO NOTHING;

-- name: RememberWithdrawnCoachPayoutIdentity :exec
-- 退会するコーチの報酬・送金（支払い済みを含む）に、元のコーチの ID と表示名・登録国のスナップショットを写す（本体 #2406）。
-- コーチ行と profiles が消えると coach_id が外れ（ON DELETE SET NULL）、誰の分か分からなくなるため、
-- DeleteCoachProfileForUser より前に実行する。送金先の詳細（口座等）は写さない。コーチでない人では何もしない。
WITH c AS (
    SELECT profile_id, NULLIF(name, '') AS name, country_code FROM coach_profiles WHERE profile_id = sqlc.arg('user_id')
), earnings AS (
    UPDATE coach_earnings e
    SET former_coach_id = c.profile_id, former_coach_name = c.name, former_coach_country = c.country_code
    FROM c WHERE e.coach_id = c.profile_id
    RETURNING e.id
)
UPDATE coach_payouts p
SET former_coach_id = c.profile_id, former_coach_name = c.name, former_coach_country = c.country_code
FROM c WHERE p.coach_id = c.profile_id;

-- name: DeleteProfileResidenceForUser :exec
-- 退会で居住国・州の申告を消す（#2349）。申告は登録・購入時点の適格判定にだけ使い、
-- 取引時点の値は order_records・commerce_us_checkouts・age_assessments の declared_* に写してあるので、
-- 退会後に残す目的がない。profiles への FK は付けられない（登録フックが profiles 作成前に書く）ため、
-- 退会のトランザクションで明示的に消す。
DELETE FROM profile_residences WHERE user_id = sqlc.arg('user_id')::uuid;

-- name: RetireCoachProfileForWithdraw :exec
-- 退会の削除順の修正（#730）。契約の先行削除の前に、コーチの status を終了側へ
-- 1回だけ動かし、契約がまだある状態で identity_retirement_status トリガーに
-- identity_boundary.mark_retired を実行させ、終了済み契約の updated_at を
-- retirement.last_transaction_at の起算に含める。
-- status と on_duty=false は同じ UPDATE で書く（coach_profiles_on_duty_check
-- 回避。WithdrawCoach／SuspendCoach／EndSuspendedCoach と同じ形）。
-- photo_public_id には触れない（guard_retired_media を発火させない）。
-- 同じ更新で identity_coach_change が epoch を付け替えるが、同一トランザクション内の
-- 中間状態で、直後の DeleteCoachProfileForUser で coach_epochs 行ごと消えるため無害。
-- approved／pending へは戻さない（retirement 行を消す分岐を踏まない）。
-- reviewed_at は pending の行では空で、そのまま withdrawn へ動かすと
-- coach_profiles_check（status='pending' OR reviewed_at IS NOT NULL）に
-- 違反する。WithdrawCoach と同じく COALESCE で埋める（行は同一
-- トランザクション内で直後に削除されるため、値自体は残らない）。
UPDATE coach_profiles
SET status = CASE status
    WHEN 'approved' THEN 'withdrawn'
    WHEN 'pending' THEN 'withdrawn'
    WHEN 'suspended' THEN 'withdrawn'
    WHEN 'withdrawn' THEN 'ended'
    WHEN 'rejected' THEN 'ended'
    WHEN 'ended' THEN 'withdrawn'
    ELSE status
END,
    on_duty = false,
    reviewed_at = COALESCE(reviewed_at, now()),
    updated_at = now()
WHERE profile_id = sqlc.arg('user_id');

-- name: DeleteCoachingContractsForCoach :exec
-- 退会の削除順の修正（#730）。coach_profiles を消す前に、そのコーチの契約を先に消す。
-- 契約は DeleteProfile 時の coach_id の ON DELETE CASCADE でも消えるもの（最終状態は同じ）。
-- 先に消す理由：coach_profiles 削除からの coaching_plans の CASCADE 削除の途中で、
-- coaching_contracts.plan_id の ON DELETE RESTRICT に当たり 23503 になるため。
-- 契約にぶら下がる明細・同意・通報・精算記録は、契約側の CASCADE／SET NULL に従う
-- （精算記録4表と coaching_payments は #729 で SET NULL のまま残る）。
DELETE FROM coaching_contracts
WHERE coach_id = sqlc.arg('user_id');

-- name: DeleteCoachProfileForUser :exec
-- 退会でコーチ行を確実に消す。coach_profiles.profile_id は profiles(id) への
-- ON DELETE CASCADE でもあるが、CASCADE 任せにせず DeleteProfile の直前で明示的に消す。
DELETE FROM coach_profiles
WHERE profile_id = sqlc.arg('user_id');

-- name: DeleteProfile :exec
DELETE FROM profiles
WHERE id = sqlc.arg('user_id');

-- name: WithdrawBlockers :one
-- 退会すると契約とやりとりが消えるので、進行中のパーソナル指導と、
-- 自分の契約のやりとりへの未解決の通報があるあいだは退会させない。
SELECT
    EXISTS (
        SELECT 1 FROM coaching_contracts ct
        WHERE (ct.coach_id = sqlc.arg('user_id') OR ct.requester_id = sqlc.arg('user_id'))
          AND (ct.status IN ('applied', 'accepted', 'active', 'suspended') OR (ct.fulfillment_version=1 AND ct.fulfillment_state<>'settled' AND ct.status IN ('ended','refunded')))
    )::boolean AS open_contract,
    EXISTS (
        SELECT 1 FROM reports rp
        JOIN coaching_messages m ON m.id = rp.target_id
        JOIN coaching_contracts ct ON ct.id = m.contract_id
        WHERE rp.target_type = 'coaching_message'
          AND rp.status = 'open'
          AND (ct.coach_id = sqlc.arg('user_id') OR ct.requester_id = sqlc.arg('user_id'))
    )::boolean AS open_report,
    -- 依頼は退会で消え、依頼が消えた支払いは tick が返金する。確定していない支払いがあるあいだは退会させない。
    -- 確定済み（返却された依頼の captured）だけになれば退会できる。
    EXISTS (
        SELECT 1 FROM review_payments pay
        LEFT JOIN review_requests r ON r.id = pay.request_id
        WHERE pay.payer_id = sqlc.arg('user_id')
          AND pay.status IN ('authorized', 'captured', 'partially_refunded', 'refund_pending')
          AND (pay.status IN ('authorized','refund_pending') OR r.id IS NULL OR r.returned_at IS NULL)
    )::boolean AS open_review_payment,
    -- コーチとして割り当てられた対応中の依頼は、退会で担当不在になるので、返却・終了まで退会させない。
    -- 支払い種別（カード／PayPay）を問わず、review_requests の状態だけで見る（CoachWithdrawBlockers の open_review と同じ条件）。
    EXISTS (
        SELECT 1 FROM review_requests r
        WHERE r.coach_id = sqlc.arg('user_id')
          AND r.status IN ('in_review', 'needs_info', 'clarifying')
    )::boolean AS open_review,
    -- 返却したのに代金の確定（capture）が Stripe の失敗で済んでいない、自分が担当の依頼（B-3）。退会で coach_id が外れると、
    -- あとで capture できても InsertReviewEarnings（coach_id IS NOT NULL）が報酬を作れず、依頼者も退会すると
    -- 確定済みでリンクのない支払い（review_payment_settled_unlinked）が残る。確定して報酬が記録されるか、仮押さえが
    -- 取り消し・失効（canceled）で終わるまで退会させない。依頼者側は open_review_payment が authorized で既に止めている。
    EXISTS (
        SELECT 1 FROM review_requests r
        JOIN review_payments pay ON pay.request_id = r.id
        WHERE r.coach_id = sqlc.arg('user_id')
          AND r.returned_at IS NOT NULL
          AND pay.status = 'authorized'
    )::boolean AS returned_review_uncaptured,
    -- 支払い画面を開いたままの USD 注文（本体 #1989）。退会後に支払うと提供も返金もされない注文が残るので、
    -- 支払い画面の有効期限（最大約30分）が過ぎるまで退会させない。期限切れ・支払い済み・閉じたものは止めない。
    EXISTS (
        SELECT 1 FROM commerce_us_checkouts c
        JOIN commerce_orders o ON o.order_id = c.order_id
        WHERE o.user_id = sqlc.arg('user_id')
          AND o.paid_at IS NULL AND c.closed_at IS NULL AND c.stripe_expires_at > now()
    )::boolean AS open_usd_checkout,
    -- 支払い済みで、まだ提供完了・返金・取消しで終わっていない USD 注文（#2156）。依頼は退会で消えるので、
    -- JPY の open_review_payment と同じく回答前の申込みがあるあいだは退会させない。
    -- 終わった注文（提供完了・terminal・返金済み canceled_refunded）だけなら止めない。
    EXISTS (
        SELECT 1 FROM commerce_orders o
        WHERE o.user_id = sqlc.arg('user_id')
          AND o.paid_at IS NOT NULL AND o.provision_completed_at IS NULL
          AND o.state NOT IN ('terminal', 'canceled_refunded')
    )::boolean AS open_usd_order,
    -- 支払い画面を開いたままの円の依頼（スタンダード・プレミアム、#2345）。退会で依頼は消えるが支払い画面は閉じないので、
    -- 退会後に支払うと親のない仮押さえが残る。USD の open_usd_checkout と同じく、画面の有効期限（最大約30分）が
    -- 過ぎるまで退会させない。session_expires_at は NOT NULL（000060）。期限切れの画面では支払えないので止めない。
    EXISTS (
        SELECT 1 FROM review_payments pay
        WHERE pay.payer_id = sqlc.arg('user_id')
          AND pay.status = 'pending' AND pay.session_expires_at > now()
    )::boolean AS open_review_checkout,
    -- 未解決の異議の申立て（チャージバック、本体 #2344）がある支払いの支払者は退会させない。依頼・回答・動画は証拠なので、
    -- 退会で消させない。未解決の判定は HasOpenFraudDisputeForOrder と同じ状態の組（won・lost・warning_closed などは解決済み）。
    -- 支払いと利用者は、添削の支払い（払った人・依頼者）、追加相談、サポート契約の支払い（依頼者・コーチ。退会で契約ごと消える）、
    -- 取引記録（USD 注文）で結ぶ（HasLostChargeback と同じ結び方）。コーチの添削の依頼は退会しても消えないので、ここでは止めない。
    EXISTS (
        SELECT 1 FROM fraud_disputes d
        WHERE d.status IN ('warning_needs_response', 'warning_under_review', 'needs_response', 'under_review')
          AND (
            EXISTS (SELECT 1 FROM review_payments p LEFT JOIN review_requests r ON r.id = p.request_id
                    WHERE p.payment_intent_id = d.payment_intent_id
                      AND (p.payer_id = sqlc.arg('user_id') OR r.requester_id = sqlc.arg('user_id')))
            OR EXISTS (SELECT 1 FROM coaching_consultations c
                       WHERE c.payment_intent_id = d.payment_intent_id AND c.requester_id = sqlc.arg('user_id'))
            OR EXISTS (SELECT 1 FROM coaching_payments p JOIN coaching_contracts ct ON ct.id = p.contract_id
                       WHERE p.payment_intent_id = d.payment_intent_id
                         AND (ct.requester_id = sqlc.arg('user_id') OR ct.coach_id = sqlc.arg('user_id')))
            OR EXISTS (SELECT 1 FROM coaching_consultations c JOIN coaching_contracts ct ON ct.id = c.contract_id
                       WHERE c.payment_intent_id = d.payment_intent_id AND ct.coach_id = sqlc.arg('user_id'))
            OR EXISTS (SELECT 1 FROM order_records o
                       WHERE o.user_id = sqlc.arg('user_id')
                         AND (o.payment_id = d.payment_intent_id OR o.order_id = d.order_id))
          )
    )::boolean AS open_dispute,
    -- 保全ホールド（retention_hold_at、異議の自動ホールドと運営の手動ホールド）が立った自分の依頼・契約は、
    -- 退会で消えると保全の意味がなくなるので、ホールドが外れるまで退会させない（本体 #2344）。
    -- 依頼は選手の退会で消える（コーチの退会では担当が外れるだけで残る）ので依頼者側だけ。契約はどちらの退会でも消えるので両方。
    (EXISTS (
        SELECT 1 FROM review_requests r
        WHERE r.requester_id = sqlc.arg('user_id') AND r.retention_hold_at IS NOT NULL
    ) OR EXISTS (
        SELECT 1 FROM coaching_contracts ct
        WHERE (ct.requester_id = sqlc.arg('user_id') OR ct.coach_id = sqlc.arg('user_id'))
          AND ct.retention_hold_at IS NOT NULL
    ))::boolean AS retention_hold;

-- name: CopyReviewPaymentDeliverySummaries :exec
-- 退会で依頼行が消える（選手）・担当が外れる（コーチ）前に、確定済み（capture 済み）の円の支払いへ納品要約を写す（本体 #2344）。
-- 写すのは元の依頼 ID・区分・申込み/返却/開封の時刻・コーチ ID だけ。既に写っていれば上書きせず、空いている項目だけ補う。
INSERT INTO withdraw_delivery_summaries (review_payment_id, request_id, product, requested_at, delivered_at, athlete_opened_at, coach_id)
SELECT p.id, r.id, r.plan, r.created_at, r.returned_at, r.athlete_opened_at, r.coach_id
FROM review_payments p
JOIN review_requests r ON r.id = p.request_id
WHERE (r.requester_id = sqlc.arg('user_id') OR r.coach_id = sqlc.arg('user_id'))
  AND p.captured_at IS NOT NULL
ON CONFLICT (review_payment_id) DO UPDATE SET
    delivered_at = COALESCE(withdraw_delivery_summaries.delivered_at, EXCLUDED.delivered_at),
    athlete_opened_at = COALESCE(withdraw_delivery_summaries.athlete_opened_at, EXCLUDED.athlete_opened_at),
    coach_id = COALESCE(withdraw_delivery_summaries.coach_id, EXCLUDED.coach_id);

-- name: CopyOrderDeliverySummaries :exec
-- 米国（USD）の注文は取引記録（order_records、注文 ID＝依頼 ID）が退会後も残るので、同じ要約をそちらへ写す（本体 #2344）。
INSERT INTO withdraw_delivery_summaries (order_id, request_id, product, requested_at, delivered_at, athlete_opened_at, coach_id)
SELECT o.order_id, r.id, r.plan, r.created_at, r.returned_at, r.athlete_opened_at, r.coach_id
FROM order_records o
JOIN review_requests r ON r.id::text = o.order_id
WHERE (r.requester_id = sqlc.arg('user_id') OR r.coach_id = sqlc.arg('user_id'))
  AND o.payment_id IS NOT NULL
ON CONFLICT (order_id) DO UPDATE SET
    delivered_at = COALESCE(withdraw_delivery_summaries.delivered_at, EXCLUDED.delivered_at),
    athlete_opened_at = COALESCE(withdraw_delivery_summaries.athlete_opened_at, EXCLUDED.athlete_opened_at),
    coach_id = COALESCE(withdraw_delivery_summaries.coach_id, EXCLUDED.coach_id);

-- name: ListAccountMedia :many
-- 退会で消える行が使っている Cloudinary の写真・動画。resource は image / video / coaching（非公開の添削動画）/ annotation（非公開の注釈写真）。
SELECT 'image'::text AS resource, p.cloudinary_public_id::text AS public_id
FROM posts p WHERE p.author_id = sqlc.arg('user_id') AND p.kind IN ('text', 'instagram') AND p.cloudinary_public_id IS NOT NULL
UNION ALL
SELECT 'video'::text, p.cloudinary_public_id::text
FROM posts p WHERE p.author_id = sqlc.arg('user_id') AND p.kind = 'video' AND p.cloudinary_public_id IS NOT NULL
UNION ALL
SELECT 'image'::text, rp.cloudinary_public_id
FROM recruitment_photos rp JOIN posts p ON p.id = rp.post_id WHERE p.author_id = sqlc.arg('user_id')
UNION ALL
SELECT 'image'::text, cp.photo_public_id::text
FROM coach_profiles cp WHERE cp.profile_id = sqlc.arg('user_id') AND cp.photo_public_id IS NOT NULL
UNION ALL
SELECT 'image'::text, unnest(cp.profile_photo_public_ids)
FROM coach_profiles cp WHERE cp.profile_id = sqlc.arg('user_id')
UNION ALL
SELECT 'image'::text, cp.proof_image_public_id::text
FROM coach_profiles cp WHERE cp.profile_id = sqlc.arg('user_id') AND cp.proof_image_public_id IS NOT NULL
UNION ALL
SELECT 'coaching'::text, m.video_public_id::text
FROM coaching_messages m JOIN coaching_contracts c ON c.id = m.contract_id
WHERE (c.requester_id = sqlc.arg('user_id') OR c.coach_id = sqlc.arg('user_id')) AND m.video_public_id IS NOT NULL
UNION ALL
-- 残る回答・見本との共有は、行削除後に queueWithdrawnMedia が一括で確認する。
SELECT 'coaching'::text, rs.demo_video_public_id::text
FROM review_responses rs JOIN review_requests r ON r.id = rs.request_id
WHERE r.requester_id = sqlc.arg('user_id') AND rs.demo_video_public_id IS NOT NULL
UNION ALL
SELECT 'coaching'::text, r.video_public_id
FROM review_requests r WHERE r.requester_id = sqlc.arg('user_id') AND r.video_public_id IS NOT NULL
UNION ALL
-- 注釈写真（本体 #2052）。依頼と一緒に行が消えるので、選手の退会で消す。
SELECT 'annotation'::text, ap.public_id
FROM review_annotation_photos ap JOIN review_requests r ON r.id = ap.request_id WHERE r.requester_id = sqlc.arg('user_id')
UNION ALL
-- プレミアムの動画（本体 #1053）。依頼と一緒に消えるので、依頼の動画と同じく退会で消す。
SELECT 'coaching'::text, v.video_public_id
FROM review_request_videos v JOIN review_requests r ON r.id = v.request_id WHERE r.requester_id = sqlc.arg('user_id')
UNION
-- コーチ詳細の見本動画（本体 #1086）。申請ごとコーチと一緒に消えるので消す。ただし同じ動画を回答の見本動画にも使っていて、
-- その回答が残る（選手の依頼は消えない）ときは消さない。
SELECT 'coaching'::text, v.video_public_id
FROM coach_offer_application_videos v JOIN coach_offer_applications a ON a.id = v.application_id
WHERE a.coach_id = sqlc.arg('user_id')
  AND NOT EXISTS (SELECT 1 FROM review_responses rs WHERE rs.demo_video_public_id = v.video_public_id);

-- name: DeleteAccountTranslationItems :exec
-- 退会で元の行も消えるものだけを対象とする。相談と退会コーチの回答は保持する。
DELETE FROM coaching_translation_items t
WHERE (t.ref_type = 'review' AND t.ref_id IN (
    SELECT r.id FROM review_requests r WHERE r.requester_id = sqlc.arg(user_id)
)) OR (t.ref_type = 'message' AND t.ref_id IN (
    SELECT m.id FROM coaching_messages m JOIN coaching_contracts c ON c.id = m.contract_id
    WHERE c.coach_id = sqlc.arg(user_id) OR c.requester_id = sqlc.arg(user_id)
));

-- 退会したコーチの名前・登録国のスナップショット（#2406 で報酬・送金の行に写したもの）の保存期限（差分監査 2026-12-25 D-1）。
-- プライバシーポリシー第10条の精算記録の保存期間に合わせ、作成した年の8年後の3月16日（翌年3月16日から数えて7年、
-- 日本時間の 00:00）を過ぎたら名前と登録国だけを消す。金額・日付と元のコーチの ID（former_coach_id）は会計と
-- 人別の精算のために残す（ID だけではアカウントが消えているので個人に結びつかない）。報酬は確定日、送金は支払日（なければ作成日）で数える。

-- name: ClearExpiredWithdrawnCoachEarningSnapshots :execrows
UPDATE coach_earnings
SET former_coach_name = NULL, former_coach_country = NULL
WHERE coach_id IS NULL
  AND (former_coach_name IS NOT NULL OR former_coach_country IS NOT NULL)
  AND (make_date(extract(year FROM confirmed_at AT TIME ZONE 'Asia/Tokyo')::int + 8, 3, 16)::timestamp AT TIME ZONE 'Asia/Tokyo') <= sqlc.arg(now)::timestamptz;

-- name: ClearExpiredWithdrawnCoachPayoutSnapshots :execrows
UPDATE coach_payouts
SET former_coach_name = NULL, former_coach_country = NULL
WHERE coach_id IS NULL
  AND (former_coach_name IS NOT NULL OR former_coach_country IS NOT NULL)
  AND (make_date(extract(year FROM COALESCE(paid_at, created_at) AT TIME ZONE 'Asia/Tokyo')::int + 8, 3, 16)::timestamp AT TIME ZONE 'Asia/Tokyo') <= sqlc.arg(now)::timestamptz;
