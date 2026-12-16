package httpx_test

import (
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// 本体 #1883 の migration 000264: 既存の感想は匿名のまま・新規は非匿名、
// 契約・相談の文章保持は新規だけ退会まで（既存 legacy1y は不変）、
// 動画の起算点は新規の既定30日だけ返却時点になり、legacy・確認質問済み・
// 延長済みの既存期限は縮まない。down で旧形に戻る。
func TestVideoRetentionMigration000264(t *testing.T) {
	setup(t)
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	run := func(direction string) {
		t.Helper()
		sql, err := os.ReadFile("../../migrations/000264_retention_clarify_feedback." + direction + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		exec(string(sql))
	}
	// 契約のプラン等の外部キーは移行の検証に要らないので、種まきだけ外す。
	exec("SET LOCAL session_replication_role = replica")

	// setup で適用済みの 000264 を一度戻し、移行前の状態に既存行を置く。
	run("down")
	owner, coach := uuid.New(), uuid.New()
	exec("INSERT INTO profiles (id) VALUES ($1), ($2)", owner, coach)
	// 返却時点は固定する。起算点の期待値はこの時刻からの差で見る。
	const returnedAt = "2026-12-01 00:00:00+00"
	newDefault, legacy, extended, clarifying := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	exec(`INSERT INTO review_requests
(id, requester_id, coach_id, tier, event, focus, status, due_at, video_public_id, returned_at,
 retention_policy, retention_anchor_at, video_retention_until, coach_material_retention_until, retention_selection_deadline)
VALUES
($1, $5, $6, 'coach', '100m', ARRAY['start'], 'returned', now(), $7, $11::timestamptz,
 'default30', NULL, NULL, NULL, NULL),
($2, $5, $6, 'coach', '100m', ARRAY['start'], 'returned', now(), $8, $11::timestamptz,
 'legacy', $11::timestamptz + interval '168 hours', '2027-01-15+00', '2026-12-20+00', '2026-12-31+00'),
($3, $5, $6, 'coach', '100m', ARRAY['start'], 'returned', now(), $9, $11::timestamptz,
 'extended', $11::timestamptz + interval '168 hours', '2027-05-01+00', '2027-05-01+00', NULL),
($4, $5, $6, 'coach', '100m', ARRAY['start'], 'returned', now(), $10, $11::timestamptz,
 'default30', NULL, NULL, NULL, NULL)`,
		newDefault, legacy, extended, clarifying, owner, coach,
		coachingVideoID(), coachingVideoID(), coachingVideoID(), coachingVideoID(), returnedAt)
	// 確認質問済み: 質問は返却+2日、補足は返却+3日。旧計算の起算点は質問+168時間（返却+9日）。
	exec(`INSERT INTO review_responses
(request_id, coach_id, good_point, fix_points, drill, clarify_reason, clarify_requested_at, clarification, clarified_at)
VALUES ($1, $2, 'よいところ', ARRAY['直すところ'], 'ドリル', 'term',
        $3::timestamptz + interval '2 days', '補足です', $3::timestamptz + interval '3 days')`,
		clarifying, coach, returnedAt)
	// 移行前に書かれた感想と、文章保持が legacy1y の契約・相談。
	exec(`INSERT INTO review_feedbacks (id, request_id, coach_id, body, visible_at)
VALUES (gen_random_uuid(), $1, $2, '既存の感想', now())`, legacy, coach)
	insertContract := func() (uuid.UUID, string) {
		t.Helper()
		id := uuid.New()
		var policy string
		if err := tx.QueryRow(ctx, `INSERT INTO coaching_contracts
(id, plan_id, coach_id, requester_id, plan_kind, plan_title, duration_days, price_yen,
 event, goal, current_record, message, minor, respond_by, status)
VALUES ($1, gen_random_uuid(), $2, gen_random_uuid(), 'period', 'プラン', 30, 10000,
 '100m', '目標', '12.0', 'よろしくお願いします', false, now() + interval '1 day', 'applied')
RETURNING text_retention_policy`, id, coach).Scan(&policy); err != nil {
			t.Fatal(err)
		}
		return id, policy
	}
	insertConsultation := func() (uuid.UUID, string) {
		t.Helper()
		id := uuid.New()
		var policy string
		if err := tx.QueryRow(ctx, `INSERT INTO coaching_consultations
(id, request_key, review_request_id, requester_id, coach_id, minor, funding, price_yen, share_percent, question)
VALUES ($1, gen_random_uuid(), gen_random_uuid(), gen_random_uuid(), $2, false, 'cash', 500, 70, '質問')
RETURNING text_retention_policy`, id, coach).Scan(&policy); err != nil {
			t.Fatal(err)
		}
		return id, policy
	}
	oldContract, policy := insertContract()
	if policy != "legacy1y" {
		t.Fatalf("移行前の契約の既定: %q", policy)
	}
	oldConsultation, policy := insertConsultation()
	if policy != "legacy1y" {
		t.Fatalf("移行前の相談の既定: %q", policy)
	}

	run("up")

	// 感想: 既存行は匿名のまま、新規行は非匿名が既定。
	var existingAnonymous, newAnonymous bool
	if err := tx.QueryRow(ctx, "SELECT anonymous FROM review_feedbacks WHERE request_id = $1", legacy).Scan(&existingAnonymous); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO review_feedbacks (id, request_id, coach_id, body, visible_at)
VALUES (gen_random_uuid(), $1, $2, '新規の感想', now()) RETURNING anonymous`, newDefault, coach).Scan(&newAnonymous); err != nil {
		t.Fatal(err)
	}
	if !existingAnonymous || newAnonymous {
		t.Fatalf("感想の匿名区別: 既存=%t 新規=%t", existingAnonymous, newAnonymous)
	}
	// 文章保持: 既存行は legacy1y のまま、新規行だけ退会までが既定。
	var keptContract, keptConsultation string
	if err := tx.QueryRow(ctx, `SELECT
 (SELECT text_retention_policy FROM coaching_contracts WHERE id = $1),
 (SELECT text_retention_policy FROM coaching_consultations WHERE id = $2)`,
		oldContract, oldConsultation).Scan(&keptContract, &keptConsultation); err != nil {
		t.Fatal(err)
	}
	if keptContract != "legacy1y" || keptConsultation != "legacy1y" {
		t.Fatalf("既存の文章保持が変わった: 契約=%q 相談=%q", keptContract, keptConsultation)
	}
	if _, policy := insertContract(); policy != "until_withdrawal" {
		t.Fatalf("新規契約の文章保持の既定: %q", policy)
	}
	if _, policy := insertConsultation(); policy != "until_withdrawal" {
		t.Fatalf("新規相談の文章保持の既定: %q", policy)
	}

	// 起算点: 新規の既定30日だけ返却時点（期限は返却+30日）、legacy は返却+168時間、
	// 確認質問済みは旧計算（質問+168時間）のまま。
	returned := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	anchor := func(id uuid.UUID) time.Time {
		t.Helper()
		var at time.Time
		if err := tx.QueryRow(ctx, "SELECT anchor_at FROM video_retention_anchors WHERE root_type = 'review' AND id = $1", id).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	if got := anchor(newDefault); !got.Equal(returned) {
		t.Errorf("新規の起算点: %s（返却時点のはず）", got)
	}
	if got := anchor(legacy); !got.Equal(returned.Add(168 * time.Hour)) {
		t.Errorf("legacy の起算点: %s", got)
	}
	if got := anchor(clarifying); !got.Equal(returned.Add(9 * 24 * time.Hour)) {
		t.Errorf("確認質問済みの起算点: %s", got)
	}
	// 保存済みの既存期限（legacy・延長済み）は移行で変わらない。
	assertStoredDeadlines := func(stage string) {
		t.Helper()
		var legacyUntil, legacyCoach, legacySelection, extendedUntil, extendedCoach time.Time
		if err := tx.QueryRow(ctx, `SELECT
 (SELECT video_retention_until FROM review_requests WHERE id = $1),
 (SELECT coach_material_retention_until FROM review_requests WHERE id = $1),
 (SELECT retention_selection_deadline FROM review_requests WHERE id = $1),
 (SELECT video_retention_until FROM review_requests WHERE id = $2),
 (SELECT coach_material_retention_until FROM review_requests WHERE id = $2)`,
			legacy, extended).Scan(&legacyUntil, &legacyCoach, &legacySelection, &extendedUntil, &extendedCoach); err != nil {
			t.Fatal(err)
		}
		want := []time.Time{
			time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC),
			time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC),
			time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
			time.Date(2027, 5, 1, 0, 0, 0, 0, time.UTC),
			time.Date(2027, 5, 1, 0, 0, 0, 0, time.UTC),
		}
		got := []time.Time{legacyUntil, legacyCoach, legacySelection, extendedUntil, extendedCoach}
		for i := range want {
			if !got[i].Equal(want[i]) {
				t.Errorf("%s: 既存期限[%d] = %s（%s のはず）", stage, i, got[i], want[i])
			}
		}
	}
	assertStoredDeadlines("up後")

	// down: 匿名の列と新しい既定が消え、起算点も旧計算に戻る。既存期限はそのまま。
	run("down")
	var anonymousColumns int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
WHERE table_name = 'review_feedbacks' AND column_name = 'anonymous'`).Scan(&anonymousColumns); err != nil {
		t.Fatal(err)
	}
	if anonymousColumns != 0 {
		t.Fatalf("down後も anonymous 列がある: %d", anonymousColumns)
	}
	if got := anchor(newDefault); !got.Equal(returned.Add(168 * time.Hour)) {
		t.Errorf("down後の起算点: %s", got)
	}
	if _, policy := insertContract(); policy != "legacy1y" {
		t.Fatalf("down後の契約の既定: %q", policy)
	}
	if _, policy := insertConsultation(); policy != "legacy1y" {
		t.Fatalf("down後の相談の既定: %q", policy)
	}
	assertStoredDeadlines("down後")
}
