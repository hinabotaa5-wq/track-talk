package httpx_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// A14 (CM-08): 健康情報審査キューの判断・削除・別同意。
func TestHealthReviewQueueDecideAndPurge(t *testing.T) {
	h := setup(t)
	adminID, tadmin := auditAdmin(t, h)
	_ = adminID
	author := uuid.New()
	tauthor := token(t, author)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tauthor, nil); rec.Code != http.StatusOK {
		t.Fatalf("author me %d", rec.Code)
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	itemID := uuid.New()
	now := time.Now()
	if _, err := pool.Exec(ctx, `
		INSERT INTO health_review_items
			(id, source_kind, source_id, order_id, author_id, level, red_count, yellow_count,
			 masked_text, uploaded_at, review_deadline_at)
		VALUES ($1, 'coaching_message', $2, $3, $4, 'red', 1, 0, $5, $6, $7)`,
		itemID, uuid.NewString(), uuid.NewString(), author,
		"body: I was [redacted] yesterday", now, now.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}

	// 非管理者はキューを見られない。
	if rec := doJSON(t, h, http.MethodGet, "/v1/admin/coaching/health-review", tauthor, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin queue %d", rec.Code)
	}

	rec := doJSON(t, h, http.MethodGet, "/v1/admin/coaching/health-review", tadmin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("queue %d %s", rec.Code, rec.Body.String())
	}
	var queue struct {
		Items []struct {
			ID         string `json:"id"`
			Level      string `json:"level"`
			MaskedText string `json:"masked_text"`
			Status     string `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &queue); err != nil {
		t.Fatal(err)
	}
	if len(queue.Items) != 1 || queue.Items[0].ID != itemID.String() ||
		queue.Items[0].Level != "red" || queue.Items[0].Status != "quarantined" {
		t.Fatalf("queue = %+v", queue.Items)
	}
	if strings.Contains(queue.Items[0].MaskedText, "diagnosed") {
		t.Fatalf("original leaked: %q", queue.Items[0].MaskedText)
	}

	// 停止・返金要求の判断（実返金はしない）。
	rec = doJSON(t, h, http.MethodPost,
		"/v1/admin/coaching/health-review/"+itemID.String()+"/decide", tadmin,
		map[string]any{"decision": "stop_and_refund"})
	if rec.Code != http.StatusOK {
		t.Fatalf("decide %d %s", rec.Code, rec.Body.String())
	}
	var decided struct {
		Item struct {
			Status      string `json:"status"`
			RefundState string `json:"refund_state"`
		} `json:"item"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &decided); err != nil {
		t.Fatal(err)
	}
	if decided.Item.Status != "stop_and_refund" || decided.Item.RefundState != "requested" {
		t.Fatalf("decided = %+v", decided.Item)
	}

	// 二重判断は競合。
	rec = doJSON(t, h, http.MethodPost,
		"/v1/admin/coaching/health-review/"+itemID.String()+"/decide", tadmin,
		map[string]any{"decision": "release_masked"})
	if rec.Code != http.StatusConflict {
		t.Fatalf("second decide %d %s", rec.Code, rec.Body.String())
	}

	// 判断は admin_actions に残る。
	actions := adminActionsFor(t, itemID.String())
	if len(actions) != 1 || actions[0].Action != "health_review.decide" {
		t.Fatalf("admin actions = %+v", actions)
	}

	// 削除伝播: マスキング後テキストも消える。
	rec = doJSON(t, h, http.MethodDelete,
		"/v1/admin/coaching/health-review/"+itemID.String(), tadmin, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("purge %d %s", rec.Code, rec.Body.String())
	}
	var masked string
	var status string
	if err := pool.QueryRow(ctx,
		`SELECT masked_text, status FROM health_review_items WHERE id = $1`, itemID).
		Scan(&masked, &status); err != nil {
		t.Fatal(err)
	}
	if masked != "" || status != "deleted" {
		t.Fatalf("after purge masked=%q status=%q", masked, status)
	}
}

// 収集と共有は別kindで記録され、別々に判定できる。
func TestHealthConsentSeparateKinds(t *testing.T) {
	h := setup(t)
	user := uuid.New()
	tok := token(t, user)
	if rec := doJSON(t, h, http.MethodGet, "/v1/me", tok, nil); rec.Code != http.StatusOK {
		t.Fatalf("me %d", rec.Code)
	}
	rec := doJSON(t, h, http.MethodPost, "/v1/me/health-consent", tok,
		map[string]any{"collection": true, "sharing": false, "language": "en"})
	if rec.Code != http.StatusOK {
		t.Fatalf("consent %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		CollectionGranted bool `json:"collection_granted"`
		SharingGranted    bool `json:"sharing_granted"`
		CanCollect        bool `json:"can_collect"`
		CanShare          bool `json:"can_share"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.CollectionGranted || out.SharingGranted || !out.CanCollect || out.CanShare {
		t.Fatalf("consent = %+v", out)
	}
	rec = doJSON(t, h, http.MethodGet, "/v1/me/health-consent", tok, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get consent %d", rec.Code)
	}
}
