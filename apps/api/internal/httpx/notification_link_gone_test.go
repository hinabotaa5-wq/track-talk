package httpx_test

// 契約の相手が退会して契約が消えたあとの通知（プロンプト G）。
// - ベルの行は消さずに残し、link_gone=true で返す（ベル側でリンクを外して「相手は退会済み」と出す）。
// - ベルの件数・未読数は変えない（押せば既読にできる）。
// - 役割付きのコーチング通知は行き先の画面を開けず既読にならないので、バッジ・円ボタン・タイルの件数から外す。
// - 相手が残っている契約の通知は従来どおり（link_gone=false、件数に入る）。

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
)

type linkGoneItem struct {
	ID       string `json:"id"`
	URL      string `json:"url"`
	Read     bool   `json:"read"`
	LinkGone bool   `json:"link_gone"`
}

type linkGoneList struct {
	Notifications []linkGoneItem `json:"notifications"`
	UnreadCount   int64          `json:"unread_count"`
	BadgeCount    int64          `json:"badge_count"`
	Meta          struct {
		Total int64 `json:"total"`
	} `json:"meta"`
}

func getLinkGoneList(t *testing.T, h http.Handler, tok string) linkGoneList {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, "/v1/me/notifications?per_page=50", tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("notifications %d %s", rec.Code, rec.Body.String())
	}
	var out linkGoneList
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func findLinkGoneItem(t *testing.T, list linkGoneList, id uuid.UUID) linkGoneItem {
	t.Helper()
	for _, item := range list.Notifications {
		if item.ID == id.String() {
			return item
		}
	}
	t.Fatalf("notification %s not in bell %+v", id, list.Notifications)
	return linkGoneItem{}
}

func playerPersonalTile(t *testing.T, h http.Handler, tok string) int64 {
	t.Helper()
	rec := doJSON(t, h, http.MethodGet, "/v1/me/coaching/action-counts", tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("action-counts %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		PlayerPersonalCount *int64 `json:"player_personal_count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.PlayerPersonalCount == nil {
		t.Fatalf("player_personal_count missing: %s", rec.Body.String())
	}
	return *body.PlayerPersonalCount
}

func TestNotificationLinkGoneAfterCounterpartWithdraws(t *testing.T) {
	h := setup(t)
	player, gone, alive := uuid.New(), uuid.New(), uuid.New()
	tu := token(t, player)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tu, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	seedActionContract(t, player, gone, "ended")
	seedActionContract(t, player, alive, "ended")
	var goneContract, aliveContract uuid.UUID
	queryRowArgs(t, `SELECT id FROM coaching_contracts WHERE requester_id=$1 AND coach_id=$2`, []any{player, gone}, &goneContract)
	queryRowArgs(t, `SELECT id FROM coaching_contracts WHERE requester_id=$1 AND coach_id=$2`, []any{player, alive}, &aliveContract)
	goneURL := "/coaching/personal/" + goneContract.String()
	aliveURL := "/coaching/personal/" + aliveContract.String()

	// ベルに出る行（役割なし）。旧データや役割を引けなかった行は契約の URL のままベルに出る。
	bellGone := circleNotice(t, player, "message", "", goneURL, nil)
	bellGoneFragment := circleNotice(t, player, "message", "", goneURL+"#messages", nil)
	bellAlive := circleNotice(t, player, "message", "", aliveURL, nil)
	bellOther := circleNotice(t, player, "message", "", "/admin", nil)
	bellNoURL := circleNotice(t, player, "comment", "", "", nil)
	bellPlans := circleNotice(t, player, "message", "", "/coaching/personal/plans/"+uuid.NewString(), nil)
	// 役割付き（ベルには出ず、件数にだけ入る）。
	roleGone := circleNotice(t, player, "message", "player", goneURL, nil)
	roleAlive := circleNotice(t, player, "message", "player", aliveURL, nil)

	before := getLinkGoneList(t, h, tu)
	if before.Meta.Total != 6 || before.UnreadCount != 6 || before.BadgeCount != 8 {
		t.Fatalf("before total=%d unread=%d badge=%d", before.Meta.Total, before.UnreadCount, before.BadgeCount)
	}
	for _, item := range before.Notifications {
		if item.LinkGone {
			t.Fatalf("link_gone before withdrawal: %+v", item)
		}
	}
	if got := playerPersonalTile(t, h, tu); got != 2 {
		t.Fatalf("personal tile before=%d want 2", got)
	}
	wantActionCounts(t, h, tu, 2, 0)

	// 相手（コーチ）の退会。退会処理は契約を削除する（DeleteCoachingContractsForCoach、相手が選手なら profiles の CASCADE）。
	actionSeed(t, `DELETE FROM coaching_contracts WHERE id=$1`, goneContract)

	after := getLinkGoneList(t, h, tu)
	// 1. 一覧は壊れず、通知の行は消えない。件数・未読数も変わらない。
	if after.Meta.Total != 6 || after.UnreadCount != 6 || len(after.Notifications) != 6 {
		t.Fatalf("after total=%d unread=%d len=%d", after.Meta.Total, after.UnreadCount, len(after.Notifications))
	}
	for id, want := range map[uuid.UUID]bool{
		bellGone: true, bellGoneFragment: true,
		bellAlive: false, bellOther: false, bellNoURL: false, bellPlans: false,
	} {
		if got := findLinkGoneItem(t, after, id); got.LinkGone != want {
			t.Fatalf("%s (%s) link_gone=%v want %v", id, got.URL, got.LinkGone, want)
		}
	}
	var stored int
	queryRowArgs(t, `SELECT count(*) FROM notifications WHERE recipient_id=$1`, []any{player}, &stored)
	if stored != 8 {
		t.Fatalf("stored notifications=%d want 8 (rows must not be deleted)", stored)
	}
	// 役割付きの消えた契約の未読は、開いて既読にする画面が無いのでバッジ・円ボタン・タイルから外す。
	if after.BadgeCount != 7 {
		t.Fatalf("badge after=%d want 7", after.BadgeCount)
	}
	if got := playerPersonalTile(t, h, tu); got != 1 {
		t.Fatalf("personal tile after=%d want 1", got)
	}
	wantActionCounts(t, h, tu, 1, 0)
	circleUnread(t, roleGone, true) // 行は既読にも書き換えない

	// 4. 押した（既読にした）行は未読数とバッジから1つ減る。
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/notifications/"+bellGone.String()+"/read", tu, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("read gone %d %s", rec.Code, rec.Body.String())
	}
	read := getLinkGoneList(t, h, tu)
	if read.UnreadCount != 5 || read.BadgeCount != 6 || !findLinkGoneItem(t, read, bellGone).Read {
		t.Fatalf("after read unread=%d badge=%d", read.UnreadCount, read.BadgeCount)
	}

	// 2. 相手が残っている契約は従来どおり開けて、開くと既読になる。
	circleGet(t, h, tu, "/v1/coaching/contracts/"+aliveContract.String())
	circleUnread(t, roleAlive, false)
	if got := playerPersonalTile(t, h, tu); got != 0 {
		t.Fatalf("personal tile after opening alive=%d want 0", got)
	}

	// 全部既読も従来どおり。
	if rec := doJSON(t, h, http.MethodPost, "/v1/me/notifications/read", tu, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("read all %d", rec.Code)
	}
	if final := getLinkGoneList(t, h, tu); final.UnreadCount != 0 || final.BadgeCount != 0 {
		t.Fatalf("final unread=%d badge=%d", final.UnreadCount, final.BadgeCount)
	}
}

// 3. 未解決の通報の対象が退会で消えたとき、管理画面の一覧で target_withdrawn=true になる。
// 通報の記録は残る。対象が残っているもの・退会以外でも消える種別は false のまま。
func TestAdminReportsTargetWithdrawn(t *testing.T) {
	h := setup(t)
	admin := adminToken(t, h)
	reporter := uuid.New()
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", token(t, reporter), nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	livePost := uuid.New()
	actionSeed(t, `INSERT INTO posts (id, author_id, title, body, kind) VALUES ($1, $2, 'のこっている投稿', '本文', 'text')`, livePost, reporter)
	future := time.Now().Add(time.Hour)
	seedReport := func(targetType string, target uuid.UUID, at time.Time) uuid.UUID {
		t.Helper()
		id := uuid.New()
		actionSeed(t, `INSERT INTO reports (id, reporter_id, target_type, target_id, reason, status, created_at)
			VALUES ($1, NULL, $2, $3, 'harassment', 'open', $4)`, id, targetType, target, at)
		return id
	}
	cases := map[uuid.UUID]bool{
		seedReport("post", uuid.New(), future):                               true,
		seedReport("comment", uuid.New(), future.Add(time.Second)):           true,
		seedReport("practice_rating", uuid.New(), future.Add(2*time.Second)): true,
		seedReport("post", livePost, future.Add(3*time.Second)):              false,
		seedReport("review_response", uuid.New(), future.Add(4*time.Second)): false,
	}
	rec := doJSON(t, h, http.MethodGet, "/v1/admin/reports?per_page=50", admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin reports %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Reports []struct {
			ID              string `json:"id"`
			TargetType      string `json:"target_type"`
			Status          string `json:"status"`
			TargetWithdrawn bool   `json:"target_withdrawn"`
		} `json:"reports"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, r := range body.Reports {
		id, _ := uuid.Parse(r.ID)
		want, ok := cases[id]
		if !ok {
			continue
		}
		seen++
		if r.TargetWithdrawn != want || r.Status != "open" {
			t.Fatalf("%s %s target_withdrawn=%v status=%s want %v open", r.ID, r.TargetType, r.TargetWithdrawn, r.Status, want)
		}
	}
	if seen != len(cases) {
		t.Fatalf("saw %d of %d reports", seen, len(cases))
	}
}
