package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// 健康情報検知に当たった申込み・回答の一覧と運営への通知。テストの本文は架空の文。

const (
	detectionPath      = "/v1/admin/coaching/health-detections"
	detectionBellTitle = "健康情報の検知があります"
	detectionTerm      = "肉ばなれ"
	detectionSentence  = "先週" + detectionTerm + "をしたと聞いたので、今週は軽めにしましょう。"
)

type detectionItem struct {
	ID        string   `json:"id"`
	RequestID string   `json:"request_id"`
	Kind      string   `json:"kind"`
	Source    string   `json:"source"`
	Fields    []string `json:"fields"`
	Level     string   `json:"level"`
	Checked   bool     `json:"checked"`
	Held      bool     `json:"held"`
	Texts     []struct {
		Field    string `json:"field"`
		Text     string `json:"text"`
		Detected bool   `json:"detected"`
	} `json:"texts"`
}

func listDetections(t *testing.T, h http.Handler, admin string, all bool) ([]detectionItem, int64, string) {
	t.Helper()
	path := detectionPath
	if all {
		path += "?all=1"
	}
	rec := doJSON(t, h, http.MethodGet, path, admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Items     []detectionItem `json:"items"`
		Unchecked int64           `json:"unchecked"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Items, out.Unchecked, rec.Body.String()
}

func detectionFor(items []detectionItem, requestID, source string) *detectionItem {
	for i := range items {
		if items[i].RequestID == requestID && items[i].Source == source {
			return &items[i]
		}
	}
	return nil
}

// detectionBells は、その管理者の未読の検知通知（本文）を返して既読にする。
func detectionBells(t *testing.T, admin uuid.UUID) []string {
	t.Helper()
	rows, err := openPool(t).Query(t.Context(), `UPDATE notifications SET read_at = now()
		WHERE recipient_id = $1 AND title = $2 AND read_at IS NULL
		RETURNING COALESCE(body, '') || ' ' || COALESCE(url, '')`, admin, detectionBellTitle)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func assertDetectionBell(t *testing.T, admin uuid.UUID, requestID, kindLabel string) {
	t.Helper()
	bells := detectionBells(t, admin)
	if len(bells) != 1 || !strings.Contains(bells[0], kindLabel) || !strings.Contains(bells[0], "/admin/coaching/health-review") {
		t.Fatalf("bell = %q", bells)
	}
	if strings.Contains(bells[0], detectionTerm) || strings.Contains(bells[0], requestID) {
		t.Fatal("bell carries content or request id")
	}
}

// コーチのスタンダード回答で検知すると、返却はそのまま成功し、一覧に載って運営へ通知が届く。
// 表示停止は自動では掛からない。本文は詳細でだけ見られ、閲覧は監査記録に残る。
func TestHealthDetectionStandardResponse(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupCoachChoice(t)
	adminID, admin := auditAdmin(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	_, tu := demoRequester(t, h, admin)
	id := chosenReview(t, h, tu, coach.String(), "card")
	payChosenReview(t, h, id, "card")
	premiumStart(t, h, tc, id)
	detectionBells(t, adminID)

	body := responseBody()
	body["drill"] = body["drill"].(string) + detectionSentence
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, body); rec.Code != http.StatusOK {
		t.Fatalf("response %d %s", rec.Code, rec.Body.String())
	}
	assertDetectionBell(t, adminID, id, "コーチの回答（スタンダード）")
	var held bool
	queryRowArgs(t, `SELECT health_hold_at IS NOT NULL FROM review_requests WHERE id=$1`, []any{id}, &held)
	if held {
		t.Fatal("hold must not be automatic")
	}
	// 選手には回答がそのまま届く（書き換えない）。
	if view := doJSON(t, h, http.MethodGet, "/v1/coaching/requests/"+id, tu, nil).Body.String(); !strings.Contains(view, detectionTerm) {
		t.Fatal("answer was rewritten")
	}

	// 管理者以外は一覧・詳細・確認済みのどれも使えない。
	for _, tok := range []string{"", tu, tc} {
		for _, rec := range []int{
			doJSON(t, h, http.MethodGet, detectionPath, tok, nil).Code,
			doJSON(t, h, http.MethodGet, detectionPath+"/"+uuid.NewString(), tok, nil).Code,
			doJSON(t, h, http.MethodPost, detectionPath+"/"+uuid.NewString()+"/check", tok, nil).Code,
		} {
			if rec != http.StatusUnauthorized && rec != http.StatusForbidden {
				t.Fatalf("unexpected access %d", rec)
			}
		}
	}

	items, unchecked, raw := listDetections(t, h, admin, false)
	item := detectionFor(items, id, "standard_response")
	if item == nil || item.Kind != "answer" || item.Level != "yellow" || item.Checked || item.Held ||
		len(item.Fields) != 1 || item.Fields[0] != "drill" || unchecked < 1 {
		t.Fatalf("list = %s", raw)
	}
	if strings.Contains(raw, detectionTerm) {
		t.Fatal("list carries content")
	}

	rec := doJSON(t, h, http.MethodGet, detectionPath+"/"+item.ID, admin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("detail %d %s", rec.Code, rec.Body.String())
	}
	var detail detectionItem
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	found := false
	for _, tx := range detail.Texts {
		if tx.Field == "drill" && tx.Detected && strings.Contains(tx.Text, detectionTerm) {
			found = true
		}
		if tx.Field == "good_point" && tx.Detected {
			t.Fatal("good_point marked detected")
		}
	}
	if !found {
		t.Fatalf("detail = %s", rec.Body.String())
	}
	if r := doJSON(t, h, http.MethodGet, detectionPath+"/"+uuid.NewString(), admin, nil); r.Code != http.StatusNotFound {
		t.Fatalf("unknown detail %d", r.Code)
	}

	// 確認済みにすると既定の一覧から外れ、all=1 では残る。2回目も壊れない。
	for range 2 {
		if r := doJSON(t, h, http.MethodPost, detectionPath+"/"+item.ID+"/check", admin, nil); r.Code != http.StatusOK {
			t.Fatalf("check %d %s", r.Code, r.Body.String())
		}
	}
	if items, _, _ := listDetections(t, h, admin, false); detectionFor(items, id, "standard_response") != nil {
		t.Fatal("checked item still listed")
	}
	if items, _, _ := listDetections(t, h, admin, true); detectionFor(items, id, "standard_response") == nil ||
		!detectionFor(items, id, "standard_response").Checked {
		t.Fatal("checked item missing from all")
	}

	var actions []string
	rows, err := openPool(t).Query(t.Context(), `SELECT action || ' ' || COALESCE(before_state::text,'') || ' ' || COALESCE(after_state::text,'')
		FROM admin_actions WHERE target_id = $1 ORDER BY created_at`, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		actions = append(actions, s)
	}
	rows.Close()
	joined := strings.Join(actions, "\n")
	if !strings.Contains(joined, "health_detection.view") || !strings.Contains(joined, "health_detection.check") || strings.Contains(joined, detectionTerm) {
		t.Fatalf("audit = %q", actions)
	}
}

// 検知のない回答は記録も通知もしない。
func TestHealthDetectionCleanResponse(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupCoachChoice(t)
	adminID, admin := auditAdmin(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	_, tu := demoRequester(t, h, admin)
	id := chosenReview(t, h, tu, coach.String(), "card")
	payChosenReview(t, h, id, "card")
	premiumStart(t, h, tc, id)
	detectionBells(t, adminID)
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", tc, responseBody()); rec.Code != http.StatusOK {
		t.Fatalf("response %d %s", rec.Code, rec.Body.String())
	}
	if bells := detectionBells(t, adminID); len(bells) != 0 {
		t.Fatalf("bell = %q", bells)
	}
	if items, _, _ := listDetections(t, h, admin, true); detectionFor(items, id, "standard_response") != nil {
		t.Fatal("clean answer recorded")
	}
}

// プレミアム回答（動画ごとの記入）でも同じく記録・通知する。
func TestHealthDetectionPremiumResponse(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripe(t)
	adminID, admin := auditAdmin(t, h)
	cid, coach := onDutyCoach(t, h, admin)
	_, owner := demoRequester(t, h, admin)
	setPremiumPrice(t, cid, 8000)
	id := createPremium(t, h, owner, premiumBody(t, h, owner, cid, g("race", 2)), "pi_detection").ID
	premiumStart(t, h, coach, id)
	detectionBells(t, adminID)
	sections := premiumSections(1, 2)
	sections[1]["body"] = sections[1]["body"].(string) + detectionSentence
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/response", coach, map[string]any{"sections": sections}); rec.Code != http.StatusOK {
		t.Fatalf("response %d %s", rec.Code, rec.Body.String())
	}
	assertDetectionBell(t, adminID, id, "コーチの回答（プレミアム）")
	items, _, raw := listDetections(t, h, admin, false)
	item := detectionFor(items, id, "premium_response")
	if item == nil || len(item.Fields) != 1 || item.Fields[0] != "sections.2" {
		t.Fatalf("list = %s", raw)
	}
	rec := doJSON(t, h, http.MethodGet, detectionPath+"/"+item.ID, admin, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), detectionTerm) {
		t.Fatalf("detail %d", rec.Code)
	}
}

// コーチの差し戻しと選手の再提出で検知すると、従来どおり審査キューに入り（保存はマスキング後）、
// 一覧にも載って、運営への通知はベルとプッシュで届く。
func TestHealthDetectionInfoRequestAndResubmission(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupCoachChoice(t)
	adminID, admin := auditAdmin(t, h)
	coach, tc := onDutyCoach(t, h, admin)
	_, tu := demoRequester(t, h, admin)
	id := chosenReview(t, h, tu, coach.String(), "card")
	payChosenReview(t, h, id, "card")
	premiumStart(t, h, tc, id)
	detectionBells(t, adminID)

	askInfo(t, h, tc, id, map[string]any{"body": infoQuestion + detectionSentence}, http.StatusOK)
	assertDetectionBell(t, adminID, id, "コーチの差し戻し")
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests/"+id+"/resubmit", tu, map[string]any{"question": "後半を見てください。" + detectionSentence}); rec.Code != http.StatusOK {
		t.Fatalf("resubmit %d %s", rec.Code, rec.Body.String())
	}
	assertDetectionBell(t, adminID, id, "選手の再提出")

	items, _, raw := listDetections(t, h, admin, false)
	info := detectionFor(items, id, "info_request")
	resub := detectionFor(items, id, "resubmission")
	if info == nil || info.Kind != "answer" || resub == nil || resub.Kind != "application" ||
		resub.Fields[0] != "question" || info.Fields[0] != "body" {
		t.Fatalf("list = %s", raw)
	}
	// 保存はマスキング後なので、詳細に出るのもマスキング後の文。
	rec := doJSON(t, h, http.MethodGet, detectionPath+"/"+resub.ID, admin, nil)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), detectionTerm) || !strings.Contains(rec.Body.String(), "後半を見てください") {
		t.Fatalf("detail %d %s", rec.Code, rec.Body.String())
	}
	var queued int
	queryRowArgs(t, `SELECT count(*) FROM health_review_items WHERE source_id=$1`, []any{id}, &queued)
	if queued != 2 {
		t.Fatalf("queue items %d", queued)
	}
}
