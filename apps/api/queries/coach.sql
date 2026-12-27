-- name: GetCoachProfile :one
SELECT * FROM coach_profiles
WHERE profile_id = $1;

-- name: SubmitCoachApplication :one
-- 審査待ちのうちは書き直せる。却下されたら・自分でやめたら出し直せて、また審査待ちに戻る。
-- 承認済み・停止中は変えられない（行が返らない）。
INSERT INTO coach_profiles (profile_id, tier, events, best_record, best_record_display, achievements, years, sns_urls, hitokoto, name)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT (profile_id) DO UPDATE
SET tier = EXCLUDED.tier,
    events = EXCLUDED.events,
    best_record = EXCLUDED.best_record,
    best_record_display = EXCLUDED.best_record_display,
    achievements = EXCLUDED.achievements,
    years = EXCLUDED.years,
    sns_urls = EXCLUDED.sns_urls,
    hitokoto = EXCLUDED.hitokoto,
    name = COALESCE(NULLIF(EXCLUDED.name, ''), coach_profiles.name),
    status = 'pending',
    applied_at = now(),
    reviewed_at = NULL,
    updated_at = now()
WHERE coach_profiles.status IN ('pending', 'rejected', 'withdrawn')
RETURNING *;

-- name: CountCoachApplications :one
SELECT count(*) FROM coach_profiles
WHERE status = $1;

-- name: ListCoachApplications :many
SELECT
    c.profile_id,
    c.tier,
    c.events,
    c.best_record,
    c.best_record_display,
    c.is_featured,
    c.featured_order,
    c.achievements,
    c.years,
    c.sns_urls,
    c.hitokoto,
    c.status,
    c.applied_at,
    c.reviewed_at,
    COALESCE(c.name, '')::text AS name,
    c.photo_public_id,
    -- 証拠リンク・証拠画像（本体 #1413）。運営が管理画面で現在の値を見るために返す。
    c.proof_url,
    c.proof_image_public_id,
    -- コーチが選んだ写真（最大4枚、本体 #1456）。運営が管理画面で現在の写真を見て設定するために返す。
    c.profile_photo_public_ids,
    (c.stripe_account_id IS NOT NULL)::boolean AS stripe_linked,
    c.payouts_enabled,
    c.country_code,
    -- 名前のカタカナ読み（本体 #1888）。運営が管理画面で現在の値を見るために返す。
    c.name_kana,
    -- 受付の実効表示（本体 #2101）。on_duty と is_test を運営画面へ返し、accepting はハンドラで算出する。
    c.on_duty,
    c.is_test,
    r.rating_count,
    r.rating_average
FROM coach_profiles c
CROSS JOIN LATERAL (
    -- 打診の順番から外す判定に使う★（運営が戻したあとのものだけ）。
    SELECT count(rt.stars)::int AS rating_count, coalesce(avg(rt.stars), 0)::float8 AS rating_average
    FROM review_ratings rt
    JOIN review_responses rs ON rs.request_id = rt.request_id
    WHERE rs.coach_id = c.profile_id
      AND rt.rated_at > coalesce(c.rating_reset_at, '-infinity')
) r
WHERE c.status = $1
ORDER BY c.applied_at ASC
LIMIT $2 OFFSET $3;

-- name: ReviewCoachApplication :one
-- 審査待ちのものだけ承認・却下できる。顔写真がないと承認できない。
-- 承認の時点で有効なスタンダード価格があるコーチだけ、受付中で始める（本体 #1388）。却下では受付を変えない。
UPDATE coach_profiles
SET status = sqlc.arg(status),
    on_duty = CASE
        WHEN sqlc.arg(status)::text = 'approved' THEN EXISTS (
            SELECT 1 FROM coach_prices p WHERE p.coach_id = coach_profiles.profile_id AND p.plan = 'standard'
        )
        ELSE coach_profiles.on_duty
    END,
    reviewed_at = now(),
    updated_at = now()
WHERE profile_id = sqlc.arg(profile_id)
  AND status = 'pending'
  AND (sqlc.arg(status)::text <> 'approved' OR photo_public_id IS NOT NULL)
RETURNING *;

-- name: ResetCoachRating :one
-- 評価で順番から外れたコーチを戻す。これより前の★は数えなくなる。
UPDATE coach_profiles
SET rating_reset_at = now(),
    updated_at = now()
WHERE profile_id = $1
  AND status = 'approved'
RETURNING *;

-- name: SuspendCoach :one
-- 運営が承認済みのコーチを止める。受付も止める。コーチの機能は毎回 status を見るので、次の操作から使えなくなる。
UPDATE coach_profiles
SET status = 'suspended',
    on_duty = false,
    updated_at = now()
WHERE profile_id = $1
  AND status = 'approved'
RETURNING *;

-- name: ResumeCoach :one
-- 運営が止めたコーチを承認済みに戻す。受付はコーチが自分で入れ直す。
UPDATE coach_profiles
SET status = 'approved',
    updated_at = now()
WHERE profile_id = $1
  AND status = 'suspended'
RETURNING *;

-- name: EndSuspendedCoach :one
-- 運営が止めていたコーチを、戻さないまま登録を終えた状態にする。止めている間に留保していた報酬は消さず、
-- 承認済みでなくなったので次の月次送金で残りをまとめて送る（最終精算）。本人確認は運営の手順で先に済ませる。
UPDATE coach_profiles
SET status = 'ended',
    on_duty = false,
    updated_at = now()
WHERE profile_id = $1
  AND status = 'suspended'
RETURNING *;

-- name: RecordCoachRegistrationEnding :exec
INSERT INTO coach_registration_endings (coach_id, ended_by)
VALUES (sqlc.arg(coach_id), sqlc.arg(ended_by));

-- name: ListPublicCoaches :many
-- 依頼する前に見られるコーチ一覧。承認されたコーチだけ。★はこれまでの全部(添削とパーソナル指導)。
-- 受け取り口座の登録は表示の条件にしない (本体 #1895)。国内コーチも口座未登録で表示し、
-- 受付・購入の可否は指名候補と payoutsReady のゲートで別に判定する。
-- 有効価格の有無による公開表示の絞り込みは handler 側 (publicCoaches / listFeaturedCoaches) が行う。
SELECT
    c.profile_id,
    COALESCE(NULLIF(c.name, ''), 'コーチ')::text AS name,
    c.photo_public_id,
    c.tier,
    c.events,
    c.best_record,
    c.best_record_display,
    c.achievements,
    c.years,
    c.sns_urls,
    c.hitokoto,
    c.service_types,
    -- 1回プランの受付状態と、国旗に使う国（本体 #932）。
    c.on_duty,
    c.country_code,
    -- 名前のカタカナ読み（本体 #1888）。運営だけが設定し、名前の下に出す。
    c.name_kana,
    r.rating_count,
    r.rating_average,
    -- 買い手側の「本人確認済み」表示の判定に使う（本体 #1155）。
    c.stripe_account_id,
    c.payouts_enabled,
    c.wise_identity_verified_at,
    -- 特集ページの証拠リンク・証拠画像（運営のみ設定）とコーチが選んだ写真（本体 #1413）。
    c.proof_url,
    c.proof_image_public_id,
    c.profile_photo_public_ids,
    -- 容量満杯表示 (A15)。上限未設定 (NULL) は満杯にならない。
    c.capacity_limit,
    (SELECT count(*) FROM review_requests rr
     WHERE rr.coach_id = c.profile_id
       AND rr.status IN ('offered', 'in_review', 'clarifying', 'needs_info'))::int AS active_singles
FROM coach_profiles c
CROSS JOIN LATERAL (
    -- 添削の★とパーソナル指導の★を合わせて数える。打診の順番から外す判定(SelectReviewCoach など)は添削の★だけを使う。
    SELECT count(x.stars)::int AS rating_count, coalesce(avg(x.stars), 0)::float8 AS rating_average
    FROM (
        SELECT rt.stars
        FROM review_ratings rt
        JOIN review_responses rs ON rs.request_id = rt.request_id
        WHERE rs.coach_id = c.profile_id
        UNION ALL
        SELECT cr.stars
        FROM coaching_contract_ratings cr
        JOIN coaching_contracts ct ON ct.id = cr.contract_id
        WHERE ct.coach_id = c.profile_id
    ) x
) r
WHERE c.status = 'approved'
  -- テスト用コーチは公開一覧・詳細に出さない（本体 #2101）。申込みは運営だけが指名候補から試せる。
  AND NOT c.is_test
  AND (sqlc.narg(profile_id)::uuid IS NULL OR c.profile_id = sqlc.narg(profile_id))
ORDER BY c.tier, c.reviewed_at, c.profile_id;

-- name: SetCoachCountry :one
-- 運営がコーチの国を設定する（本体 #932）。状態は問わない。コーチ本人には変更手段を作らない。
UPDATE coach_profiles
SET country_code = sqlc.arg(country_code)::text,
    updated_at = now()
WHERE profile_id = sqlc.arg(profile_id)
RETURNING *;

-- name: SetCoachNameKana :one
-- 運営がコーチ名のカタカナ読みを設定する（本体 #1888）。状態は問わない。コーチ本人には変更手段を作らない。
-- 空文字は読みなし（解除）。
UPDATE coach_profiles
SET name_kana = sqlc.arg(name_kana)::text,
    updated_at = now()
WHERE profile_id = sqlc.arg(profile_id)
RETURNING *;

-- name: SetCoachBestRecordDisplay :one
-- 運営がコーチの記録ピルの表示モードを設定する（本体 #1191）。状態は問わない。コーチ本人は自分のプロフィール編集からも変えられる。
UPDATE coach_profiles
SET best_record_display = sqlc.arg(best_record_display)::text,
    updated_at = now()
WHERE profile_id = sqlc.arg(profile_id)
RETURNING *;

-- name: ListFeaturedCoaches :many
-- 特集コーチのプロフィール ID を並び順で返す（本体 #1193）。同順なら ID 順で決定的にする。
SELECT profile_id FROM coach_profiles
WHERE is_featured AND NOT is_test
ORDER BY featured_order ASC, profile_id ASC;

-- name: SetCoachFeatured :one
-- 運営がコーチの特集指定と並び順を設定する（本体 #1193）。状態は問わない。コーチ本人には変更手段を作らない。
-- featured_order は、特集でないときは NULL を渡す（列の CHECK と揃える）。
UPDATE coach_profiles
SET is_featured = sqlc.arg(is_featured)::bool,
    featured_order = sqlc.narg(featured_order),
    updated_at = now()
WHERE profile_id = sqlc.arg(profile_id)
RETURNING *;

-- name: LockCoachFeaturedOrder :exec
-- 承認・招待コードの受理・停止からの復帰で特集の末尾に入れるとき（本体 #1203）、
-- 並び順の最大値の計算と更新を直列化して featured_order が重ならないようにする。
SELECT pg_advisory_xact_lock(hashtext('coach_featured_order'));

-- name: AssignCoachFeaturedIfAbsent :one
-- approved に遷移したコーチを特集の末尾に入れる（本体 #1203）。既に特集なら何も変えず、行は返らない。
-- 最大値の母集団は状態を問わない（停止中・終了済みで特集指定が残っているコーチも含め、順番を重ねない）。
-- 特集が0人なら 1。既存の番号の隙間は詰めない。呼び出し前に LockCoachFeaturedOrder を同じトランザクションで取る。
UPDATE coach_profiles
SET is_featured = true,
    featured_order = (SELECT COALESCE(MAX(f.featured_order), 0) + 1 FROM coach_profiles f WHERE f.is_featured AND NOT f.is_test),
    updated_at = now()
WHERE coach_profiles.profile_id = $1
  AND NOT coach_profiles.is_featured
  -- テスト用コーチは承認時に特集へ自動投入しない（本体 #2101）。
  AND NOT coach_profiles.is_test
RETURNING *;

-- name: SetCoachWiseIdentityVerified :one
-- 運営が、海外コーチの Wise 口座の登録名を確認した印を付ける・外す（本体 #1155）。
-- verified が true なら現在時刻、false なら NULL。コーチ本人には変更手段を作らない。
UPDATE coach_profiles
SET wise_identity_verified_at = CASE WHEN sqlc.arg(verified)::bool THEN now() ELSE NULL END,
    updated_at = now()
WHERE profile_id = sqlc.arg(profile_id)
RETURNING *;

-- name: SetCoachPhoto :one
-- 顔写真を差し替える。前の写真の ID を返すので、Cloudinary から消す。
UPDATE coach_profiles c
SET photo_public_id = sqlc.arg(photo_public_id)::text,
    updated_at = now()
FROM (SELECT photo_public_id AS old_photo_public_id FROM coach_profiles WHERE profile_id = sqlc.arg(profile_id)) o
WHERE c.profile_id = sqlc.arg(profile_id)
  AND c.status IN ('pending', 'approved')
RETURNING o.old_photo_public_id;

-- name: SetCoachProfilePhotos :one
-- コーチが選ぶ写真（最大4枚、本体 #1413）を全置換する。応募中か承認済みだけ（SetCoachPhoto と同じ）。
-- 前の並びを返すので、外れた写真を Cloudinary から消す。
UPDATE coach_profiles c
SET profile_photo_public_ids = sqlc.arg(photo_public_ids)::text[],
    updated_at = now()
FROM (SELECT profile_photo_public_ids AS old_photo_public_ids FROM coach_profiles WHERE profile_id = sqlc.arg(profile_id)) o
WHERE c.profile_id = sqlc.arg(profile_id)
  AND c.status IN ('pending', 'approved')
RETURNING o.old_photo_public_ids;

-- name: SetCoachProfilePhotosAdmin :one
-- 運営がコーチの写真（最大4枚）を全置換する（本体 #1456）。状態は問わない（SetCoachProof と同じ）。
-- それ以外は SetCoachProfilePhotos と同形で、前の並びを返す（外れた写真を Cloudinary から消すため）。
UPDATE coach_profiles c
SET profile_photo_public_ids = sqlc.arg(photo_public_ids)::text[],
    updated_at = now()
FROM (SELECT profile_photo_public_ids AS old_photo_public_ids FROM coach_profiles WHERE profile_id = sqlc.arg(profile_id)) o
WHERE c.profile_id = sqlc.arg(profile_id)
RETURNING o.old_photo_public_ids;

-- name: SetCoachProof :one
-- 運営がコーチの証拠リンク・証拠画像を設定・解除する（本体 #1413）。状態は問わない。コーチ本人には変更手段を作らない。
-- 呼び出し前に LockCoachProfile で行を取り、前の証拠画像はそこで読む。
UPDATE coach_profiles
SET proof_url = sqlc.narg(proof_url),
    proof_image_public_id = sqlc.narg(proof_image_public_id),
    updated_at = now()
WHERE profile_id = sqlc.arg(profile_id)
RETURNING *;

-- name: RemoveCoachPhoto :one
-- 運営が顔写真を外す。外した写真の ID を返すので、Cloudinary から消す。
UPDATE coach_profiles c
SET photo_public_id = NULL,
    updated_at = now()
FROM (SELECT photo_public_id AS old_photo_public_id FROM coach_profiles WHERE profile_id = $1) o
WHERE c.profile_id = $1
RETURNING o.old_photo_public_id;

-- name: UpdateCoachServices :one
UPDATE coach_profiles
SET service_types = sqlc.arg(service_types)::text[], updated_at = now()
WHERE profile_id = sqlc.arg(profile_id) AND status = 'approved'
RETURNING *;

-- name: HasPublishedPlanOutsideServices :one
SELECT EXISTS (
    SELECT 1 FROM coaching_plans
    WHERE coach_id = sqlc.arg(coach_id) AND published AND service_type IS NOT NULL
      AND NOT (service_type = ANY(sqlc.arg(service_types)::text[]))
)::boolean;

-- name: LockCoachProfile :one
SELECT * FROM coach_profiles
WHERE profile_id = $1
FOR UPDATE;

-- name: CoachWithdrawBlockers :one
-- コーチをやめると利用者とのやりとりを続けられなくなるので、コーチとして受けている仕事が残っているあいだはやめさせない。
-- 打診に返事をしていないだけの添削は、やめるときに断った扱いにして待ちに戻す(ここでは数えない)。
SELECT
    EXISTS (
        SELECT 1 FROM coaching_contracts ct
        WHERE ct.coach_id = sqlc.arg('coach_id')
          AND (ct.status IN ('applied', 'accepted', 'active', 'suspended') OR (ct.fulfillment_version=1 AND ct.fulfillment_state<>'settled' AND ct.status IN ('ended','refunded')))
    )::boolean AS open_contract,
    EXISTS (
        SELECT 1 FROM review_requests r
        WHERE r.coach_id = sqlc.arg('coach_id')
          AND r.status IN ('in_review', 'needs_info', 'clarifying')
    )::boolean AS open_review,
    EXISTS (
        SELECT 1 FROM coaching_consultations c
        WHERE c.coach_id = sqlc.arg('coach_id')
          AND (c.status IN ('awaiting_payment','offered','in_review') OR c.payment_state='refund_pending' OR (c.clarify_requested_at IS NOT NULL AND c.clarified_at IS NULL AND c.hidden_at IS NULL AND c.purged_at IS NULL))
    )::boolean AS open_consultation,
    -- 指名先として支払い画面が開いたままの USD 注文（本体 #1989）。期限切れ・支払い済み・閉じたものは止めない。
    EXISTS (
        SELECT 1 FROM commerce_us_checkouts c
        JOIN commerce_orders o ON o.order_id = c.order_id
        WHERE o.coach_id = sqlc.arg('coach_id')
          AND o.paid_at IS NULL AND c.closed_at IS NULL AND c.stripe_expires_at > now()
    )::boolean AS open_usd_checkout;

-- name: DeclineCoachOpenOffers :many
-- やめるコーチへの、返事をしていない添削の打診を断った扱いにする。選ばれていた依頼は別のコーチに回さず終わりにし、
-- おまかせの依頼は待ちに戻す。扱った依頼の ID を返す。
WITH declined AS (
    UPDATE review_offers o
    SET result = 'declined',
        answered_at = now()
    WHERE o.coach_id = sqlc.arg('coach_id')::uuid
      AND o.result IS NULL
    RETURNING o.request_id
)
UPDATE review_requests r
SET status = CASE WHEN r.requested_coach_id IS NULL THEN 'queued' ELSE 'expired' END,
    coach_id = NULL,
    updated_at = now()
FROM declined
WHERE r.id = declined.request_id
  AND r.status = 'offered'
RETURNING r.id;

-- name: WithdrawCoach :one
-- 承認済みのコーチ(または審査待ちの応募)を、本人がやめた状態にする。受付も止め、顔写真も外す。
-- 外した写真の ID を返すので、Cloudinary から消す。
UPDATE coach_profiles c
SET status = 'withdrawn',
    on_duty = false,
    proof_image_public_id = NULL,
    profile_photo_public_ids = '{}',
    photo_public_id = NULL,
    reviewed_at = COALESCE(c.reviewed_at, now()),
    updated_at = now()
FROM (SELECT photo_public_id AS old_photo_public_id, proof_image_public_id AS old_proof, profile_photo_public_ids AS old_photos FROM coach_profiles WHERE profile_id = sqlc.arg('profile_id') FOR UPDATE) o
WHERE c.profile_id = sqlc.arg('profile_id')
  AND c.status IN ('pending', 'approved')
RETURNING o.old_photo_public_id, o.old_proof, o.old_photos;

-- name: GetCoachProfileTranslation :one
SELECT * FROM coach_profile_translations
WHERE coach_id = $1;

-- name: ListCoachProfileTranslations :many
SELECT * FROM coach_profile_translations
WHERE coach_id = ANY($1::uuid[]);

-- name: UpsertCoachProfileTranslation :one
INSERT INTO coach_profile_translations (coach_id, source_hash, name_en, hitokoto_en, achievements_en, best_record_en)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (coach_id) DO UPDATE
SET source_hash = EXCLUDED.source_hash,
    name_en = EXCLUDED.name_en,
    hitokoto_en = EXCLUDED.hitokoto_en,
    achievements_en = EXCLUDED.achievements_en,
    best_record_en = EXCLUDED.best_record_en,
    updated_at = now()
RETURNING *;

-- name: UpdateCoachProfile :one
-- 承認済みのコーチが自分でプロフィールを変える（本体 #649）。即時反映で、再審査には回さない。
-- status・applied_at・reviewed_at は変えない。tier と years は対象外。
UPDATE coach_profiles
SET name = COALESCE(NULLIF(sqlc.arg(name)::text, ''), name),
    events = sqlc.arg(events),
    best_record = sqlc.arg(best_record),
    best_record_display = sqlc.arg(best_record_display),
    achievements = sqlc.arg(achievements),
    sns_urls = sqlc.arg(sns_urls),
    hitokoto = sqlc.arg(hitokoto),
    updated_at = now()
WHERE profile_id = sqlc.arg(profile_id)
  AND status = 'approved'
RETURNING *;
