package httpx_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

// #2155: 米国居住者の最終段（USD 支払い画面作成）で止まる理由を、/v1/me/residence が
// 入力前に返す。判定は読み取りだけで、露出の intent・件数を増やさない。
func TestMyResidenceReportsUSClosedReasons(t *testing.T) {
	h, _ := setupStripeConfigWithProviders(t, func(cfg *config.Config) { cfg.USPurchaseEnabled = true; cfg.CoachingEnabled = true }, syntheticUSRates{}, syntheticTTM{})
	admin := adminToken(t, h)
	uid, tok := demoRequester(t, h, admin)
	registerTaxState(t, "KY")
	setTestResidence(t, uid, "US", "KY")
	setTestAdultAssessment(t, uid, "KY")
	seedUSConsents(t, uid)
	t.Cleanup(func() {
		// 他テストの前提（server_test の既定）に戻す。
		execSQLArgs(t, `UPDATE us_exposure_state SET started_at=now(), warned_at=NULL, limit_count=10000 WHERE id=1`)
		execSQLArgs(t, `UPDATE us_auto_cutoff_state SET active=false, trigger_kind='', reason='', activated_at=NULL WHERE id=1`)
	})

	residence := func() map[string]any {
		t.Helper()
		rec := doJSON(t, h, http.MethodGet, "/v1/me/residence", tok, nil)
		var out map[string]any
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
			t.Fatalf("residence %d %s", rec.Code, rec.Body)
		}
		return out
	}
	expectClosed := func(want string) map[string]any {
		t.Helper()
		got := residence()
		if got["purchase_allowed"] != false || got["purchase_reason"] != want {
			t.Fatalf("want closed %s, got %v", want, got)
		}
		return got
	}
	intents := func() int64 {
		var n int64
		queryRowArgs(t, `SELECT count(*) FROM us_exposure_intents`, nil, &n)
		return n
	}

	// 6: すべて満たす米国成人は従来どおり購入可。5: 何度呼んでも intent は増えない。
	before := intents()
	for range 3 {
		if got := residence(); got["purchase_allowed"] != true || got["purchase_reason"] != "us_residence" || got["purchase_available_at"] != nil {
			t.Fatalf("open: %v", got)
		}
	}
	if after := intents(); after != before {
		t.Fatalf("intents %d -> %d: residence must not claim exposure", before, after)
	}

	// 4: 居住申告から24時間以内は解除予定時刻つきで閉じる。24時間後は購入可。
	declared := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	execSQLArgs(t, `UPDATE profile_residences SET declared_at=$2 WHERE user_id=$1`, uid, declared)
	got := expectClosed("residence_recently_changed")
	at, err := time.Parse(time.RFC3339, got["purchase_available_at"].(string))
	if err != nil || !at.Equal(declared.Add(24*time.Hour)) {
		t.Fatalf("available_at=%v err=%v want %v", got["purchase_available_at"], err, declared.Add(24*time.Hour))
	}
	execSQLArgs(t, `UPDATE profile_residences SET declared_at=now()-interval '25 hours' WHERE user_id=$1`, uid)
	if got := residence(); got["purchase_allowed"] != true {
		t.Fatalf("after 24h: %v", got)
	}

	// 1: 起点が古くても購入可。未開始なら購入不可。
	execSQLArgs(t, `UPDATE us_exposure_state SET started_at=now()-interval '169 hours' WHERE id=1`)
	if got := residence(); got["purchase_allowed"] != true {
		t.Fatalf("old start: %v", got)
	}
	execSQLArgs(t, `UPDATE us_exposure_state SET started_at=NULL WHERE id=1`)
	expectClosed("us_exposure_window")
	execSQLArgs(t, `UPDATE us_exposure_state SET started_at=now() WHERE id=1`)

	// 2: 露出件数が上限。
	marker := "closed-reason-" + uuid.NewString()
	execSQLArgs(t, `INSERT INTO us_exposure_intents (order_id) VALUES ($1)`, marker)
	t.Cleanup(func() { execSQLArgs(t, `DELETE FROM us_exposure_intents WHERE order_id=$1`, marker) })
	execSQLArgs(t, `UPDATE us_exposure_state SET limit_count=(SELECT count(*) FROM us_exposure_intents) WHERE id=1`)
	expectClosed("us_exposure_limit")
	execSQLArgs(t, "UPDATE us_exposure_intents SET counted_at=now()-interval '168 hours' WHERE order_id=$1", marker)
	if got := residence(); got["purchase_allowed"] != true {
		t.Fatalf("after expiry: %v", got)
	}
	execSQLArgs(t, `UPDATE us_exposure_state SET limit_count=10000 WHERE id=1`)

	// 3: 自動停止中は販売ゲートの理由。期間・件数より先に判定する（最終段と同じ順）。
	execSQLArgs(t, `UPDATE us_exposure_state SET started_at=NULL WHERE id=1`)
	execSQLArgs(t, `UPDATE us_auto_cutoff_state SET active=true, trigger_kind='test', reason='test', activated_at=now() WHERE id=1`)
	expectClosed("us_sale_gate")
	execSQLArgs(t, `UPDATE us_auto_cutoff_state SET active=false, trigger_kind='', reason='', activated_at=NULL WHERE id=1`)
	execSQLArgs(t, `UPDATE us_exposure_state SET started_at=now() WHERE id=1`)

	if got := residence(); got["purchase_allowed"] != true {
		t.Fatalf("reopened: %v", got)
	}
	if after := intents(); after != before+1 {
		t.Fatalf("intents %d -> %d: only the test marker may be added", before, after)
	}
}

// 6: 日本居住の応答は従来どおりで、米国向けの理由・解除予定時刻が付かない。
func TestMyResidenceJapanUnchanged(t *testing.T) {
	h := setup(t)
	admin := adminToken(t, h)
	jpID, jpTok := demoRequester(t, h, admin)
	setTestResidence(t, jpID, "JP", "")
	rec := doJSON(t, h, http.MethodGet, "/v1/me/residence", jpTok, nil)
	var jp map[string]any
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &jp) != nil {
		t.Fatalf("jp residence %d %s", rec.Code, rec.Body)
	}
	if jp["purchase_allowed"] != true || jp["purchase_reason"] != "jp_residence" || jp["purchase_available_at"] != nil {
		t.Fatalf("jp: %v", jp)
	}
}
