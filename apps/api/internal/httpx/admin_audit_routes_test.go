package httpx_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/httpx"
)

// 運営の書き込みのうち、URL に対象の ID を持たないルート（本体 #1420 OBS-1）。
// source=request の後追い記録では対象（target_type/target_id）が NULL になるので、
// 作成系などは source=handler で対象つきに記録し、残すものは理由つきでここに並べる。
// ルートを足し引きしたらこの表も直す（直さないとこのテストが落ちる）。
var adminWriteRoutesWithoutTarget = map[string]string{
	// source=handler で対象つきに記録するもの（本体 #1420）。
	"POST /v1/admin/coaching/invite-codes":             "handler: coach_invite（作ったコード）",
	"POST /v1/admin/products":                          "handler: product（作った商品の ID）",
	"POST /v1/admin/announcements":                     "handler: announcement（本文の id）",
	"POST /v1/admin/coaching/retention-hold":           "handler: review_request / coaching_contract（本文の id）",
	"POST /v1/admin/coaching/health-hold":              "handler: review_request（本文の request_id）",
	"POST /v1/admin/coaching/payouts/manual":           "handler: coach（本文の coach_id）",
	"POST /v1/admin/coaching/payouts/withdrawn-manual": "handler: coach_payout（退会済み未送金の精算記録）",
	"POST /v1/admin/ops/sales-stop":                    "handler: sales（Tier1停止、理由つき）",
	"POST /v1/admin/ops/sales-resume":                  "handler: sales（再開、チェックリストつき）",
	"POST /v1/admin/tax-calendar/obligations":          "handler: tax_obligation（本文の source_key）",
	"POST /v1/admin/tax-calendar/basis-records":        "handler: tax_basis（本文の kind）",
	"POST /v1/admin/tax-calendar/payment-assessment":   "request: 支払い前判定の読み取り専用で記録対象なし",
	"POST /v1/admin/tax-calendar/deposits":             "handler: tax_obligation（本文の obligation_id）",
	"POST /v1/admin/tax-calendar/deadline-check":       "handler: tax_calendar（期限一括確認）",
	"POST /v1/admin/sales-tax/nexus-check":             "handler: sales_tax（nexus一括監視）",
	"POST /v1/admin/sales-tax/liability":               "handler: sales_tax_state（本文の state）",
	"POST /v1/admin/coaching/rewards/accrue":           "handler: coach_reward_record（作った報酬記録の ID）",
	"POST /v1/admin/coaching/remittances":              "handler: coach_remittance（作った送金記録の ID）",
	"POST /v1/admin/coaching/remittances/wise":         "handler: coach_remittance（Wise送金の記録）",
	"POST /v1/admin/coaching/fraud/evidence":           "handler: fraud_evidence（本文の order_id）",
	"POST /v1/admin/coaching/fraud/refund-guard":       "handler: fraud_refund_guard（本文の order_id）",
	// source=request のまま、対象 NULL で残すもの。
	"PUT /v1/admin/meet-sessions":                        "request: 大会の日程表を丸ごと置き換える一括操作で、対象が1件に決まらない",
	"PUT /v1/admin/meet-resources":                       "request: 大会の資料一覧を丸ごと置き換える一括操作で、対象が1件に決まらない",
	"POST /v1/admin/coach-profile-translations/backfill": "request: 未翻訳分をまとめて翻訳する一括処理で、対象が1件に決まらない",
	"POST /v1/admin/post-translations/backfill":          "request: 同上（投稿の翻訳）",
	"POST /v1/admin/coaching-translations/backfill":      "request: 同上（コーチングの翻訳）",
	"POST /v1/admin/announcements/test":                  "request: 運営者自身にだけ届く試し送信で、作るものの記録は要らない",
	"POST /v1/admin/ops/alert-test":                      "request: 設定済みの宛先への警告メールの試験送信で、作るものの記録は要らない（本体 #2177）",
	"POST /v1/admin/coaching/payouts/run":                "request: 送金対象をまとめて処理する一括操作で、外部への送金は巻き戻せない（送金ごとの記録は coach_payouts）",
	"POST /v1/admin/launch-gates/tier1":                  "request: Tier1停止状態そのものの変更で、対象が1件に決まらない（A23）",
	"POST /v1/admin/us-exposure/start":                   "request: 露出期間の開始で、対象が1件に決まらない（本体 #1903）",
	"POST /v1/admin/us-exposure/cutoff":                  "request: 自動遮断の発令で、対象が1件に決まらない（本体 #1903）",
	"POST /v1/admin/us-exposure/cutoff/release":          "request: 自動遮断の解除で、対象が1件に決まらない（本体 #1903）",
	"POST /v1/admin/us-exposure/cost-events":             "request: コスト記録の追加で、対象が1件に決まらない（本体 #1903）",
	"POST /v1/admin/ttm-rates/backfill":                  "request: 対象は本文の公表日範囲で、再記録自体が order_record_events に残る（#1754）",
	"POST /v1/admin/ttm-rates/import":                    "request: 対象は本文の CSV の公表日で、取込自体が ttm_rates に残る（#1754）",
	"POST /v1/admin/accounting/reconcile":                "handler: accounting（対象は本文の明細期間、実行記録は accounting_reconciliation_runs に残る、#1754）",
	"POST /v1/admin/video-scans/run":                     "request: 対象動画は本文の public_id で、検査状態の記録自体が video_scan_states に残る（A22）",
	"POST /v1/admin/video-scans/result":                  "request: 対象動画は本文の public_id で、検査状態の記録自体が video_scan_states に残る（A22）",
}

func TestAdminWriteRoutesWithoutTargetAreListed(t *testing.T) {
	h := httpx.New(config.Config{}, nil, nil)
	routes, ok := h.(chi.Routes)
	if !ok {
		t.Fatalf("handler is %T, not chi.Routes", h)
	}
	var got []string
	err := chi.Walk(routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions {
			return nil
		}
		if !strings.Contains(route, "/admin/") || strings.Contains(route, "{") {
			return nil
		}
		got = append(got, method+" "+route)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	var want []string
	for k := range adminWriteRoutesWithoutTarget {
		want = append(want, k)
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("URL に対象の ID を持たない運営の書き込みルートが表と違う\n got: %q\nwant: %q", got, want)
	}
}
