package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/jst"
	"github.com/jackc/pgx/v5"
)

// 定期ジョブの段隔離・実行記録（heartbeat）・失敗と停止の運営者アラート（本体 #1979）。
//
// tick（1分ごと）と storage cleanup（日次）は、段ごとに独立に実行し、1段の失敗で後続段を止めない。
// 実行の開始と結果を job_heartbeats に残し、持続する失敗と、実行そのものが止まったことを運営者へ知らせる。

const (
	jobCoachingTick   = "coaching_tick"
	jobStorageCleanup = "storage_cleanup"
)

// jobAlertPolicy は、ジョブごとのアラートの閾値。
type jobAlertPolicy struct {
	label string
	// 連続でこの回数失敗したら知らせる。
	failuresToAlert int
	// 失敗・停止のアラートを再送する最短間隔。
	resendEvery time.Duration
	// 最後の開始からこの時間を超えて次の実行が始まっていなければ、止まっているとみなす。
	staleAfter time.Duration
}

var jobAlertPolicies = map[string]jobAlertPolicy{
	// 1分ごと。一過性の1〜2分ではメールしない（連続3回＝約3分の持続失敗で知らせる）。
	// 失敗が続く間は60分に1回まで（送信枠を焼かない）。停止は10回分の欠落で知らせる（デプロイ時の数分では鳴らさない）。
	jobCoachingTick: {label: "コーチングの定期処理（1分ごと）", failuresToAlert: 3, resendEvery: 60 * time.Minute, staleAfter: 10 * time.Minute},
	// 日次。次回は翌日なので1回目の失敗で知らせる。手動の再実行を重ねても6時間に1回まで。
	// 停止は日次04:00＋12時間の猶予（36時間）で知らせる。
	jobStorageCleanup: {label: "保存データの日次削除", failuresToAlert: 1, resendEvery: 6 * time.Hour, staleAfter: 36 * time.Hour},
}

// jobStage は、定期ジョブの1段。
type jobStage struct {
	name string
	run  func(context.Context) error
}

// runJobStages は、段を順に実行する。1段が失敗しても後続段は実行し、失敗した段名を順に返す（成功時は空の配列）。
// エラー本文は応答に出さず、定数メッセージのログ（logMsg、属性 stage・err）にだけ残す。
func runJobStages(ctx context.Context, logMsg string, stages []jobStage) []string {
	failed := []string{}
	for _, st := range stages {
		if err := st.run(ctx); err != nil {
			slog.Error(logMsg, "stage", st.name, "err", err)
			failed = append(failed, st.name)
		}
	}
	return failed
}

// heartbeatCtx は、要求が切れても実行記録の書き込みは終えるための文脈。
func heartbeatCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
}

// startJobHeartbeat は、ジョブの開始を記録する。失敗しても段は実行する（best effort）。
func (s *Server) startJobHeartbeat(ctx context.Context, job string) {
	ctx, cancel := heartbeatCtx(ctx)
	defer cancel()
	if _, err := s.pool.Exec(ctx, `UPDATE job_heartbeats SET last_started_at=$2, updated_at=$2 WHERE job=$1`, job, s.now()); err != nil {
		slog.Error("job heartbeat update failed", "job", job, "err", err)
	}
}

type jobHeartbeat struct {
	LastSucceededAt     *time.Time
	ConsecutiveFailures int
	LastAlertedAt       *time.Time
	AlertActive         bool
}

// finishJobHeartbeat は、ジョブの結果を記録し、必要なら運営者へ知らせる。
// 記録自体に失敗しても、段の結果や HTTP ステータスは変えない（定数ログだけ残す）。
func (s *Server) finishJobHeartbeat(ctx context.Context, job string, failed []string) {
	ctx, cancel := heartbeatCtx(ctx)
	defer cancel()
	policy := jobAlertPolicies[job]
	now := s.now()
	var subject, text string
	err := func() error {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		// 行ロックで並行の tick と直列にし、アラートの送信枠（last_alerted_at）を送信前に確保する。
		var hb jobHeartbeat
		if err := tx.QueryRow(ctx, `SELECT last_succeeded_at, consecutive_failures, last_alerted_at, alert_active
FROM job_heartbeats WHERE job=$1 FOR UPDATE`, job).Scan(&hb.LastSucceededAt, &hb.ConsecutiveFailures, &hb.LastAlertedAt, &hb.AlertActive); err != nil {
			return err
		}
		if len(failed) == 0 {
			if _, err := tx.Exec(ctx, `UPDATE job_heartbeats SET last_succeeded_at=$2, consecutive_failures=0,
last_failed_stages='{}', alert_active=false, updated_at=$2 WHERE job=$1`, job, now); err != nil {
				return err
			}
			if hb.AlertActive {
				subject = policy.label + "が回復しました"
				text = jobAlertText(policy, nil, 0, &now) + "\n\n全段が成功しました。"
			}
			return tx.Commit(ctx)
		}
		failures := hb.ConsecutiveFailures + 1
		alert := failures >= policy.failuresToAlert && (hb.LastAlertedAt == nil || !now.Before(hb.LastAlertedAt.Add(policy.resendEvery)))
		if _, err := tx.Exec(ctx, `UPDATE job_heartbeats SET last_failed_at=$2, consecutive_failures=$3, last_failed_stages=$4,
last_alerted_at=CASE WHEN $5 THEN $2 ELSE last_alerted_at END, alert_active=alert_active OR $5, updated_at=$2 WHERE job=$1`,
			job, now, failures, failed, alert); err != nil {
			return err
		}
		if alert {
			subject = policy.label + "が失敗しています"
			text = jobAlertText(policy, failed, failures, hb.LastSucceededAt) +
				"\n\n失敗した段のエラーは Cloud Logging の ERROR ログ（stage 属性が段名）で確認してください。"
		}
		return tx.Commit(ctx)
	}()
	if err != nil {
		slog.Error("job heartbeat update failed", "job", job, "err", err)
		return
	}
	if subject != "" {
		s.sendJobAlert(ctx, job, subject, text, now)
	}
}

// checkJobHeartbeats は、定期ジョブが止まっていないかを見る（security check から15分ごと）。
// 最後の開始が閾値より古ければ、再送間隔を守って運営者へ知らせる。知らせた数を返す。
func (s *Server) checkJobHeartbeats(ctx context.Context) (int, error) {
	now := s.now()
	alerted := 0
	var errs []error
	for _, job := range []string{jobCoachingTick, jobStorageCleanup} {
		// コーチングを提供していない間は tick 自体が無い（404）ので、止まっているとはみなさない。
		if job == jobCoachingTick && !s.cfg.CoachingEnabled {
			continue
		}
		policy := jobAlertPolicies[job]
		var started time.Time
		var succeeded *time.Time
		// 判定と送信枠の確保を1文で行い、並行の見回りで二重に送らない。
		err := s.pool.QueryRow(ctx, `UPDATE job_heartbeats SET last_alerted_at=$2, alert_active=true, updated_at=$2
WHERE job=$1 AND last_started_at < $2::timestamptz - $3::interval
  AND (last_alerted_at IS NULL OR last_alerted_at <= $2::timestamptz - $4::interval)
RETURNING last_started_at, last_succeeded_at`, job, now, policy.staleAfter, policy.resendEvery).Scan(&started, &succeeded)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		slog.Error("job heartbeat stale", "job", job, "last_started_at", started)
		text := fmt.Sprintf("%s\n最後の開始: %s（%s以上、次の実行が始まっていません）",
			jobAlertText(policy, nil, 0, succeeded), jstText(started), staleText(policy.staleAfter)) +
			"\n\nCloud Scheduler のジョブ、秘密のヘッダー、API の稼働を確認してください。"
		if s.sendJobAlert(ctx, job, policy.label+"が止まっています", text, now) {
			alerted++
		}
	}
	return alerted, errors.Join(errs...)
}

func (s *Server) sendJobAlert(ctx context.Context, job, subject, text string, now time.Time) bool {
	ok := s.alertOps(ctx, subject, text, fmt.Sprintf("job-alert-%s-%d", job, now.UnixMicro()))
	slog.Warn("job alert", "job", job, "subject", subject, "sent", ok)
	return ok
}

// jobAlertText は、アラートの本文。ジョブ名・失敗段名・連続失敗回数・最終成功時刻だけを入れる。
// エラー本文と利用者の情報は入れない。
func jobAlertText(policy jobAlertPolicy, failed []string, failures int, lastSuccess *time.Time) string {
	lines := []string{"ジョブ: " + policy.label}
	if len(failed) > 0 {
		lines = append(lines, "失敗した段: "+strings.Join(failed, ", "), fmt.Sprintf("連続失敗回数: %d", failures))
	}
	success := "記録なし"
	if lastSuccess != nil {
		success = jstText(*lastSuccess)
	}
	return strings.Join(append(lines, "最後に全段が成功した時刻: "+success), "\n")
}

func jstText(t time.Time) string {
	return t.In(jst.Zone).Format("2006-01-02 15:04 JST")
}

func staleText(d time.Duration) string {
	if d >= time.Hour {
		return fmt.Sprintf("%d時間", int(d/time.Hour))
	}
	return fmt.Sprintf("%d分", int(d/time.Minute))
}
