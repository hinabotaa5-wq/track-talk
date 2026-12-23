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
// - カウンタ自体（8件警告・10件停止・期間・fail-closed）は変えない。ここは知らせると表示するだけ。
// - 止まった理由は4つに分ける：10件到達（limit_reached）・露出期間の終了（window_ended）・
//   露出期間の未開始（not_started）・集計障害（aggregation_error）。集計障害は10件到達と混同しない。
// - 通知は同じ停止状態で繰り返し送らない。10件到達・期間終了は露出期間（started_at）ごとに1通で、
//   mail_sends の冪等キーで重ねない。期間を開始し直すと新しいキーになり、再び止まれば新たに送る。
// - 集計障害のときは DB を使えない前提なので、冪等キー（DB）を使わずプロセス内メモリで1回にまとめる。
//   集計が成功したら障害の状態を戻し、次に障害になったら新たに送る（インスタンスごとに最大1通）。
// - 解除の条件は変えない（自動再開の条件を緩めない・手動解除ボタンを作らない）。

const (
	usExposureHaltLimit       = "limit_reached"
	usExposureHaltWindow      = "window_ended"
	usExposureHaltNotStarted  = "not_started"
	usExposureHaltAggregation = "aggregation_error"
)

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
	case errors.Is(err, errUSExposureWindow):
		return usExposureHaltWindow
	case errors.Is(err, errUSExposureNotStarted):
		return usExposureHaltNotStarted
	}
	return ""
}

// usExposureHaltState は今の状態から露出カウンタの停止理由を返す（管理画面の表示用）。止まっていなければ ""。
func usExposureHaltState(state db.UsExposureState, count int64, now time.Time) string {
	switch {
	case state.StartedAt == nil:
		return usExposureHaltNotStarted
	case !now.Before(state.StartedAt.Add(usExposureWindow)):
		return usExposureHaltWindow
	case count >= int64(state.LimitCount):
		return usExposureHaltLimit
	}
	return ""
}

// usExposureReleaseCondition は停止理由ごとの解除の条件（現行の仕組みのまま）。
func usExposureReleaseCondition(reason string) string {
	switch reason {
	case usExposureHaltLimit:
		return "支払い画面が失効した未払い分は自動で解放され、件数が上限を下回れば再開します。それ以外は、運営者が露出期間を開始し直す（件数を0に戻す）まで止まります。"
	case usExposureHaltWindow:
		return "自動では再開しません。運営者が露出期間を開始し直すまで止まります。"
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
	state, serr := s.q.GetUSExposureState(notifyCtx)
	if serr != nil {
		slog.Error("us exposure halt state", "reason", reason, "err", serr)
		s.noteUSExposureAggregationFailure(notifyCtx, serr)
		return
	}
	var key, subject, body string
	release := usExposureReleaseCondition(reason)
	switch reason {
	case usExposureHaltLimit:
		subject = "米国露出が上限に達し、米国の注文を止めました"
		body = fmt.Sprintf("停止理由：10件到達（露出上限 %d件／168時間）。新しい米国の注文を受け付けていません。%s", state.LimitCount, usExposureWindowText(state))
	case usExposureHaltWindow:
		subject = "米国露出の期間が終わり、米国の注文を止めました"
		body = "停止理由：露出期間（168時間）の終了。新しい米国の注文を受け付けていません。" + usExposureWindowText(state)
	case usExposureHaltNotStarted:
		subject = "米国露出の期間が未開始のため、米国の注文を止めています"
		body = "停止理由：露出期間の起点が未記録（fail-closed）。新しい米国の注文を受け付けていません。"
	}
	if state.StartedAt != nil {
		key = "us-exposure-halt-" + reason + "-" + state.StartedAt.UTC().Format(time.RFC3339Nano)
	} else {
		key = "us-exposure-halt-" + reason + "-" + state.UpdatedAt.UTC().Format(time.RFC3339Nano)
	}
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

func usExposureWindowText(state db.UsExposureState) string {
	if state.StartedAt == nil {
		return ""
	}
	jst := time.FixedZone("JST", 9*60*60)
	return fmt.Sprintf("露出期間：%s〜%s（日本時間）。",
		state.StartedAt.In(jst).Format("2006-01-02 15:04"),
		state.StartedAt.Add(usExposureWindow).In(jst).Format("2006-01-02 15:04"))
}
