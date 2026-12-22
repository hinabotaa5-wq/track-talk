package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/claude"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/mail"
	"github.com/hinata/track-talk/apps/api/internal/openai"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// 米国露出上限（10件/168時間）と自動遮断（本体 #1903）。
// - カウンタは米国Checkout注文作成のトランザクション内で同期的に数える。
//   注文ID単位で、リトライ・返金・キャンセルで戻さない。ただし支払い画面の
//   失効が確定した未払い注文の意図は解放する（本体 #2179）。支払済みは戻さない。
// - 露出期間の起点が未記録の間は米国の注文を作らせない（fail-closed、本体 #2067）。
//   スイッチ OFF の間はゲートで先に止まる。ON の手順は「起点を記録→スイッチON」。
// - 遮断中は新規米国販売を止める（履行・返金は止めない）。
//   コスト異常の遮断では翻訳生成も止める。
// - 解除・期間開始は運営者（管理者）のみ。自動再開しない。

const (
	usExposureWindow    = 168 * time.Hour
	usExposureWarnAt    = 8
	costCutoffHourlyYen = 100.0
	// usdToYen は API 料金（USD）を円に換える保守的な換算レート（本体 #2067）。多めに数えて早めに止める。
	usdToYen = 200.0
)

// claudePrice はモデル別の料金（USD／100万トークン）。表にないモデルは unknownClaudePrice で数える。
// 長い入力（longInputOver トークン超）で単価が上がるモデルは、その呼び出しだけ long の単価で数える（本体 #2073）。
// 料金が変わったら直す（本体 #2067）。
type claudePrice struct {
	input, output float64
	// longInputOver が 0 より大きいとき、入力がそれを超えた呼び出しは longInput・longOutput で数える。
	longInputOver         int64
	longInput, longOutput float64
}

var claudePrices = map[string]claudePrice{
	"claude-haiku-5-5":  {input: 0.10, output: 0.50, longInputOver: 100_000, longInput: 0.50, longOutput: 2.50},
	"claude-sonnet-5-5": {input: 2, output: 10},
	"claude-sonnet-5":   {input: 2, output: 10},
	"claude-opus-5-5":   {input: 4, output: 20},
	"claude-opus-5":     {input: 5, output: 25},
}

// unknownClaudePrice は表の最高単価以上（Fable 5.1 と同じ）。
var unknownClaudePrice = claudePrice{input: 10, output: 50}

// openaiPrice は翻訳（OpenAI）の1Mトークンあたりの米ドル単価。
// 推論トークンは出力として課金されるので output で数える（usage.output_tokens は推論分を含む）。
// キャッシュ入力（Terra は $0.05）の割引は数えず、入力は全量を input で数える。キャッシュ書き込みは
// 別料金で usage に件数が出ないため、割引を入れると換算が実額より小さくなり得る（遮断の判定は過大側に倒す）。
// 料金が変わったら直す（2026-12-23 確認：gpt-6.1-terra 入力 $1・キャッシュ入力 $0.05・出力 $5）。
type openaiPrice struct {
	input, output float64
}

var openaiPrices = map[string]openaiPrice{
	"gpt-6.1-terra": {input: 1, output: 5},
}

// unknownOpenAIPrice は表にないモデル（TRANSLATION_MODEL の上書きなど）。Claude の不明時と同じ高い単価で数え、過小にしない。
var unknownOpenAIPrice = openaiPrice{input: 10, output: 50}

var (
	errUSExposureUserLimit  = errors.New("unpaid US exposure limit reached")
	errUSExposureLimit      = errors.New("us exposure limit reached")
	errUSExposureWindow     = errors.New("us exposure window ended")
	errUSExposureNotStarted = errors.New("us exposure window not started")
	errUSAutoCutoff         = errors.New("us auto cutoff active")
	errTranslationCutoff    = errors.New("translation stopped by cost cutoff")
)

const usExposureUnpaidPerUser = 2

// claimUSExposureIntent は注文作成tx内で購入意図を1件数える。
// 戻り値 warn は8件警告を送るべき場合に true。
// 期間未開始（起点未記録）なら errUSExposureNotStarted で止める。障害時もエラーを返し呼び出し側で止める（fail-closed）。
func (s *Server) claimUSExposureIntent(ctx context.Context, q *db.Queries, owner uuid.UUID, orderID string, now time.Time) (warn bool, err error) {
	state, err := q.GetUSExposureStateForUpdate(ctx)
	if err != nil {
		return false, err
	}
	if state.StartedAt == nil {
		return false, errUSExposureNotStarted
	}
	if !now.Before(state.StartedAt.Add(usExposureWindow)) {
		return false, errUSExposureWindow
	}
	// 期間行のロック下で再送を除外し、利用者別、全体の順で数える。
	exists, err := usExposureIntentExists(ctx, q, orderID)
	if err != nil || exists {
		return false, err
	}
	unpaid, err := q.CountUnpaidUSExposureIntentsForUser(ctx, owner)
	if err != nil {
		return false, err
	}
	if unpaid >= usExposureUnpaidPerUser {
		return false, errUSExposureUserLimit
	}
	count, err := q.CountUSExposureIntents(ctx)
	if err != nil {
		return false, err
	}
	if count >= int64(state.LimitCount) {
		return false, errUSExposureLimit
	}
	inserted, err := q.InsertUSExposureIntent(ctx, orderID)
	if err != nil {
		return false, err
	}
	if inserted == 0 {
		return false, nil
	}
	if count+1 >= usExposureWarnAt && state.WarnedAt == nil {
		marked, err := q.MarkUSExposureWarned(ctx)
		if err != nil {
			return false, err
		}
		warn = marked > 0
	}
	return warn, nil
}

func usExposureIntentExists(ctx context.Context, q *db.Queries, orderID string) (bool, error) {
	return q.USExposureIntentExists(ctx, orderID)
}

// releaseUSExposureIntent は支払い画面の失効が確定した注文の露出意図を解放する（本体 #2179）。
// 未払いの意図だけを消すため、支払済み注文では何も起きず、繰り返し呼んでも二重に減らない。
// 呼び出し側はCheckout行をロックしたトランザクション内で、失効確定後に呼ぶこと
// （完了処理も同じ行を先にロックするため、支払い確定と競合しない）。
func releaseUSExposureIntent(ctx context.Context, q *db.Queries, orderID string) error {
	_, err := q.DeleteUnpaidUSExposureIntent(ctx, orderID)
	return err
}

// requireUSAutoCutoffOpen は遮断中なら errUSAutoCutoff を返す。
// 状態が読めない場合はエラーを返し販売を止める（fail-closed）。
func (s *Server) requireUSAutoCutoffOpen(ctx context.Context, q *db.Queries) error {
	state, err := q.GetUSAutoCutoffState(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return errUSAutoCutoff
	}
	if err != nil {
		return err
	}
	if state.Active {
		return errUSAutoCutoff
	}
	return nil
}

// translationCutoffActive はコスト異常遮断で翻訳生成を止めるべきかを返す。
// 読めない場合は止める側に倒す（コスト枯渇防止）。
func (s *Server) translationCutoffActive(ctx context.Context) bool {
	state, err := s.q.GetUSAutoCutoffState(ctx)
	if err != nil {
		return true
	}
	return state.Active && state.TriggerKind == "cost_anomaly"
}

// recordCostEvent は従量コストを記録し、直近1時間合計が上限を超えたら
// 自動遮断する。記録・集計に失敗したら遮断する側に倒す（本体 #2067）。呼び出し元は失敗させない。
func (s *Server) recordCostEvent(ctx context.Context, kind string, amountYen float64) {
	if amountYen <= 0 {
		return
	}
	var amount pgtype.Numeric
	if err := amount.Scan(fmt.Sprintf("%.4f", amountYen)); err != nil {
		slog.Warn("cost event amount", "err", err)
		return
	}
	if err := s.q.InsertCostEvent(ctx, db.InsertCostEventParams{Kind: kind, AmountYen: amount}); err != nil {
		slog.Error("cost event insert", "kind", kind, "err", err)
		s.activateCostCutoff(ctx, "従量コストを計測できません（記録に失敗しました）")
		return
	}
	s.checkCostCutoff(ctx)
}

func (s *Server) checkCostCutoff(ctx context.Context) {
	sum, err := s.q.SumCostEventsSince(ctx, s.now().Add(-time.Hour))
	if err != nil {
		slog.Error("cost event sum", "err", err)
		s.activateCostCutoff(ctx, "従量コストを計測できません（直近1時間の集計に失敗しました）")
		return
	}
	total, err := numericToFloat(sum)
	if err != nil {
		slog.Error("cost event sum parse", "err", err)
		s.activateCostCutoff(ctx, "従量コストを計測できません（直近1時間の集計を読めません）")
		return
	}
	if total <= costCutoffHourlyYen {
		return
	}
	s.activateCostCutoff(ctx, fmt.Sprintf("直近1時間の従量コスト合計 %.2f円が上限 %.0f円を超えました", total, costCutoffHourlyYen))
}

// activateCostCutoff はコスト異常の遮断を有効にし、運営者へ知らせる。既に遮断中なら何もしない。
func (s *Server) activateCostCutoff(ctx context.Context, reason string) {
	state, err := s.q.GetUSAutoCutoffState(ctx)
	if err == nil && state.Active {
		return
	}
	if _, err := s.q.ActivateUSAutoCutoff(ctx, db.ActivateUSAutoCutoffParams{
		TriggerKind: "cost_anomaly", Reason: reason, UpdatedBy: "auto",
	}); err != nil {
		slog.Error("auto cutoff activate", "err", err)
		return
	}
	s.notifyUSExposureOperator(ctx, "自動遮断が作動しました", reason+"。米国購入と翻訳生成を止めています。解除は運営者のみが行えます。")
}

// recordClaudeUsage は Claude API の1回の呼び出しの費用を、応答のモデルと使ったトークン数から記録する（本体 #2067）。
// 成功・拒否・切れた応答のどれも数える。claude.Client.OnUsage から呼ばれる。
func (s *Server) recordClaudeUsage(ctx context.Context, usage claude.Usage) {
	// 呼び出し元の取り消し・時間切れで記録を落とさない。
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	s.recordCostEvent(recordCtx, "translation", claudeUsageYen(usage))
}

func claudeUsageYen(usage claude.Usage) float64 {
	price, ok := claudePrices[usage.Model]
	if !ok {
		price = unknownClaudePrice
	}
	in, out := price.input, price.output
	if price.longInputOver > 0 && usage.InputTokens > price.longInputOver {
		in, out = price.longInput, price.longOutput
	}
	usd := (float64(usage.InputTokens)*in + float64(usage.OutputTokens)*out) / 1_000_000
	return usd * usdToYen
}

// recordOpenAIUsage は翻訳（OpenAI）の1回の呼び出しの費用を記録する。成功・拒否・切れた応答のどれも数える。
// 自動遮断（直近1時間の合計が上限超えで米国購入 OFF＋翻訳停止）は Claude 分と同じ cost_events で合算される。
func (s *Server) recordOpenAIUsage(ctx context.Context, usage openai.Usage) {
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	s.recordCostEvent(recordCtx, "translation", openaiUsageYen(usage))
}

func openaiUsageYen(usage openai.Usage) float64 {
	price, ok := openaiPrices[usage.Model]
	if !ok {
		price, ok = openaiPrices[openaiBaseModel(usage.Model)]
	}
	if !ok {
		price = unknownOpenAIPrice
	}
	out := usage.OutputTokens
	// 推論トークンは出力の内数。万一 output_tokens が推論分を含まない形で返っても過小にしない。
	if usage.ReasoningTokens > out {
		out = usage.ReasoningTokens
	}
	usd := (float64(usage.InputTokens)*price.input + float64(out)*price.output) / 1_000_000
	return usd * usdToYen
}

// openaiBaseModel は応答のモデル名の日付付きスナップショット（gpt-6.1-terra-2026-12-01）を元の名前に戻す。
func openaiBaseModel(model string) string {
	if len(model) > 11 && model[len(model)-11] == '-' {
		tail := model[len(model)-10:]
		if len(tail) == 10 && tail[4] == '-' && tail[7] == '-' {
			return model[:len(model)-11]
		}
	}
	return model
}

func numericToFloat(n pgtype.Numeric) (float64, error) {
	f, err := n.Float64Value()
	if err != nil {
		return 0, err
	}
	return f.Float64, nil
}

func (s *Server) notifyUSExposureOperator(ctx context.Context, subject, text string) {
	msg := mail.Message{Subject: "[TrackTalk] " + subject, Text: text + "\n管理画面：" + s.operatorAdminLink()}
	s.notifyOperatorNotice(ctx, msg, "us-exposure-"+subject+"-"+s.now().UTC().Format("20060102150405"), "kind", "us_exposure")
}

// --- 管理API ---

func (s *Server) adminUSExposure(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	ctx := r.Context()
	state, err := s.q.GetUSExposureState(ctx)
	if err != nil {
		MapDBError(w, err)
		return
	}
	count, err := s.q.CountUSExposureIntents(ctx)
	if err != nil {
		MapDBError(w, err)
		return
	}
	cutoff, err := s.q.GetUSAutoCutoffState(ctx)
	if err != nil {
		MapDBError(w, err)
		return
	}
	sum, err := s.q.SumCostEventsSince(ctx, s.now().Add(-time.Hour))
	if err != nil {
		MapDBError(w, err)
		return
	}
	users, err := s.q.ListUSExposureUsers(ctx)
	if err != nil {
		MapDBError(w, err)
		return
	}
	total, _ := numericToFloat(sum)
	var windowEndsAt any
	if state.StartedAt != nil {
		windowEndsAt = state.StartedAt.Add(usExposureWindow)
	}
	JSON(w, http.StatusOK, map[string]any{
		"users": users, "started_at": state.StartedAt, "window_ends_at": windowEndsAt,
		"limit_count": state.LimitCount, "count": count,
		"warned_at":     state.WarnedAt,
		"cutoff_active": cutoff.Active, "cutoff_trigger": cutoff.TriggerKind,
		"cutoff_reason": cutoff.Reason, "cutoff_activated_at": cutoff.ActivatedAt,
		"cost_last_hour_yen": total, "cost_cutoff_hourly_yen": costCutoffHourlyYen,
		"us_purchase_enabled": s.cfg.USPurchaseEnabled,
	})
}

// adminStartUSExposure は露出期間を開始（再開始）し、件数を0に戻す。
func (s *Server) adminStartUSExposure(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var state db.UsExposureState
	err := s.tx(r.Context(), func(q *db.Queries) error {
		// 新規申込みと同じ順序で期間行をロックし、旧期間の意図の混入を防ぐ。
		if _, err := q.GetUSExposureStateForUpdate(r.Context()); err != nil {
			return err
		}
		if err := q.ClearUSExposureIntents(r.Context()); err != nil {
			return err
		}
		var err error
		state, err = q.StartUSExposure(r.Context(), admin.ID.String())
		return err
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{
		"started_at": state.StartedAt, "window_ends_at": state.StartedAt.Add(usExposureWindow),
		"limit_count": state.LimitCount, "count": 0,
	})
}

func (s *Server) adminActivateUSCutoff(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	var req struct {
		Trigger string `json:"trigger"`
		Reason  string `json:"reason"`
	}
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	trigger := strings.TrimSpace(req.Trigger)
	switch trigger {
	case "cost_anomaly", "payment_mismatch", "leak_suspected", "finding_a", "finding_b", "manual":
	default:
		FieldError(w, map[string]string{"trigger": "遮断理由の種類を選んでください"})
		return
	}
	row, err := s.q.ActivateUSAutoCutoff(r.Context(), db.ActivateUSAutoCutoffParams{
		TriggerKind: trigger, Reason: strings.TrimSpace(req.Reason), UpdatedBy: admin.ID.String(),
	})
	if err != nil {
		MapDBError(w, err)
		return
	}
	s.notifyUSExposureOperator(r.Context(), "自動遮断を発令しました", "種類："+trigger+"。米国購入を止めています。解除は運営者のみが行えます。")
	JSON(w, http.StatusOK, row)
}

func (s *Server) adminReleaseUSCutoff(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	row, err := s.q.ReleaseUSAutoCutoff(r.Context(), admin.ID.String())
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, row)
}

func (s *Server) adminRecordCostEvent(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	var req struct {
		Kind      string  `json:"kind"`
		AmountYen float64 `json:"amount_yen"`
	}
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	switch req.Kind {
	case "translation", "mail", "storage":
	default:
		FieldError(w, map[string]string{"kind": "コストの種類を選んでください"})
		return
	}
	if req.AmountYen <= 0 {
		FieldError(w, map[string]string{"amount_yen": "金額を入力してください"})
		return
	}
	s.recordCostEvent(r.Context(), req.Kind, req.AmountYen)
	sum, err := s.q.SumCostEventsSince(r.Context(), s.now().Add(-time.Hour))
	if err != nil {
		MapDBError(w, err)
		return
	}
	total, _ := numericToFloat(sum)
	cutoff, err := s.q.GetUSAutoCutoffState(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{
		"cost_last_hour_yen": total, "cutoff_active": cutoff.Active,
	})
}
