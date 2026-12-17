package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/mail"
	"github.com/jackc/pgx/v5"
)

// 問い合わせ・通報の量産対策（本体 #1963）。
//
// 上限はIP単位10回/時（middleware、メモリ内）だけではIP分散で回避でき、
// 受付ごとの運営者メールがGmail送信枠（500通/日、認証メールと共有）を
// 焼き切るため、ユーザー単位の24時間上限をDBの行数で数える（再起動で
// リセットされない）。あわせて運営者通知は15分集約＋全体60通/24時間の
// 天井で抑え、認証メール枠を守る。受付・記録は止めず、通知だけ間引く。
const (
	// inquiryDailyLimit は問い合わせ（contact/feedback）の1ユーザー24時間上限。
	// 通常は1日1件程度であり、正規利用の数倍の余裕がある。
	inquiryDailyLimit = 5
	// productRequestDailyLimit は商品リクエストの1ユーザー24時間上限。
	// 運営者メールは飛ばないが、DB行の量産を防ぐ。
	productRequestDailyLimit = 10
	// reportDailyLimit は通報の1報告者24時間上限。保護者通報は別枠。
	reportDailyLimit = 20
	// operatorNoticeAggregateWindow は問い合わせ・通報の運営者通知の集約間隔。
	// 最初の1件は即時、窓内の後続は件数だけ数えてまとめて知らせる。
	operatorNoticeAggregateWindow = 15 * time.Minute
	// operatorNoticeDailyCeiling は集約対象の運営者メール（問い合わせ・通報）
	// 合計の24時間上限。Gmail枠500通/日のうち認証メール等に440通以上残す。
	operatorNoticeDailyCeiling = 60
)

// errContactReportLimit はユーザー単位上限に達したことを表す。
var errContactReportLimit = errors.New("contact/report daily limit reached")

// checkInquiryLimit は、保存と同じトランザクションの中でユーザー単位の
// 問い合わせ上限を確かめる。advisory lockで同一ユーザーの同時送信を直列化し、
// 数えてから保存するまでのすり抜けを防ぐ。上限超過なら errContactReportLimit。
func checkInquiryLimit(ctx context.Context, tx pgx.Tx, userID uuid.UUID, source string) error {
	limit := inquiryDailyLimit
	sources := []string{"contact", "feedback"}
	if source == "product_request" {
		limit = productRequestDailyLimit
		sources = []string{"product_request"}
	}
	if _, err := tx.Exec(ctx,
		`SELECT pg_advisory_xact_lock(hashtextextended('inquiry-limit:' || $1::text || ':' || $2, 0))`,
		userID, sources[0]); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRow(ctx,
		`SELECT count(*) FROM inquiries
		 WHERE user_id = $1 AND source = ANY($2) AND created_at > now() - interval '24 hours'`,
		userID, sources).Scan(&n); err != nil {
		return err
	}
	if n >= limit {
		return errContactReportLimit
	}
	return nil
}

// checkReportLimit は、保存と同じトランザクションの中で報告者単位の通報上限を
// 確かめる。保護者通報（by_guardian）は本人通報と別枠で数える。
func checkReportLimit(ctx context.Context, tx pgx.Tx, reporterID uuid.UUID, byGuardian bool) error {
	if _, err := tx.Exec(ctx,
		`SELECT pg_advisory_xact_lock(hashtextextended('report-limit:' || $1::text || ':' || CASE WHEN $2 THEN 'guardian' ELSE 'self' END, 0))`,
		reporterID, byGuardian); err != nil {
		return err
	}
	var n int
	if err := tx.QueryRow(ctx,
		`SELECT count(*) FROM reports
		 WHERE reporter_id = $1 AND by_guardian = $2 AND created_at > now() - interval '24 hours'`,
		reporterID, byGuardian).Scan(&n); err != nil {
		return err
	}
	if n >= reportDailyLimit {
		return errContactReportLimit
	}
	return nil
}

// writeContactReportLimit は上限超過を429で返す。kind は "inquiry" / "report"。
// 文面はIP単位制限（middleware.go）と同じにし、英語辞書の登録済み文を使う。
func writeContactReportLimit(w http.ResponseWriter, kind string) {
	msg := "お問い合わせの回数制限に達しました"
	if kind == "report" {
		msg = "通報の回数制限に達しました"
	}
	Error(w, http.StatusTooManyRequests, "rate_limited", msg)
}

// operatorNoticeKind は集約の単位。問い合わせと通報で窓を分ける。
type operatorNoticeKind string

const (
	operatorNoticeInquiry operatorNoticeKind = "inquiry"
	operatorNoticeReport  operatorNoticeKind = "report"
)

func (k operatorNoticeKind) label() string {
	if k == operatorNoticeReport {
		return "通報"
	}
	return "お問い合わせ"
}

// operatorNoticeAggregator は問い合わせ・通報の運営者通知の集約状態。
// プロセス内メモリで持つ。再起動で保留件数が消えても、受付記録（管理画面）と
// 最初の即時メールは残るため、知らせ自体は失われない。ゼロ値で使える。
type operatorNoticeAggregator struct {
	mu        sync.Mutex
	windowEnd map[operatorNoticeKind]time.Time
	pending   map[operatorNoticeKind]int
	sentAt    []time.Time
}

// decide は1件の受付について、詳細メールを今送るか、保留に数えるかを決める。
// 送る場合は、それまでに保留されていた件数（詳細メールに併記する）を返す。
// urgent（保護者通報・未成年通報・脆弱性報告）は集約・天井の対象外で常に送る。
func (a *operatorNoticeAggregator) decide(now time.Time, kind operatorNoticeKind, urgent bool) (send bool, aggregated int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.windowEnd == nil {
		a.windowEnd = map[operatorNoticeKind]time.Time{}
		a.pending = map[operatorNoticeKind]int{}
	}
	a.pruneSent(now)
	if urgent {
		a.sentAt = append(a.sentAt, now)
		return true, 0
	}
	if now.Before(a.windowEnd[kind]) {
		a.pending[kind]++
		return false, 0
	}
	if len(a.sentAt) >= operatorNoticeDailyCeiling {
		a.pending[kind]++
		slog.Warn("operator notice held by daily ceiling", "kind", string(kind), "pending", a.pending[kind])
		return false, 0
	}
	aggregated = a.pending[kind]
	a.pending[kind] = 0
	a.windowEnd[kind] = now.Add(operatorNoticeAggregateWindow)
	a.sentAt = append(a.sentAt, now)
	return true, aggregated
}

// holdBack は送信に失敗した分を保留件数に戻す。次のtickの集約メールで
// 再送を試みるため、失敗で静かに消失させない。窓が既に過ぎていれば、
// 次のtickですぐ集約メールが送られる。
func (a *operatorNoticeAggregator) holdBack(kind operatorNoticeKind, count int) {
	if count <= 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pending == nil {
		a.pending = map[operatorNoticeKind]int{}
		a.windowEnd = map[operatorNoticeKind]time.Time{}
	}
	a.pending[kind] += count
}

// flushDue は集約窓を過ぎた保留分を種類ごとに取り出す。天井に達している間は
// 保留したままにし、天井が空いた後のtickで送る。取り出した分は送信失敗時に
// holdBack で戻すこと。
func (a *operatorNoticeAggregator) flushDue(now time.Time) map[operatorNoticeKind]int {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := map[operatorNoticeKind]int{}
	a.pruneSent(now)
	for _, kind := range []operatorNoticeKind{operatorNoticeInquiry, operatorNoticeReport} {
		if a.pending[kind] == 0 || now.Before(a.windowEnd[kind]) {
			continue
		}
		if len(a.sentAt) >= operatorNoticeDailyCeiling {
			slog.Warn("operator notice summary held by daily ceiling", "kind", string(kind), "pending", a.pending[kind])
			continue
		}
		out[kind] = a.pending[kind]
		a.pending[kind] = 0
		a.sentAt = append(a.sentAt, now)
	}
	return out
}

// pruneSent は24時間より古い送信記録を落とす。a.mu を持って呼ぶ。
func (a *operatorNoticeAggregator) pruneSent(now time.Time) {
	cutoff := now.Add(-24 * time.Hour)
	kept := a.sentAt[:0]
	for _, t := range a.sentAt {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	a.sentAt = kept
}

// notifyAggregatedOperatorNotice は問い合わせ・通報の運営者通知を集約して送る。
// 最初の1件（と緊急分）は詳細メールを即時送信し、窓内の後続は件数だけ数える。
// 送信に失敗したら保留に戻し、tickの集約メールで再送を試みる。
func (s *Server) notifyAggregatedOperatorNotice(ctx context.Context, kind operatorNoticeKind, urgent bool, msg mail.Message, idempotencyKey, idKey, idValue string) {
	send, aggregated := s.noticeAgg.decide(s.now(), kind, urgent)
	if !send {
		return
	}
	if aggregated > 0 {
		msg.Text += "\n前回の通知以降、他に" + strconv.Itoa(aggregated) + "件の" + kind.label() + "があります。管理画面で確認してください。"
	}
	if err := s.notifyOperatorNotice(ctx, msg, idempotencyKey, idKey, idValue); err != nil {
		s.noticeAgg.holdBack(kind, aggregated+1)
	}
}

// aggregatedOperatorNoticeMail は集約メールの本文。件数と管理画面リンクだけで、
// 問い合わせ・通報の本文や個人情報は入れない。
func aggregatedOperatorNoticeMail(kind operatorNoticeKind, count int, adminLink string) mail.Message {
	subject := inquiryNoticeSubject
	if kind == operatorNoticeReport {
		subject = reportNoticeSubject
	}
	return mail.Message{
		To:      operatorNoticeTo,
		Subject: subject,
		Text: strings.Join([]string{
			fmt.Sprintf("%sが他に%d件あります。管理画面で確認してください。", kind.label(), count),
			"管理画面：" + adminLink,
		}, "\n"),
	}
}

// flushAggregatedOperatorNotices は、集約窓を過ぎた保留分をtickでまとめて送る。
// 送信に失敗したら保留に戻し、次のtickで再送を試みる。
func (s *Server) flushAggregatedOperatorNotices(ctx context.Context) int {
	due := s.noticeAgg.flushDue(s.now())
	sent := 0
	for kind, count := range due {
		msg := aggregatedOperatorNoticeMail(kind, count, s.operatorAdminLink())
		key := fmt.Sprintf("aggregated-%s-operator-notice-%d", kind, s.now().UnixNano())
		if err := s.notifyOperatorNotice(ctx, msg, key, "kind", string(kind)); err != nil {
			s.noticeAgg.holdBack(kind, count)
			continue
		}
		sent++
	}
	return sent
}
