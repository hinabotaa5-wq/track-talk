package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/mail"
)

// 米国露出カウンタで米国注文が止まったことを運営者に見えるようにする（実行プロンプト A、2026-12-23）。
// 上限到達時に記録した updated_at を使い、同じ停止の通知を1通にまとめる。
// - 集計障害のときは DB を使えない前提なので、冪等キー（DB）を使わずプロセス内メモリで1回にまとめる。
//   集計が成功したら障害の状態を戻し、次に障害になったら新たに送る（インスタンスごとに最大1通）。

const (
	usExposureHaltLimit       = "limit_reached"
	usExposureHaltNotStarted  = "not_started"
	usExposureHaltAggregation = "aggregation_error"
)

// 判定時の行を通知に渡す。ロック解放後に別の停止が始まってもキーが混ざらない。
type usExposureBlocked struct {
	cause error
	state db.UsExposureState
}

func (e *usExposureBlocked) Error() string { return e.cause.Error() }
func (e *usExposureBlocked) Unwrap() error { return e.cause }

// usExposureAggregationError は露出カウンタの集計（DB の読み書き）に失敗して米国注文を止めたことを表す。
// 呼び出し側の応答は従来どおり（中身のエラーで判定する）で、通知と表示の区別にだけ使う。
type usExposureAggregationError struct{ err error }

func (e *usExposureAggregationError) Error() string {
	return "us exposure aggregation failed: " + e.err.Error()
}

func (e *usExposureAggregationError) Unwrap() error { return e.err }

func wrapUSExposureAggregation(err error) error {
	if err == nil {
		return nil
	}
	return &usExposureAggregationError{err: err}
}

// usExposureAggregationMonitor は集計障害の通知状態（プロセス内メモリ）。ゼロ値のまま使える。
type usExposureAggregationMonitor struct {
	mu       sync.Mutex
	since    time.Time // 今の障害が始まった時刻。ゼロなら障害中ではない。
	notified bool      // 今の障害について運営者へ送り終えたか。
}

// fail は障害を記録し、運営者へ送るべきなら true を返す（同じ障害の間は1回だけ）。
func (m *usExposureAggregationMonitor) fail(now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.since.IsZero() {
		m.since = now
	}
	if m.notified {
		return false
	}
	m.notified = true
	return true
}

// sendFailed は送信に失敗したとき、次の障害で送り直せるよう印を戻す。
func (m *usExposureAggregationMonitor) sendFailed() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.notified = false
}

// recover は集計が成功したときに呼ぶ。障害の状態を戻す。
func (m *usExposureAggregationMonitor) recover() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.since = time.Time{}
	m.notified = false
}

// failingSince は今の障害が始まった時刻（このインスタンスで観測したもの）。障害中でなければ false。
func (m *usExposureAggregationMonitor) failingSince() (time.Time, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.since, !m.since.IsZero()
}

// usExposureHaltReasonOf は露出カウンタが米国注文を止めた理由を返す。カウンタ以外の理由なら ""。
func usExposureHaltReasonOf(err error) string {
	var agg *usExposureAggregationError
	switch {
	case errors.As(err, &agg):
		return usExposureHaltAggregation
	case errors.Is(err, errUSExposureLimit):
		return usExposureHaltLimit
	case errors.Is(err, errUSExposureNotStarted):
		return usExposureHaltNotStarted
	}
	return ""
}

// usExposureHaltState は今の状態から露出カウンタの停止理由を返す（管理画面の表示用）。止まっていなければ ""。
func usExposureHaltState(state db.UsExposureState, count int64) string {
	switch {
	case state.StartedAt == nil:
		return usExposureHaltNotStarted
	case count >= int64(state.LimitCount):
		return usExposureHaltLimit
	}
	return ""
}

// usExposureReleaseCondition は停止理由ごとの解除の条件（現行の仕組みのまま）。
func usExposureReleaseCondition(reason string) string {
	switch reason {
	case usExposureHaltLimit:
		return "時間経過や支払い画面の失効で直近168時間の件数が上限を下回ると、自動で再開します。"
	case usExposureHaltNotStarted:
		return "運営者が露出期間を開始するまで止まります。"
	case usExposureHaltAggregation:
		return "集計（データベースの読み書き）が回復すると自動で再開します。回復までは米国の注文を受け付けません（fail-closed）。"
	}
	return ""
}

// noteUSExposureResult は米国注文の準備（露出カウンタを含む）の結果を受け、
// 露出カウンタで止まったときは運営者へ知らせる。止まらなかった・集計できたときは集計障害の状態を戻す。
// 呼び出し元の応答は変えない。
func (s *Server) noteUSExposureResult(ctx context.Context, err error) {
	reason := usExposureHaltReasonOf(err)
	if err == nil || (reason != "" && reason != usExposureHaltAggregation) {
		// カウンタの集計まで成功している。
		s.usExposureAgg.recover()
	}
	if reason == "" {
		return
	}
	// 呼び出し元の取り消し・時間切れで通知を落とさない。
	notifyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if reason == usExposureHaltAggregation {
		s.noteUSExposureAggregationFailure(notifyCtx, err)
		return
	}
	var blocked *usExposureBlocked
	if !errors.As(err, &blocked) {
		return
	}
	state := blocked.state
	var subject, body string
	release := usExposureReleaseCondition(reason)
	switch reason {
	case usExposureHaltLimit:
		subject = "米国露出が上限に達し、米国の注文を止めました"
		body = fmt.Sprintf("停止理由：10件到達（直近168時間の露出上限 %d件）。新しい米国の注文を受け付けていません。", state.LimitCount)
	case usExposureHaltNotStarted:
		subject = "米国露出の期間が未開始のため、米国の注文を止めています"
		body = "停止理由：露出期間の起点が未記録（fail-closed）。新しい米国の注文を受け付けていません。"
	}
	key := "us-exposure-halt-" + reason + "-" + state.UpdatedAt.UTC().Format(time.RFC3339Nano)
	slog.Warn("us exposure halted", "reason", reason)
	msg := mail.Message{
		Subject: "[TrackTalk] " + subject,
		Text:    body + "\n解除の条件：" + release + "\n既存注文の履行・返金は止めていません。\n管理画面：" + s.operatorAdminLink(),
	}
	_ = s.notifyOperatorNotice(notifyCtx, msg, key, "kind", "us_exposure_halt")
}

// noteUSExposureAggregationFailure は集計障害で米国注文を止めたことを、同じ障害の間は1回だけ運営者へ知らせる。
// DB に頼らず送る（冪等キーなし）。
func (s *Server) noteUSExposureAggregationFailure(ctx context.Context, err error) {
	if errors.Is(err, context.Canceled) {
		// 利用者の取り消しは障害ではない。
		return
	}
	slog.Error("us exposure aggregation failed", "err", err)
	if !s.usExposureAgg.fail(s.now()) {
		return
	}
	msg := mail.Message{
		Subject: "[TrackTalk] 米国露出カウンタを集計できず、米国の注文を止めています",
		Text: "停止理由：集計障害（露出カウンタの読み書きに失敗。10件到達ではありません）。fail-closed のため新しい米国の注文を受け付けていません。\n" +
			"解除の条件：" + usExposureReleaseCondition(usExposureHaltAggregation) + "\n" +
			"この通知は障害が続く間は繰り返しません（集計が一度回復したあと再び失敗したら、改めて送ります）。\n既存注文の履行・返金は止めていません。\n管理画面：" + s.operatorAdminLink(),
	}
	if serr := s.notifyOperatorNotice(ctx, msg, "", "kind", "us_exposure_halt"); serr != nil {
		s.usExposureAgg.sendFailed()
	}
}
