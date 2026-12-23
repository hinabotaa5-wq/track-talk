package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// Stored coaching notices still exist, but none of their IDs may appear in the bell.
// Existing delivery/push tests use this instead of treating the bell as a list of every notice.
func coachingNotifications(t *testing.T, h http.Handler, tok string) []noteItem {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	rows, err := conn.Query(context.Background(), `SELECT id::text, kind, COALESCE(title,''), COALESCE(body,''), COALESCE(url,''), read_at IS NOT NULL
		FROM notifications WHERE recipient_id=$1 AND coaching_role IS NOT NULL`, tokenSubject(t, tok))
	if err != nil {
		t.Fatal(err)
	}
	var notices []noteItem
	for rows.Next() {
		var n noteItem
		if err := rows.Scan(&n.ID, &n.Kind, &n.Title, &n.Body, &n.URL, &n.Read); err != nil {
			t.Fatal(err)
		}
		notices = append(notices, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	bell, _ := listNotifications(t, h, tok)
	for _, n := range notices {
		for _, b := range bell {
			if b.ID == n.ID {
				t.Fatalf("coaching notice %s leaked into bell", n.ID)
			}
		}
	}
	return notices
}

func circleNotice(t *testing.T, to uuid.UUID, kind, role, url string, request *uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	actionSeed(t, `INSERT INTO notifications(id, recipient_id, kind, coaching_role, url, review_request_id, title, body, post_id)
		VALUES($1,$2,$3,NULLIF($4,''),NULLIF($5,''),$6,'notice','',CASE WHEN $6::uuid IS NULL AND $3 <> 'message' THEN gen_random_uuid() END)`, id, to, kind, role, url, request)
	return id
}

func circleReview(t *testing.T, requester, coach uuid.UUID, status string) uuid.UUID {
	t.Helper()
	seedActionReview(t, requester, coach, status)
	var id uuid.UUID
	queryRowArgs(t, `SELECT id FROM review_requests WHERE requester_id=$1 AND coach_id=$2 AND status=$3 ORDER BY created_at DESC LIMIT 1`, []any{requester, coach, status}, &id)
	return id
}

func circleGet(t *testing.T, h http.Handler, tok, path string) {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, path, tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
	}
}

func circleUnread(t *testing.T, id uuid.UUID, want bool) {
	t.Helper()
	var unread bool
	queryRowArgs(t, `SELECT read_at IS NULL FROM notifications WHERE id=$1`, []any{id}, &unread)
	if unread != want {
		t.Fatalf("notice %s unread=%v want %v", id, unread, want)
	}
}

// A1-A3, B5/B10, C11/C12: the bell never clears coaching rows; opening an owned detail does.
func TestCircleReturnedReviewBellAndReadIsolation(t *testing.T) {
	h := setup(t)
	player, coach := uuid.New(), uuid.New()
	tu, outsider := token(t, player), token(t, uuid.New())
	id := circleReview(t, player, coach, "returned")
	n := circleNotice(t, player, "review_returned", "player", "", &id)
	otherID := circleReview(t, player, coach, "returned")
	other := circleNotice(t, player, "review_returned", "player", "/coaching/requests/"+otherID.String(), nil)
	bell := circleNotice(t, player, "message", "", "/admin", nil)
	items, unread := listNotifications(t, h, tu)
	if len(items) != 1 || unread != 1 || items[0].ID != bell.String() {
		t.Fatalf("bell %+v unread=%d", items, unread)
	}
	wantActionCounts(t, h, tu, 2, 0)
	wantActionCounts(t, h, outsider, 0, 0)
	if r := doJSON(t, h, "POST", "/v1/me/notifications/read", tu, nil); r.Code != 204 {
		t.Fatal(r.Body.String())
	}
	circleUnread(t, n, true)
	circleUnread(t, other, true)
	circleUnread(t, bell, false)
	wantActionCounts(t, h, tu, 2, 0)
	if r := doJSON(t, h, "GET", "/v1/coaching/requests/"+id.String(), outsider, nil); r.Code != 404 {
		t.Fatal(r.Code)
	}
	circleUnread(t, n, true)
	// An administrator cannot mark a player's notice by opening the administration screen.
	_ = doJSON(t, h, "GET", "/v1/admin/coaching/requests/"+id.String(), adminToken(t, h), nil)
	circleUnread(t, n, true)
	circleGet(t, h, tu, "/v1/coaching/requests/"+id.String())
	circleUnread(t, n, false)
	circleUnread(t, other, true)
	wantActionCounts(t, h, tu, 1, 0)
}

// B6-B7/B9: actions retain their original meaning and suppress only their matching unread notices.
func TestCircleActionNotificationDeduplication(t *testing.T) {
	h := setup(t)
	player, coach := uuid.New(), uuid.New()
	tu, tc := token(t, player), token(t, coach)
	seedCoachStatus(t, coach, "approved")
	id := circleReview(t, player, coach, "queued")
	n := circleNotice(t, coach, "review_offer", "coach", "", &id)
	wantActionCounts(t, h, tc, 0, 0) // 本体 #2094：対応中に入っていない依頼と未読通知はコーチ分に数えない
	actionSeed(t, `UPDATE review_requests SET status='in_review' WHERE id=$1`, id)
	wantActionCounts(t, h, tc, 0, 1)
	circleUnread(t, n, true)
	info := circleReview(t, player, coach, "needs_info")
	circleNotice(t, player, "review_info_request", "player", "", &info)
	wantActionCounts(t, h, tu, 1, 0)
	actionSeed(t, `UPDATE review_requests SET status='queued', info_request=NULL, info_requested_at=NULL, info_from_status=NULL, resubmit_by=NULL WHERE id=$1`, info)
	// Re-submission's response builder is a mutation, so it does not itself mark notices read.
	// Explicitly finish reading before checking that changing the action removed the remaining count.
	circleGet(t, h, tu, "/v1/coaching/requests/"+info.String())
	wantActionCounts(t, h, tu, 0, 0)
	seedActionContract(t, player, coach, "applied")
	seedActionSupport(t, player, coach, "requested")
	circleNotice(t, coach, "message", "coach", "/coach/contracts", nil)
	circleNotice(t, coach, "message", "coach", "/coach/support-consults", nil)
	wantActionCounts(t, h, tc, 0, 1) // 本体 #2094：契約・無料相談・未読通知は数えず、対応中の1件だけ
	// Work-order links have a fragment but refer to the same dependency already counted in (a).
	circleNotice(t, coach, "message", "coach", "/coach/requests/"+id.String()+"#work-order", nil)
	wantActionCounts(t, h, tc, 0, 1)
}

// B8/C11: active contract chat counts once per recipient/role and clears only for the viewer.
func TestCircleContractAndScreenReads(t *testing.T) {
	h := setup(t)
	coach, tc := approvedCoachWithServices(t, h, nil)
	// Start from an acknowledged application result, before isolating contract chat notices.
	circleGet(t, h, tc, "/v1/coach/me")
	player := uuid.New()
	tu := token(t, player)
	circleGet(t, h, tu, "/v1/me")
	seedActionContract(t, player, coach, "active")
	var id uuid.UUID
	queryRowArgs(t, `SELECT id FROM coaching_contracts WHERE requester_id=$1`, []any{player}, &id)
	url := "/coaching/personal/" + id.String()
	pn := circleNotice(t, player, "message", "player", url, nil)
	cn := circleNotice(t, coach, "message", "coach", url, nil)
	wantActionCounts(t, h, tu, 1, 0)
	wantActionCounts(t, h, tc, 0, 0) // 本体 #2094：契約チャットの未読はコーチ分に数えない
	circleGet(t, h, tu, "/v1/coaching/contracts/"+id.String())
	circleUnread(t, pn, false)
	circleUnread(t, cn, true)
	circleGet(t, h, tc, "/v1/coaching/contracts/"+id.String())
	wantActionCounts(t, h, tc, 0, 0)
	actionSeed(t, `UPDATE coaching_contracts SET status='accepted', starts_at=NULL, ends_at=NULL, start_by=now()+interval '1 day' WHERE id=$1`, id)
	circleNotice(t, player, "message", "player", url, nil)
	wantActionCounts(t, h, tu, 1, 0)
	// Dashboard and coupon screens clear only their own exact destinations and role.
	for _, screen := range []struct {
		tok             string
		to              uuid.UUID
		role, url, path string
	}{
		{tu, player, "player", "/me/coaching", "/v1/me/coaching"},
		{tu, player, "player", "/me/coaching/tickets", "/v1/me/coaching/coupons"},
		{tc, coach, "coach", "/coach", "/v1/coach/me"},
		{tc, coach, "coach", "/coach/apply", "/v1/coach/me"},
	} {
		t.Run(screen.url, func(t *testing.T) {
			n := circleNotice(t, screen.to, "message", screen.role, screen.url, nil)
			unrelated := circleNotice(t, screen.to, "message", screen.role, "/unrelated", nil)
			ordinary := circleNotice(t, screen.to, "message", "", "/admin", nil)
			circleGet(t, h, screen.tok, screen.path)
			circleUnread(t, n, false)
			circleUnread(t, unrelated, true)
			circleUnread(t, ordinary, true)
		})
	}
}

// C11: UPDATE failure is best effort and does not turn a successfully returned GET into an error.
func TestCircleReadFailureDoesNotFailGET(t *testing.T) {
	h := setup(t)
	player := uuid.New()
	tu := token(t, player)
	n := circleNotice(t, player, "message", "player", "/me/coaching", nil)
	remove := injectNotificationFailure(t, "notifications", "UPDATE")
	circleGet(t, h, tu, "/v1/me/coaching")
	circleUnread(t, n, true)
	remove()
	circleGet(t, h, tu, "/v1/me/coaching")
	circleUnread(t, n, false)
}

// E15/A4: apply the actual migration to pre-existing rows, including misleading announcement URLs.
// DDL is contained in a transaction and rolled back, so the shared migrated test schema is preserved.
func TestCircleMigrationBackfillAndDown(t *testing.T) {
	h := setup(t)
	_ = h
	ctx := context.Background()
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
	exec(`SET LOCAL session_replication_role=replica`)
	exec(`ALTER TABLE notifications DROP COLUMN coaching_role`)
	player, coach := uuid.New(), uuid.New()
	// Contract participation determines the role even when IDs and URL text were all that old rows held.
	id := uuid.New()
	exec(`INSERT INTO coaching_contracts(id,plan_id,coach_id,requester_id,plan_kind,plan_title,duration_days,price_yen,event,goal,current_record,message,minor,respond_by,status)
		VALUES($1,gen_random_uuid(),$2,$3,'period','plan',30,10000,'100m','goal','12','hello',false,now()+interval '1 day','applied')`, id, coach, player)
	for _, tc := range []struct {
		kind, url, title, role string
		to                     uuid.UUID
		announcement           bool
	}{
		{"review_returned", "", "", "player", player, false},
		{"review_offer", "", "", "coach", coach, false},
		{"review_offer_reminder", "", "", "coach", coach, false},
		{"review_resubmitted", "", "", "coach", coach, false},
		{"review_resubmitted_after_accept", "", "", "coach", coach, false},
		{"review_nomination_ended", "", "", "coach", coach, false},
		{"review_clarify", "", "", "coach", coach, false},
		{"message", "/coach", "", "coach", coach, false},
		{"message", "/coach/apply", "", "coach", coach, false},
		{"message", "/coaching/requests/" + uuid.NewString(), "", "player", player, false},
		{"message", "/coaching/support-consults/" + uuid.NewString(), "", "player", player, false},
		{"message", "/me/coaching", "", "player", player, false},
		{"message", "/me/coaching/tickets", "", "player", player, false},
		{"message", "/me", "紹介特典：test", "player", player, false},
		{"message", "/coaching/personal/" + id.String(), "", "player", player, false},
		{"message", "/coaching/personal/" + id.String(), "", "coach", coach, false},
		{"message", "/coaching/personal/" + uuid.NewString(), "", "", player, false},
		{"message", "/coaching/personal/not-a-uuid", "", "", player, false},
		{"message", "/admin", "", "", player, false},
		{"message", "/me", "monthly", "", player, false},
		{"message", "/coach/contracts", "announcement", "", coach, true},
		{"review_offer", "/coach", "announcement", "", coach, true},
	} {
		n := uuid.New()
		var ann *uuid.UUID
		if tc.announcement {
			a := uuid.New()
			ann = &a
		}
		exec(`INSERT INTO notifications(id,recipient_id,kind,url,title,announcement_id,body,review_request_id) VALUES($1,$2,$3,$4,$5,$6,'',CASE WHEN $3 <> 'message' THEN gen_random_uuid() END)`, n, tc.to, tc.kind, tc.url, tc.title, ann)
		// Remember the expected role independently of the migration's SQL.
		exec(`CREATE TEMP TABLE IF NOT EXISTS expected_roles(id uuid PRIMARY KEY, role text) ON COMMIT DROP`)
		exec(`INSERT INTO expected_roles VALUES($1,$2)`, n, tc.role)
	}
	up, err := os.ReadFile(filepath.Join("..", "..", "migrations", "000185_notifications_coaching_role.up.sql"))
	if err != nil {
		t.Fatal(err)
	}
	exec(string(up))
	var bad int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM notifications n JOIN expected_roles e USING(id) WHERE coalesce(n.coaching_role,'')<>e.role`).Scan(&bad); err != nil || bad != 0 {
		t.Fatalf("backfill mismatches=%d err=%v", bad, err)
	}
	q := db.New(tx)
	bell, err := q.CountMyNotifications(ctx, player)
	if err != nil {
		t.Fatal(err)
	}
	if bell != 4 {
		t.Fatalf("player bell after backfill=%d want 4", bell)
	}
	before, err := q.CountUnreadNotifications(ctx, coach)
	if err != nil {
		t.Fatal(err)
	}
	if before != 2 {
		t.Fatalf("announcements should stay in bell: %d", before)
	}
	down, err := os.ReadFile(filepath.Join("..", "..", "migrations", "000185_notifications_coaching_role.down.sql"))
	if err != nil {
		t.Fatal(err)
	}
	exec(string(down))
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='notifications' AND column_name='coaching_role')`).Scan(&exists); err != nil || exists {
		t.Fatalf("down: exists=%v err=%v", exists, err)
	}
	var all int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE recipient_id=$1`, player).Scan(&all); err != nil || all <= int(bell) {
		t.Fatalf("down restores all bell rows=%d err=%v", all, err)
	}
	assertPaymentCountsDerivesMigration(t)
}

// コーチタブの円ボタンのバッジ用の件数（本体 #891）。GET /v1/me/coaching/action-counts。
// 他テーブルへの外部キーは使わず件数の条件だけを確かめたいので、行は外部キー検査を外した接続で直接入れる。

type actionCountsView struct {
	PlayerCount *int64 `json:"player_count"`
	CoachCount  *int64 `json:"coach_count"`
	// 選手ページのタイル別（本体 #1003）。
	PlayerOneTimeCount  *int64 `json:"player_one_time_count"`
	PlayerPersonalCount *int64 `json:"player_personal_count"`
	PlayerSupportCount  *int64 `json:"player_support_count"`
	// プレミアムの依頼の分（本体 #1267）。
	PlayerPremiumCount *int64 `json:"player_premium_count"`
	// クーポン通知の分（本体 #2126）。
	PlayerCouponCount *int64 `json:"player_coupon_count"`
	// コーチ画面「感想」タイルの未読（本体 #2384）。
	CoachFeedbackUnreadCount *int64 `json:"coach_feedback_unread_count"`
}

func actionSeed(t *testing.T, sql string, args ...any) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, "SET session_replication_role = replica"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, sql, args...); err != nil {
		t.Fatalf("seed: %v", err)
	}
}

func seedCoachStatus(t *testing.T, id uuid.UUID, status string) {
	t.Helper()
	actionSeed(t, `INSERT INTO coach_profiles (profile_id, tier, events, best_record, achievements, years, status, reviewed_at)
		VALUES ($1, 'coach', ARRAY['100m'], '-', '-', 1, $2, CASE WHEN $2 = 'pending' THEN NULL ELSE now() END)`, id, status)
}

func seedCoachActionResidual(t *testing.T, coach uuid.UUID) uuid.UUID {
	t.Helper()
	seedActionReview(t, uuid.New(), coach, "in_review")
	seedActionConsultation(t, uuid.New(), coach, "offered", "none", false)
	seedActionContract(t, uuid.New(), coach, "applied")
	seedActionSupport(t, uuid.New(), coach, "requested")
	return circleNotice(t, coach, "message", "coach", "/coach/price", nil)
}

// 添削依頼を1件入れる。requester・coach の相手側は別人のランダムな ID。
func seedActionReview(t *testing.T, requester, coach uuid.UUID, status string) {
	t.Helper()
	actionSeed(t, `INSERT INTO review_requests (id, requester_id, coach_id, tier, event, focus, question, due_at, status,
			info_request, info_requested_at, info_from_status, resubmit_by)
		VALUES (gen_random_uuid(), $1, $2, 'coach', '100m', '{}', 'スタートを見てください', now() + interval '1 day', $3,
			CASE WHEN $3 = 'needs_info' THEN '質問' END,
			CASE WHEN $3 = 'needs_info' THEN now() END,
			CASE WHEN $3 = 'needs_info' THEN 'in_review' END,
			CASE WHEN $3 = 'needs_info' THEN now() + interval '1 day' END)`, requester, coach, status)
}

func seedActionSupport(t *testing.T, athlete, coach uuid.UUID, status string) {
	t.Helper()
	actionSeed(t, `INSERT INTO support_consults (id, athlete_id, coach_id, minor, event, answers, status, answer_by)
		VALUES (gen_random_uuid(), $1, $2, false, '100m', '{}'::jsonb, $3, now() + interval '1 day')`, athlete, coach, status)
}

func seedActionContract(t *testing.T, requester, coach uuid.UUID, status string) {
	t.Helper()
	actionSeed(t, `INSERT INTO coaching_contracts (id, plan_id, coach_id, requester_id, plan_kind, plan_title, duration_days, price_yen,
			event, goal, current_record, message, minor, respond_by, status, start_by, starts_at, ends_at)
		VALUES (gen_random_uuid(), gen_random_uuid(), $2, $1, 'period', 'プラン', 30, 10000,
			'100m', '目標', '12.0', 'よろしくお願いします', false, now() + interval '1 day', $3,
			CASE WHEN $3 = 'accepted' THEN now() + interval '2 days' END,
			CASE WHEN $3 IN ('active', 'ended') THEN now() END,
			CASE WHEN $3 IN ('active', 'ended') THEN now() + interval '30 days' END)`, requester, coach, status)
}

// 追加相談。clarify は answered のときの補足依頼の状態（none／asked／done）。
func seedActionConsultation(t *testing.T, requester, coach uuid.UUID, status, clarify string, purged bool) {
	t.Helper()
	actionSeed(t, `INSERT INTO coaching_consultations (id, request_key, review_request_id, requester_id, coach_id, minor, funding, price_yen, share_percent,
			status, answered_at, clarify_requested_at, clarified_at, purged_at)
		VALUES (gen_random_uuid(), gen_random_uuid(), gen_random_uuid(), $1, $2, false, 'cash', 500, 70,
			$3, CASE WHEN $3 = 'answered' THEN now() END,
			CASE WHEN $4 IN ('asked', 'done') THEN now() END,
			CASE WHEN $4 = 'done' THEN now() END,
			CASE WHEN $5 THEN now() END)`, requester, coach, status, clarify, purged)
}

func getActionCounts(t *testing.T, h http.Handler, tok string) (int, actionCountsView, map[string]json.RawMessage) {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, "/v1/me/coaching/action-counts", tok, nil)
	var out actionCountsView
	var raw map[string]json.RawMessage
	if rec.Code == http.StatusOK {
		dec := json.NewDecoder(strings.NewReader(rec.Body.String()))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&out); err != nil {
			t.Fatalf("decode %v %s", err, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
			t.Fatal(err)
		}
	}
	return rec.Code, out, raw
}

func wantActionCounts(t *testing.T, h http.Handler, tok string, player, coach int64) {
	t.Helper()
	code, got, _ := getActionCounts(t, h, tok)
	if code != http.StatusOK || got.PlayerCount == nil || got.CoachCount == nil {
		t.Fatalf("action-counts %d %+v", code, got)
	}
	if *got.PlayerCount != player || *got.CoachCount != coach {
		t.Fatalf("player=%d coach=%d, want player=%d coach=%d", *got.PlayerCount, *got.CoachCount, player, coach)
	}
}

// 細目1: 選手分。数える4種と、数えない状態。
func TestActionCountsPlayer(t *testing.T) {
	h := setupConfig(t, nil)
	me := uuid.New()
	tok := token(t, me)
	other := uuid.New()

	for _, st := range []string{"needs_info", "awaiting_payment"} {
		seedActionReview(t, me, other, st)
	}
	seedActionSupport(t, me, uuid.New(), "proposed")
	seedActionContract(t, me, uuid.New(), "accepted")
	wantActionCounts(t, h, tok, 4, 0)

	// 数えない状態を足しても増えない。
	for _, st := range []string{"in_review", "returned", "expired", "queued", "offered"} {
		seedActionReview(t, me, other, st)
	}
	for _, st := range []string{"requested", "clarifying", "sent_to_guardian", "accepted", "declined"} {
		seedActionSupport(t, me, uuid.New(), st)
	}
	for _, st := range []string{"applied", "active", "ended"} {
		seedActionContract(t, me, uuid.New(), st)
	}
	wantActionCounts(t, h, tok, 4, 0)
}

// 細目2: コーチ分。
func TestActionCountsCoach(t *testing.T) {
	h := setupConfig(t, nil)
	me := uuid.New()
	tok := token(t, me)
	athlete := uuid.New()
	seedCoachStatus(t, me, "approved")

	seedActionReview(t, athlete, me, "in_review")
	seedActionReview(t, athlete, me, "needs_info")
	seedActionConsultation(t, athlete, me, "offered", "none", false)
	seedActionConsultation(t, athlete, me, "in_review", "none", false)
	seedActionConsultation(t, athlete, me, "answered", "asked", false)
	seedActionContract(t, uuid.New(), me, "applied")
	seedActionSupport(t, uuid.New(), me, "requested")
	// 本体 #2094：コーチ分は対応中（in_review・needs_info）の2件だけ。相談・契約・無料相談・未読通知は数えない。
	circleNotice(t, me, "message", "coach", "/coach/price", nil)
	wantActionCounts(t, h, tok, 0, 2)

	// 数えないもの。
	seedActionConsultation(t, athlete, me, "answered", "none", false) // 補足依頼なし
	seedActionConsultation(t, athlete, me, "answered", "done", false) // 補足に返事済み
	seedActionConsultation(t, athlete, me, "offered", "none", true)   // 消去済み
	seedActionConsultation(t, athlete, me, "declined", "none", false)
	seedActionSupport(t, uuid.New(), me, "proposed")
	// clarifying はコーチが確認質問を出して選手の回答待ちなので、コーチ分に数えない。
	seedActionSupport(t, uuid.New(), me, "clarifying")
	seedActionReview(t, athlete, me, "returned")
	seedActionContract(t, uuid.New(), me, "active")
	wantActionCounts(t, h, tok, 0, 2)
}

func TestActionCountsT1WithdrawnCoachCountIsZero(t *testing.T) {
	h := setup(t)
	me := uuid.New()
	seedCoachStatus(t, me, "withdrawn")
	notice := seedCoachActionResidual(t, me)

	wantActionCounts(t, h, token(t, me), 0, 0)
	circleUnread(t, notice, true)
	var requested int64
	queryRowArgs(t, `SELECT count(*) FROM support_consults WHERE coach_id=$1 AND status='requested'`, []any{me}, &requested)
	if requested != 1 {
		t.Fatalf("requested support consults=%d, want 1", requested)
	}
}

func TestActionCountsT2OtherNonApprovedStatuses(t *testing.T) {
	h := setup(t)
	for _, status := range []string{"pending", "rejected", "suspended", "ended"} {
		t.Run(status, func(t *testing.T) {
			me := uuid.New()
			seedCoachStatus(t, me, status)
			seedActionSupport(t, uuid.New(), me, "requested")
			circleNotice(t, me, "message", "coach", "/coach/price", nil)
			wantActionCounts(t, h, token(t, me), 0, 0)
		})
	}
}

func TestActionCountsT3NoCoachRowCountIsZero(t *testing.T) {
	h := setup(t)
	me := uuid.New()
	seedActionReview(t, uuid.New(), me, "in_review")
	notice := circleNotice(t, me, "message", "coach", "/coach/price", nil)

	wantActionCounts(t, h, token(t, me), 0, 0)
	circleUnread(t, notice, true)
}

func TestActionCountsT4ApprovedCoachKeepsCounts(t *testing.T) {
	h := setup(t)
	me := uuid.New()
	seedCoachStatus(t, me, "approved")
	seedCoachActionResidual(t, me)
	wantActionCounts(t, h, token(t, me), 0, 1) // 本体 #2094：残るのは対応中の1件だけ
}

func TestActionCountsT5ApprovedOffDutyCoachKeepsCounts(t *testing.T) {
	h := setup(t)
	me := uuid.New()
	seedCoachStatus(t, me, "approved")
	actionSeed(t, `UPDATE coach_profiles SET on_duty=false WHERE profile_id=$1`, me)
	seedActionReview(t, uuid.New(), me, "in_review")
	seedActionSupport(t, uuid.New(), me, "requested")
	circleNotice(t, me, "message", "coach", "/coach/price", nil)
	wantActionCounts(t, h, token(t, me), 0, 1) // 本体 #2094：受付停止中でも対応中の1件だけ数える
}

func TestActionCountsT6CountsReturnWhenApproved(t *testing.T) {
	h := setup(t)
	me := uuid.New()
	seedCoachStatus(t, me, "withdrawn")
	notice := circleNotice(t, me, "message", "coach", "/coach/price", nil)
	seedActionReview(t, uuid.New(), me, "in_review")
	seedActionSupport(t, uuid.New(), me, "requested")
	tok := token(t, me)

	wantActionCounts(t, h, tok, 0, 0)
	circleUnread(t, notice, true)
	actionSeed(t, `UPDATE coach_profiles SET status='approved' WHERE profile_id=$1`, me)
	wantActionCounts(t, h, tok, 0, 1) // 本体 #2094：戻るのは対応中の1件だけ
	circleUnread(t, notice, true)
	actionSeed(t, `UPDATE coach_profiles SET status='withdrawn' WHERE profile_id=$1`, me)
	wantActionCounts(t, h, tok, 0, 0)
	circleUnread(t, notice, true)
}

func TestActionCountsT7WithdrawnPlayerItemsUnaffected(t *testing.T) {
	h := setup(t)
	me := uuid.New()
	seedCoachStatus(t, me, "withdrawn")
	seedActionReview(t, me, uuid.New(), "needs_info")
	seedActionSupport(t, me, uuid.New(), "proposed")
	wantActionCounts(t, h, token(t, me), 2, 0)
}

// 細目3: 他人の行は数えない。
func TestActionCountsIgnoresOthers(t *testing.T) {
	h := setupConfig(t, nil)
	me := uuid.New()
	tok := token(t, me)
	someone := uuid.New()
	coach := uuid.New()

	seedActionReview(t, someone, coach, "needs_info")
	seedActionReview(t, someone, coach, "awaiting_payment")
	seedActionReview(t, someone, coach, "in_review")
	seedActionSupport(t, someone, coach, "proposed")
	seedActionSupport(t, someone, uuid.New(), "requested")
	seedActionContract(t, someone, coach, "accepted")
	seedActionContract(t, someone, uuid.New(), "applied")
	seedActionConsultation(t, someone, coach, "offered", "none", false)
	wantActionCounts(t, h, tok, 0, 0)

	// 自分の行を1件だけ入れると、その分だけ増える。
	seedActionSupport(t, me, uuid.New(), "proposed")
	wantActionCounts(t, h, tok, 1, 0)
	if code, _, _ := getActionCounts(t, h, token(t, someone)); code != http.StatusOK {
		t.Fatalf("someone %d", code)
	}
	seedCoachStatus(t, coach, "approved")
	wantActionCounts(t, h, token(t, someone), 4, 0)
	wantActionCounts(t, h, token(t, coach), 0, 2) // 本体 #2094：対応中の2件だけ
}

// 細目4・5: コーチの行が無い利用者は coach_count=0 で 200。未ログインは 401。応答は2キーの整数。
func TestActionCountsNoCoachRowsAndAuth(t *testing.T) {
	h := setupConfig(t, nil)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me/coaching/action-counts", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous %d %s", rec.Code, rec.Body.String())
	}
	me := uuid.New()
	tok := token(t, me)
	seedActionSupport(t, me, uuid.New(), "proposed")

	code, got, raw := getActionCounts(t, h, tok)
	if code != http.StatusOK || got.PlayerCount == nil || got.CoachCount == nil || *got.PlayerCount != 1 || *got.CoachCount != 0 {
		t.Fatalf("%d %+v", code, got)
	}
	// #1909 で player_ticket_count を撤去し6キー、#2126 で player_coupon_count を足して7キー、
	// #2384 で coach_feedback_unread_count を足して8キー。
	if len(raw) != 8 {
		t.Fatalf("keys %v", raw)
	}
	for _, k := range []string{"player_count", "coach_count", "player_one_time_count", "player_personal_count", "player_support_count", "player_premium_count", "player_coupon_count", "coach_feedback_unread_count"} {
		v, ok := raw[k]
		if !ok {
			t.Fatalf("missing %s", k)
		}
		var n int64
		if err := json.Unmarshal(v, &n); err != nil || strings.ContainsAny(string(v), ".\"") {
			t.Fatalf("%s is not an integer: %s", k, v)
		}
	}
	// 用事が何も無い利用者は 0 と 0。
	wantActionCounts(t, h, token(t, uuid.New()), 0, 0)
}

// ---- 本体 #1003：選手ページのタイル別の件数 ----

// タイル別の件数と player_count をまとめて確かめる。
func wantPlayerTiles(t *testing.T, h http.Handler, tok string, player, oneTime, personal, support int64) {
	t.Helper()
	code, got, _ := getActionCounts(t, h, tok)
	if code != http.StatusOK || got.PlayerCount == nil || got.PlayerOneTimeCount == nil || got.PlayerPersonalCount == nil ||
		got.PlayerSupportCount == nil || got.PlayerCouponCount == nil {
		t.Fatalf("action-counts %d %+v", code, got)
	}
	gotAll := []int64{*got.PlayerCount, *got.PlayerOneTimeCount, *got.PlayerPersonalCount, *got.PlayerSupportCount}
	want := []int64{player, oneTime, personal, support}
	for i := range want {
		if gotAll[i] != want[i] {
			t.Fatalf("player/one_time/personal/support=%v want %v", gotAll, want)
		}
	}
}

// クーポンタイルの件数だけを確かめる（本体 #2126）。
func wantPlayerCoupon(t *testing.T, h http.Handler, tok string, coupon int64) {
	t.Helper()
	code, got, _ := getActionCounts(t, h, tok)
	if code != http.StatusOK || got.PlayerCouponCount == nil || *got.PlayerCouponCount != coupon {
		t.Fatalf("player_coupon_count=%+v want %d (code %d)", got.PlayerCouponCount, coupon, code)
	}
}

// 細目1: 返却済みの依頼＋その review_returned 未読は1回プランに1。依頼詳細を開けば両方0。
func TestPlayerTilesReturnedReview(t *testing.T) {
	h := setup(t)
	player, coach := uuid.New(), uuid.New()
	tu := token(t, player)
	id := circleReview(t, player, coach, "returned")
	circleNotice(t, player, "review_returned", "player", "", &id)
	wantPlayerTiles(t, h, tu, 1, 1, 0, 0)
	circleGet(t, h, tu, "/v1/coaching/requests/"+id.String())
	wantPlayerTiles(t, h, tu, 0, 0, 0, 0)
}

// 細目2: 差し戻しの依頼＋その未読は1回プランに1（二重にしない）。再提出で用事が消えても未読が残れば通知分で1。
func TestPlayerTilesNeedsInfoNotDoubleCounted(t *testing.T) {
	h := setup(t)
	player, coach := uuid.New(), uuid.New()
	tu := token(t, player)
	id := circleReview(t, player, coach, "needs_info")
	circleNotice(t, player, "review_info_request", "player", "", &id)
	// URL だけで紐づく未読（# 付き）も同じ用事として二重にしない。
	circleNotice(t, player, "message", "player", "/coaching/requests/"+id.String()+"#info", nil)
	wantPlayerTiles(t, h, tu, 1, 1, 0, 0)
	actionSeed(t, `UPDATE review_requests SET status='queued', info_request=NULL, info_requested_at=NULL, info_from_status=NULL, resubmit_by=NULL WHERE id=$1`, id)
	// 用事分は消え、未読2件が通知分として残る。
	wantPlayerTiles(t, h, tu, 2, 2, 0, 0)
	circleGet(t, h, tu, "/v1/coaching/requests/"+id.String())
	wantPlayerTiles(t, h, tu, 0, 0, 0, 0)
	// URL がちょうど /coaching/requests の未読も1回プラン。
	circleNotice(t, player, "message", "player", "/coaching/requests", nil)
	wantPlayerTiles(t, h, tu, 1, 1, 0, 0)
}

// 細目3: accepted の契約＋その通知は継続プランに1。active な契約のチャット未読は1、契約画面を開けば0。
func TestPlayerTilesContract(t *testing.T) {
	h := setup(t)
	coach, tc := approvedCoachWithServices(t, h, nil)
	circleGet(t, h, tc, "/v1/coach/me")
	player := uuid.New()
	tu := token(t, player)
	circleGet(t, h, tu, "/v1/me")
	seedActionContract(t, player, coach, "accepted")
	var id uuid.UUID
	queryRowArgs(t, `SELECT id FROM coaching_contracts WHERE requester_id=$1`, []any{player}, &id)
	url := "/coaching/personal/" + id.String()
	circleNotice(t, player, "message", "player", url, nil)
	wantPlayerTiles(t, h, tu, 1, 0, 1, 0)
	circleGet(t, h, tu, "/v1/coaching/contracts/"+id.String())
	actionSeed(t, `UPDATE coaching_contracts SET status='active', starts_at=now(), ends_at=now()+interval '30 days' WHERE id=$1`, id)
	wantPlayerTiles(t, h, tu, 0, 0, 0, 0)
	circleNotice(t, player, "message", "player", url+"#chat", nil)
	wantPlayerTiles(t, h, tu, 1, 0, 1, 0)
	circleGet(t, h, tu, "/v1/coaching/contracts/"+id.String())
	wantPlayerTiles(t, h, tu, 0, 0, 0, 0)
}

// 細目4: proposed の無料相談＋その未読は無料相談に1（二重にしない）。提案の無い相談の未読も1。
func TestPlayerTilesSupportConsult(t *testing.T) {
	h := setup(t)
	player, coach := uuid.New(), uuid.New()
	tu := token(t, player)
	seedActionSupport(t, player, coach, "proposed")
	var id uuid.UUID
	queryRowArgs(t, `SELECT id FROM support_consults WHERE athlete_id=$1`, []any{player}, &id)
	circleNotice(t, player, "message", "player", "/coaching/support-consults/"+id.String(), nil)
	wantPlayerTiles(t, h, tu, 1, 0, 0, 1)
	actionSeed(t, `UPDATE support_consults SET status='accepted' WHERE id=$1`, id)
	// 提案が無い状態での未読は通知分として1。
	wantPlayerTiles(t, h, tu, 1, 0, 0, 1)
	circleNotice(t, player, "message", "player", "/coaching/support-consults", nil)
	wantPlayerTiles(t, h, tu, 2, 0, 0, 2)
}

// クーポン通知の未読はクーポンタイルに入り、player_count にも従来どおり入り、クーポン画面を開けば消える（本体 #2126）。
func TestPlayerTilesCouponNotice(t *testing.T) {
	h := setup(t)
	player := uuid.New()
	tu := token(t, player)
	circleNotice(t, player, "message", "player", "/me/coaching/tickets", nil)
	wantPlayerTiles(t, h, tu, 1, 0, 0, 0)
	wantPlayerCoupon(t, h, tu, 1)
	circleGet(t, h, tu, "/v1/me/coaching/coupons")
	wantPlayerTiles(t, h, tu, 0, 0, 0, 0)
	wantPlayerCoupon(t, h, tu, 0)
	// 旧形 url='/me'＋表題「紹介特典：」も既読化条件と揃えてクーポンタイルに入る。
	legacy := circleNotice(t, player, "message", "player", "/me", nil)
	actionSeed(t, `UPDATE notifications SET title='紹介特典：クーポン' WHERE id=$1`, legacy)
	wantPlayerTiles(t, h, tu, 1, 0, 0, 0)
	wantPlayerCoupon(t, h, tu, 1)
	circleGet(t, h, tu, "/v1/me/coaching/coupons")
	wantPlayerTiles(t, h, tu, 0, 0, 0, 0)
	wantPlayerCoupon(t, h, tu, 0)
	// 表題が紹介特典でない /me の未読はタイルに入らない（player_count には入る）。
	other := circleNotice(t, player, "message", "player", "/me", nil)
	actionSeed(t, `UPDATE notifications SET title='お知らせ' WHERE id=$1`, other)
	wantPlayerTiles(t, h, tu, 1, 0, 0, 0)
	wantPlayerCoupon(t, h, tu, 0)
}

// 細目6: URL がちょうど /me/coaching の未読はどのタイルにも入らず player_count にだけ入る。
func TestPlayerTilesUnmatchedOnlyInPlayerCount(t *testing.T) {
	h := setup(t)
	player := uuid.New()
	tu := token(t, player)
	circleNotice(t, player, "message", "player", "/me/coaching", nil)
	wantPlayerTiles(t, h, tu, 1, 0, 0, 0)
	// コーチ役割の通知・ベルの通知はタイルにも player_count にも入らない。
	circleNotice(t, player, "message", "coach", "/coaching/personal/"+uuid.NewString(), nil)
	circleNotice(t, player, "message", "", "/me/coaching/tickets", nil)
	wantPlayerTiles(t, h, tu, 1, 0, 0, 0)
}

// 細目7: 他人の用事・通知は数えない。用事（a）も各タイルに振り分ける。
func TestPlayerTilesIgnoresOthers(t *testing.T) {
	h := setup(t)
	me, someone, coach := uuid.New(), uuid.New(), uuid.New()
	tok := token(t, me)
	rid := circleReview(t, someone, coach, "returned")
	circleNotice(t, someone, "review_returned", "player", "", &rid)
	seedActionReview(t, someone, coach, "awaiting_payment")
	seedActionContract(t, someone, coach, "accepted")
	seedActionSupport(t, someone, coach, "proposed")
	circleNotice(t, someone, "message", "player", "/me/coaching/tickets", nil)
	wantPlayerTiles(t, h, tok, 0, 0, 0, 0)
	wantPlayerCoupon(t, h, tok, 0)
	wantPlayerTiles(t, h, token(t, someone), 5, 2, 1, 1)
	wantPlayerCoupon(t, h, token(t, someone), 1)

	seedActionReview(t, me, coach, "awaiting_payment")
	seedActionContract(t, me, coach, "accepted")
	seedActionSupport(t, me, coach, "proposed")
	wantPlayerTiles(t, h, tok, 3, 1, 1, 1)
}

func TestCoachActionCountsReviewLinks(t *testing.T) {
	h := setup(t)
	for _, tc := range []struct {
		name, status            string
		coachCount, playerCount int64
	}{
		{"T1/returned", "returned", 0, 1},
		{"T2/expired", "expired", 0, 1},
		{"T3/in_review", "in_review", 1, 1},
		{"T4/queued", "queued", 0, 1}, // 本体 #2094：対応中に入っていない依頼は数えない
		{"T5/needs_info", "needs_info", 1, 1},
		{"T5/clarifying", "clarifying", 1, 1},
		{"offered", "offered", 0, 1},
		{"awaiting_payment", "awaiting_payment", 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			player, coach := uuid.New(), uuid.New()
			seedCoachStatus(t, coach, "approved")
			id := circleReview(t, player, coach, tc.status)
			path := "/coach/requests/" + id.String() + "#work-order"
			if tc.status == "queued" {
				circleNotice(t, coach, "review_offer", "coach", "", &id)
			} else {
				notice := circleNotice(t, coach, "message", "coach", path, nil)
				circleUnread(t, notice, true)
			}
			if tc.status == "returned" || tc.status == "expired" {
				// 終了状態は URL と依頼 ID のどちらで照合しても除外する。
				wantActionCounts(t, h, token(t, coach), 0, tc.coachCount)
				circleNotice(t, coach, "message", "coach", "", &id)
			}
			circleNotice(t, player, "message", "player", "/coaching/requests/"+id.String()+"#work-order", nil)
			wantActionCounts(t, h, token(t, coach), 0, tc.coachCount)
			t.Run("T10", func(t *testing.T) {
				wantActionCounts(t, h, token(t, player), tc.playerCount, 0)
			})
		})
	}
}

func TestCoachActionCountsConsultationLinks(t *testing.T) {
	h := setup(t)
	for _, tc := range []struct {
		name, status, clarify string
		purged                bool
		want                  int64
	}{
		{"T6/answered", "answered", "none", false, 0},
		{"T6/clarified", "answered", "done", false, 0},
		{"T6/declined", "declined", "none", false, 0},
		{"T6/expired", "expired", "none", false, 0},
		{"T6/cancelled", "cancelled", "none", false, 0},
		{"T6/purged", "offered", "none", true, 0},
		{"T7/in_review", "in_review", "none", false, 0}, // 本体 #2094：相談はコーチ分に数えない
		{"T7/awaiting_clarification", "answered", "asked", false, 0},
		{"offered", "offered", "none", false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			player, coach := uuid.New(), uuid.New()
			seedCoachStatus(t, coach, "approved")
			seedActionConsultation(t, player, coach, tc.status, tc.clarify, tc.purged)
			var root uuid.UUID
			queryRowArgs(t, `SELECT review_request_id FROM coaching_consultations WHERE requester_id=$1`, []any{player}, &root)
			circleNotice(t, coach, "message", "coach", "/coach/requests/"+root.String()+"#consultation", nil)
			circleNotice(t, player, "message", "player", "/coaching/requests/"+root.String()+"#consultation", nil)
			wantActionCounts(t, h, token(t, coach), 0, tc.want)
			t.Run("T10", func(t *testing.T) {
				wantActionCounts(t, h, token(t, player), 1, 0)
			})
		})
	}
}

func TestCoachActionCountsContractLinks(t *testing.T) {
	h := setup(t)
	for _, tc := range []struct {
		status string
		want   int64
	}{
		{"ended", 0}, {"declined", 0}, {"cancelled", 0}, {"expired", 0},
		{"active", 0}, {"accepted", 0}, {"applied", 0}, // 本体 #2094：契約はコーチ分に数えない
	} {
		t.Run("T8/"+tc.status, func(t *testing.T) {
			player, coach := uuid.New(), uuid.New()
			seedCoachStatus(t, coach, "approved")
			seedActionContract(t, player, coach, tc.status)
			var id uuid.UUID
			queryRowArgs(t, `SELECT id FROM coaching_contracts WHERE requester_id=$1`, []any{player}, &id)
			url := "/coaching/personal/" + id.String()
			circleNotice(t, coach, "message", "coach", url, nil)
			circleNotice(t, player, "message", "player", url, nil)
			wantActionCounts(t, h, token(t, coach), 0, tc.want)
			t.Run("T10", func(t *testing.T) {
				wantActionCounts(t, h, token(t, player), 1, 0)
			})
		})
	}

	t.Run("T8/completed", func(t *testing.T) {
		player, coach := uuid.New(), uuid.New()
		seedActionContract(t, player, coach, "ended")
		var id uuid.UUID
		queryRowArgs(t, `SELECT id FROM coaching_contracts WHERE requester_id=$1`, []any{player}, &id)
		url := "/coaching/personal/" + id.String()
		circleNotice(t, coach, "message", "coach", url, nil)
		circleNotice(t, player, "message", "player", url, nil)

		// 現行スキーマでは completed を保存できないため、このトランザクション内だけで検証する。
		ctx := context.Background()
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
		if _, err := tx.Exec(ctx, `ALTER TABLE coaching_contracts DROP CONSTRAINT coaching_contracts_status_check`); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `UPDATE coaching_contracts SET status='completed' WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
		q := db.New(tx)
		if count, err := q.CountCoachActionItems(ctx, coach); err != nil || count != 0 {
			t.Fatalf("coach_count=%d want 0, err=%v", count, err)
		}
		t.Run("T10", func(t *testing.T) {
			if count, err := q.CountPlayerActionItems(ctx, player); err != nil || count != 1 {
				t.Fatalf("player_count=%d want 1, err=%v", count, err)
			}
		})
	})
}

func TestCoachActionCountsUnrelatedAndResidualNotices(t *testing.T) {
	h := setup(t)
	t.Run("T9", func(t *testing.T) {
		coach := uuid.New()
		seedCoachStatus(t, coach, "approved")
		circleNotice(t, coach, "message", "coach", "/unrelated", nil)
		circleNotice(t, coach, "message", "player", "/unrelated", nil)
		wantActionCounts(t, h, token(t, coach), 1, 0) // T10、本体 #2094：コーチ分は未読通知を数えない
	})
	t.Run("T11", func(t *testing.T) {
		player, coach := uuid.New(), uuid.New()
		circleReview(t, player, coach, "returned")
		circleReview(t, player, coach, "expired")
		id := circleReview(t, player, coach, "returned")
		notice := circleNotice(t, coach, "message", "coach", "/coach/requests/"+id.String()+"#work-order", nil)
		wantActionCounts(t, h, token(t, coach), 0, 0)
		circleUnread(t, notice, true)
	})
}

func TestCoachActionCountsScreenReads(t *testing.T) {
	h := setup(t)
	coach, tc := approvedCoachWithServices(t, h, nil)
	other, otherToken := approvedCoachWithServices(t, h, nil)
	circleGet(t, h, tc, "/v1/coach/me")
	circleGet(t, h, otherToken, "/v1/coach/me")

	player := uuid.New()
	seedActionContract(t, player, coach, "active")
	var contract uuid.UUID
	queryRowArgs(t, `SELECT id FROM coaching_contracts WHERE requester_id=$1`, []any{player}, &contract)
	actionSeed(t, `UPDATE coaching_contracts SET fulfillment_version=1, service_type='competition_support', video_reviews=0 WHERE id=$1`, contract)
	supportURL := "/coach/support-contracts/" + contract.String()
	supportPath := "/v1" + supportURL
	otherSupportNotice := circleNotice(t, other, "message", "coach", supportURL, nil)

	screens := []struct {
		name, url, path string
	}{
		{"T12", "/coach/reviewing", "/v1/coach/me"},
		{"T13", "/coach/feedback", "/v1/coach/feedback"},
		{"T14", supportURL, supportPath},
		{"T15/prices", "/coach/price", "/v1/coach/me/prices"},
		{"T15/offers", "/coach/price", "/v1/coach/me/offers"},
	}
	for _, screen := range screens {
		t.Run(screen.name, func(t *testing.T) {
			n := circleNotice(t, coach, "message", "coach", screen.url, nil)
			wantActionCounts(t, h, tc, 0, 0) // 本体 #2094：未読通知だけではコーチ分は増えない
			switch screen.name {
			case "T13":
				circleGet(t, h, otherToken, screen.path)
				circleUnread(t, n, true)
			case "T14":
				r := doJSON(t, h, http.MethodGet, screen.path, otherToken, nil)
				if r.Code != http.StatusNotFound {
					t.Fatalf("GET %s: %d %s", screen.path, r.Code, r.Body.String())
				}
				circleUnread(t, n, true)
				circleUnread(t, otherSupportNotice, true)
			}
			circleGet(t, h, tc, screen.path)
			circleUnread(t, n, false)
			wantActionCounts(t, h, tc, 0, 0)
		})
	}

	t.Run("T16", func(t *testing.T) {
		id := circleReview(t, player, coach, "in_review")
		unrelated := circleNotice(t, coach, "message", "coach", "/coach/requests/"+id.String()+"#work-order", nil)
		for _, screen := range screens {
			t.Run(screen.name, func(t *testing.T) {
				bell := circleNotice(t, coach, "message", "", screen.url, nil)
				playerNotice := circleNotice(t, coach, "message", "player", screen.url, nil)
				circleGet(t, h, tc, screen.path)
				circleUnread(t, unrelated, true)
				circleUnread(t, bell, true)
				circleUnread(t, playerNotice, true)
			})
		}
	})
}

// ---- 本体 #1267：スタンダードとプレミアムのタイル別の件数 ----

// 依頼の plan を書き換える（seedActionReview・circleReview は既定の standard で入る）。
func seedActionReviewPlan(t *testing.T, id uuid.UUID, plan string) {
	t.Helper()
	actionSeed(t, `UPDATE review_requests SET plan=$2 WHERE id=$1`, id, plan)
}

// player_count と各タイルの件数をまとめて確かめ、合計の不変条件（one_time + premium が変更前の one_time）も見る。
// prevOneTime は変更前の数え方での player_one_time_count。
func wantPlayerTilesPremium(t *testing.T, h http.Handler, tok string, player, oneTime, premium, personal, support, prevOneTime int64) {
	t.Helper()
	code, got, _ := getActionCounts(t, h, tok)
	if code != http.StatusOK || got.PlayerCount == nil || got.PlayerOneTimeCount == nil || got.PlayerPremiumCount == nil ||
		got.PlayerPersonalCount == nil || got.PlayerSupportCount == nil {
		t.Fatalf("action-counts %d %+v", code, got)
	}
	gotAll := []int64{*got.PlayerCount, *got.PlayerOneTimeCount, *got.PlayerPremiumCount, *got.PlayerPersonalCount, *got.PlayerSupportCount}
	want := []int64{player, oneTime, premium, personal, support}
	for i := range want {
		if gotAll[i] != want[i] {
			t.Fatalf("player/one_time/premium/personal/support=%v want %v", gotAll, want)
		}
	}
	if *got.PlayerOneTimeCount+*got.PlayerPremiumCount != prevOneTime {
		t.Fatalf("one_time+premium=%d, want previous one_time %d", *got.PlayerOneTimeCount+*got.PlayerPremiumCount, prevOneTime)
	}
}

// 細目15＋17: 対応待ち（needs_info／awaiting_payment）の依頼は plan で分かれ、合計は変わらない。
func TestPlayerTilesPremiumActionItems(t *testing.T) {
	h := setup(t)
	player, coach := uuid.New(), uuid.New()
	tu := token(t, player)
	circleReview(t, player, coach, "needs_info")
	premium := circleReview(t, player, uuid.New(), "awaiting_payment")
	seedActionReviewPlan(t, premium, "premium")
	// 他のタイルの用事も1件ずつ置き、変わらないことを見る。
	seedActionContract(t, player, coach, "accepted")
	seedActionSupport(t, player, coach, "proposed")
	wantPlayerTilesPremium(t, h, tu, 4, 1, 1, 1, 1, 2)
	// 数えない状態のプレミアムの依頼は増やさない。
	done := circleReview(t, player, uuid.New(), "in_review")
	seedActionReviewPlan(t, done, "premium")
	wantPlayerTilesPremium(t, h, tu, 4, 1, 1, 1, 1, 2)
	// 他人のプレミアムの依頼は数えない。
	someone := circleReview(t, uuid.New(), coach, "needs_info")
	seedActionReviewPlan(t, someone, "premium")
	wantPlayerTilesPremium(t, h, tu, 4, 1, 1, 1, 1, 2)
}

// 細目16＋17: 未読通知は依頼の plan で分かれる。依頼は review_request_id を優先し、無いときは URL パスから引く
// （本体 #2124：返金完了通知の形）。どちらでも引けない通知は one_time 側のまま。
func TestPlayerTilesPremiumNotices(t *testing.T) {
	h := setup(t)
	player, coach := uuid.New(), uuid.New()
	tu := token(t, player)
	standard := circleReview(t, player, coach, "returned")
	premium := circleReview(t, player, uuid.New(), "returned")
	seedActionReviewPlan(t, premium, "premium")
	circleNotice(t, player, "review_returned", "player", "", &standard)
	circleNotice(t, player, "review_returned", "player", "", &premium)
	wantPlayerTilesPremium(t, h, tu, 2, 1, 1, 0, 0, 2)

	// 返金完了通知の形（review_request_id 無し・URL だけ）は、URL の依頼の plan で分かれる。
	// プレミアムのパス（フラグメント付き）はプレミアム側、スタンダードのパスは one_time 側。
	circleNotice(t, player, "message", "player", "/coaching/requests/"+premium.String()+"#chat", nil)
	circleNotice(t, player, "message", "player", "/coaching/requests/"+standard.String(), nil)
	// 一覧パスだけの通知と、UUID でない文字列が依頼ID位置にあるパスは、エラーにならず one_time 側。
	circleNotice(t, player, "message", "player", "/coaching/requests", nil)
	circleNotice(t, player, "message", "player", "/coaching/requests/not-a-uuid", nil)
	wantPlayerTilesPremium(t, h, tu, 6, 4, 2, 0, 0, 6)

	// 実在しない review_request_id の通知（外部キー検査を外して入れる）は plan を引けないので one_time 側。
	missing := uuid.New()
	circleNotice(t, player, "review_returned", "player", "", &missing)
	wantPlayerTilesPremium(t, h, tu, 7, 5, 2, 0, 0, 7)

	// クーポン通知はクーポンタイルに入り、ほかのタイルは変わらない（本体 #2126）。
	circleNotice(t, player, "message", "player", "/me/coaching/tickets", nil)
	wantPlayerTilesPremium(t, h, tu, 8, 5, 2, 0, 0, 7)
	wantPlayerCoupon(t, h, tu, 1)

	// プレミアムの依頼詳細を開けばその未読（返金通知の形を含む）だけ消える。
	circleGet(t, h, tu, "/v1/coaching/requests/"+premium.String())
	code, got, _ := getActionCounts(t, h, tu)
	if code != http.StatusOK || got.PlayerPremiumCount == nil || *got.PlayerPremiumCount != 0 {
		t.Fatalf("after reading premium request %d %+v", code, got)
	}
}

// ---- 本体 #2384：コーチ画面「感想」タイルの未読感想数 ----

func wantCoachFeedbackUnread(t *testing.T, h http.Handler, tok string, want int64) {
	t.Helper()
	code, got, _ := getActionCounts(t, h, tok)
	if code != http.StatusOK || got.CoachFeedbackUnreadCount == nil {
		t.Fatalf("action-counts %d %+v", code, got)
	}
	if *got.CoachFeedbackUnreadCount != want {
		t.Fatalf("coach_feedback_unread_count=%d, want %d", *got.CoachFeedbackUnreadCount, want)
	}
}

// 本人宛て・coach 側・未読・行き先 /coach/feedback（# より前）だけを数え、感想一覧を開くと 0 になる。
// coach_count（対応中の依頼数）には混ざらない。
func TestCoachFeedbackUnreadCount(t *testing.T) {
	h := setup(t)
	coach, tc := approvedCoachWithServices(t, h, nil)
	other, otherToken := approvedCoachWithServices(t, h, nil)
	circleGet(t, h, tc, "/v1/coach/me")
	circleGet(t, h, otherToken, "/v1/coach/me")
	wantCoachFeedbackUnread(t, h, tc, 0)

	// 数えないもの：他人宛て、選手側、他の行き先、既読、クエリ文字列付き（既読化の照合と同じく一致しない）。
	circleNotice(t, other, "message", "coach", "/coach/feedback", nil)
	circleNotice(t, coach, "message", "player", "/coach/feedback", nil)
	circleNotice(t, coach, "message", "coach", "/coach/price", nil)
	circleNotice(t, coach, "message", "coach", "/coach/feedback?x=1", nil)
	read := circleNotice(t, coach, "message", "coach", "/coach/feedback", nil)
	actionSeed(t, `UPDATE notifications SET read_at=now() WHERE id=$1`, read)
	wantCoachFeedbackUnread(t, h, tc, 0)

	// 数えるもの：本人宛ての未読2件（# 付きも既読化と同じく # より前で照合する）。
	circleNotice(t, coach, "message", "coach", "/coach/feedback", nil)
	circleNotice(t, coach, "message", "coach", "/coach/feedback#latest", nil)
	wantCoachFeedbackUnread(t, h, tc, 2)
	wantCoachFeedbackUnread(t, h, otherToken, 1)

	// coach_count は対応中の依頼数のまま（未読感想を混ぜない）。player_count の 1 は上の選手側の未読。
	seedActionReview(t, uuid.New(), coach, "in_review")
	wantActionCounts(t, h, tc, 1, 1)
	wantCoachFeedbackUnread(t, h, tc, 2)

	// 感想一覧を開くと既読化され 0 になる。他人の分は残る。
	circleGet(t, h, tc, "/v1/coach/feedback")
	wantCoachFeedbackUnread(t, h, tc, 0)
	wantCoachFeedbackUnread(t, h, otherToken, 1)
	wantActionCounts(t, h, tc, 1, 1)
}
