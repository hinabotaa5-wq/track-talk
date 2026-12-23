package httpx_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// operatorMailsWithSubject は運営者宛てに届いた、件名にその語を含むメール。
func operatorMailsWithSubject(sub string) []sentMail {
	testOutboxMu.Lock()
	defer testOutboxMu.Unlock()
	var out []sentMail
	for _, m := range testOutbox {
		if len(m.To) == 1 && m.To[0] == testOperatorNoticeTo && strings.Contains(m.Subject, sub) {
			out = append(out, m)
		}
	}
	return out
}

// 実行プロンプト A（2026-12-23）：露出カウンタの10件到達で米国注文が止まったら、運営者へ1回だけ知らせ、
// 管理画面の API で停止の有無・理由・解除の条件が分かる。窓から外れて再び止まれば新たに知らせる。
// 日本の注文は影響を受けない。
func TestUSExposureLimitHaltNotifiesOperatorOnce(t *testing.T) {
	fakeCoachingCloudinary(t)
	h, _ := setupStripeConfigWithSalesTax(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true }, syntheticUSRates{})
	admin := adminToken(t, h)
	coach, _ := onDutyCoach(t, h, admin)
	seedUSDCheckoutPrices(t, coach)
	uid, tok := demoRequester(t, h, admin)
	setTestResidence(t, uid, "US", "PA")
	setTestAdultAssessment(t, uid, "PA")
	seedUSConsents(t, uid)
	t.Cleanup(func() {
		// 他テストの前提（server_test の既定）に戻す。
		execSQLArgs(t, `UPDATE us_exposure_state SET started_at=now(), warned_at=NULL, limit_count=10000 WHERE id=1`)
	})

	execSQLArgs(t, "UPDATE us_exposure_state SET started_at=NULL WHERE id=1")
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/us-exposure/start", admin, nil); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "window_ends_at") {
		t.Fatalf("start %d %s", rec.Code, rec.Body)
	}
	// 今の件数を上限にして、次の新規注文が10件到達と同じ扱いで止まるようにする（閾値の判定は変えない）。
	execSQLArgs(t, `INSERT INTO us_exposure_intents (order_id) VALUES ($1)`, "halt-test-"+uuid.NewString())
	execSQLArgs(t, `UPDATE us_exposure_state SET started_at=now()-interval '30 days', warned_at=now(),
		limit_count=(SELECT count(*) FROM us_exposure_intents WHERE counted_at > now()-interval '168 hours') WHERE id=1`)

	const limitSubject = "米国露出が上限に達し"
	before := len(operatorMailsWithSubject(limitSubject))
	usOrder := func() *http.Response {
		t.Helper()
		body := addUSConsentBody(func() map[string]any {
			b := reviewBodyFor(t, h, tok)
			b["body_condition"] = "synthetic condition"
			b["method"] = "card"
			return b
		}())
		attachUSDQuote(t, h, tok, body, coach, "standard", "PA", false)
		rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", tok, body)
		return rec.Result()
	}
	expectHalted := func() {
		t.Helper()
		res := usOrder()
		if res.StatusCode != http.StatusConflict {
			t.Fatalf("US order while halted: %d", res.StatusCode)
		}
		var e struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.NewDecoder(res.Body).Decode(&e)
		// 利用者への応答は従来どおり（停止理由は利用者に出さない）。
		if e.Error.Code != "us_launch_gate_closed" {
			t.Fatalf("code=%q, want us_launch_gate_closed", e.Error.Code)
		}
	}

	// 1: 10件到達で止まり、運営者通知が1回だけ出て、理由が「10件到達」と分かる。
	expectHalted()
	mails := operatorMailsWithSubject(limitSubject)
	if len(mails) != before+1 {
		t.Fatalf("limit mails=%d, want %d", len(mails), before+1)
	}
	last := mails[len(mails)-1]
	if !strings.Contains(last.Text, "停止理由：10件到達") || !strings.Contains(last.Text, "解除の条件：") || strings.Contains(last.Text, "集計障害") {
		t.Fatalf("limit mail text %q", last.Text)
	}
	// 4: 停止が続いても通知は増えない。
	expectHalted()
	expectHalted()
	if n := len(operatorMailsWithSubject(limitSubject)); n != before+1 {
		t.Fatalf("repeated halt mails=%d, want %d", n, before+1)
	}

	// 6: 管理画面の API で現在値・停止有無・理由・解除の条件が分かる。
	status := func() map[string]any {
		t.Helper()
		rec := doJSON(t, h, http.MethodGet, "/v1/admin/us-exposure", admin, nil)
		var out map[string]any
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
			t.Fatalf("admin us-exposure %d %s", rec.Code, rec.Body)
		}
		return out
	}
	got := status()
	if got["halted"] != true || got["halt_reason"] != "limit_reached" || got["release_condition"] == "" ||
		got["count"] != got["limit_count"] || got["warn_at"] != float64(8) || got["aggregation_error_since"] != nil {
		t.Fatalf("admin status while halted: %v", got)
	}

	// 5: 日本向けの注文は止まらない。
	_, jpTok := demoRequester(t, h, admin)
	jpBody := reviewBodyFor(t, h, jpTok)
	jpBody["body_condition"] = "synthetic condition"
	jpBody["method"] = "card"
	if rec := doJSON(t, h, http.MethodPost, "/v1/coaching/requests", jpTok, jpBody); rec.Code != http.StatusCreated {
		t.Fatalf("JP order while US halted: %d %s", rec.Code, rec.Body)
	}

	if _, ok := got["window_ends_at"]; ok {
		t.Fatal("unexpected window end")
	}
	if rec := doJSON(t, h, http.MethodPost, "/v1/admin/us-exposure/start", admin, nil); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "us_exposure_already_started") {
		t.Fatalf("restart %d %s", rec.Code, rec.Body)
	}
	after := status()
	for _, k := range []string{"started_at", "warned_at", "count"} {
		if after[k] != got[k] {
			t.Fatalf("%s changed", k)
		}
	}
	expectHalted()
	execSQLArgs(t, "UPDATE us_exposure_intents SET counted_at=now()-interval '168 hours' WHERE order_id LIKE 'halt-test-%'")

	if got := status(); got["halted"] != false || got["halt_reason"] != "" {
		t.Fatalf("admin status after expiry: %v", got)
	}
	if res := usOrder(); res.StatusCode != http.StatusCreated {
		t.Fatalf("US order after expiry: %d", res.StatusCode)
	}
	expectHalted()
	if n := len(operatorMailsWithSubject(limitSubject)); n != before+2 {
		t.Fatalf("mails after re-halt=%d, want %d", n, before+2)
	}
	if got := status(); got["count"] != float64(1) || len(got["users"].([]any)) != 1 {
		t.Fatalf("current users: %v", got)
	}
	execSQLArgs(t, "UPDATE us_exposure_intents SET counted_at=now()-interval '168 hours'")
	if got := status(); got["count"] != float64(0) || (got["users"] != nil && len(got["users"].([]any)) != 0) {
		t.Fatalf("expired users: %v", got)
	}
}
