package httpx

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"regexp"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/auth"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/mail"
	"github.com/jackc/pgx/v5"
)

// コーチのログインのメール確認コード（本体 #1505、2026-12-10 運営者決定）。
// 承認済みのコーチ（管理者を除く）は、ログインのたびに登録メールへ送る6桁のコードを入れるまで、ログインが要る API を使えない。
// 数値はクエリ（queries/coach_email_code.sql）の interval と揃える。
const (
	coachEmailCodeTTLSeconds      = 600 // 発行から10分
	coachEmailResendAfter         = 60  // 再送は60秒あける
	coachEmailCodesPerHour        = 5   // 成功した発行は1時間に5回まで（送信失敗は数えない）
	coachEmailCodeAttemptsPerHour = 20  // 送信失敗込みの試行は1時間に20回まで
	coachEmailCodeMaxAttempts     = 5   // 照合の失敗は5回まで
	coachEmailUnavailableReason   = "いまは確認できません。しばらくしてからもう一度試してください"
)

var coachEmailCodePattern = regexp.MustCompile(`^[0-9]{6}$`)

// normalizeCoachEmailCode は、入力を Web の normalizeTotpCode と同じ規則で整える（全角数字→半角、空白とハイフンを除く）。
func normalizeCoachEmailCode(raw string) string {
	var b strings.Builder
	for _, c := range raw {
		switch {
		case c >= '\uFF10' && c <= '\uFF19':
			b.WriteRune(c - '\uFF10' + '0')
		case c == '-' || isJSWhitespace(c):
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}

// isJSWhitespace は、JavaScript の正規表現 \s に当たる文字か（unicode.IsSpace に BOM を足したもの。U+0085 の違いは使い方に影響しない）。
func isJSWhitespace(c rune) bool {
	return unicode.IsSpace(c) || c == '\uFEFF'
}

// coachEmailCodeDigest は、表に持つコードのダイジェスト。SHA-256(コード || user_id || session_id)。平文のコードは持たない。
func coachEmailCodeDigest(code string, user uuid.UUID, session string) []byte {
	sum := sha256.Sum256([]byte(code + user.String() + session))
	return sum[:]
}

// newCoachEmailCode は、crypto/rand で6桁の数字を作る（先頭の0も含めて6桁の文字列）。
func newCoachEmailCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// coachEmailCodeMail は、確認コードのメール。英語の表示の人には英語、ほかは日本語。コードと有効期限のほかは入れない（リンクも入れない）。
func coachEmailCodeMail(to, code, locale string) mail.Message {
	if locale == "en" {
		return mail.Message{
			To:      to,
			Subject: "[TrackTalk] Your sign-in code",
			Text: "Your TrackTalk sign-in code is " + code + ".\n" +
				"This code expires in 10 minutes.\n" +
				"If you did not request this code, you can ignore this email. Do not share the code with anyone.\n",
		}
	}
	return mail.Message{
		To:      to,
		Subject: "【TrackTalk】ログイン確認コード",
		Text: "TrackTalk のログイン確認コードは " + code + " です。\n" +
			"このコードは10分間だけ使えます。\n" +
			"心当たりがない場合は、このメールを無視してください。コードを他人に教えないでください。\n",
	}
}

// coachEmailMeState は、/v1/me で返す2つの値。target は、フラグが立っていて対象のコーチ（確認の有無によらない）。
// required は、そのうえでいまのログインのセッションで確認コードをまだ入れていないとき。
func (s *Server) coachEmailMeState(r *http.Request) (target, required bool, err error) {
	identity, ok := userIdentity(r.Context())
	if !ok || !s.cfg.CoachEmail2FARequired {
		return false, false, nil
	}
	state, err := s.q.CoachEmailGateState(r.Context(), db.CoachEmailGateStateParams{UserID: identity.UserID, SessionID: identity.SessionID})
	if err != nil {
		return false, false, err
	}
	return state.Target, state.Target && (identity.SessionID == "" || !state.Verified), nil
}

// coachEmailCaller は、確認コードの発行・照合を呼べる人（フラグが立っていて、承認済みのコーチで、管理者でない）かを確かめる。
// 呼べない人には 403 を返して false。verified は、このセッションが確認済みか。
func (s *Server) coachEmailCaller(w http.ResponseWriter, r *http.Request) (identity auth.Identity, verified, ok bool) {
	identity, ok = userIdentity(r.Context())
	if !ok {
		Error(w, http.StatusUnauthorized, "unauthorized", "ログインが必要です")
		return identity, false, false
	}
	if !s.cfg.CoachEmail2FARequired {
		Error(w, http.StatusForbidden, "forbidden", "権限がありません")
		return identity, false, false
	}
	state, err := s.q.CoachEmailGateState(r.Context(), db.CoachEmailGateStateParams{UserID: identity.UserID, SessionID: identity.SessionID})
	if err != nil {
		slog.Error("coach email code: state", "err", err, "user_id", identity.UserID.String())
		Error(w, http.StatusServiceUnavailable, "unavailable", coachEmailUnavailableReason)
		return identity, false, false
	}
	if !state.Target {
		Error(w, http.StatusForbidden, "forbidden", "権限がありません")
		return identity, false, false
	}
	if identity.SessionID == "" {
		// コードをセッションに結べない。
		slog.Warn("coach email code: token has no session", "user_id", identity.UserID.String())
		Error(w, http.StatusServiceUnavailable, "unavailable", coachEmailUnavailableReason)
		return identity, false, false
	}
	return identity, state.Verified, true
}

// issueCoachEmailCode は、確認コードを登録メールに送る（再送も兼ねる）。コードは応答に入れない。
func (s *Server) issueCoachEmailCode(w http.ResponseWriter, r *http.Request) {
	identity, verified, ok := s.coachEmailCaller(w, r)
	if !ok {
		return
	}
	user := identity.UserID
	if verified {
		s.coachEmail.MarkVerified(user, identity.SessionID)
		JSON(w, http.StatusOK, map[string]string{"status": "already_verified"})
		return
	}
	if strings.TrimSpace(identity.Email) == "" {
		slog.Warn("coach email code: token has no email", "user_id", user.String())
		Error(w, http.StatusServiceUnavailable, "unavailable", coachEmailUnavailableReason)
		return
	}
	if !s.mail.Configured() {
		slog.Error("coach email code: mail is not configured", "user_id", user.String())
		Error(w, http.StatusServiceUnavailable, "unavailable", coachEmailUnavailableReason)
		return
	}
	code, err := newCoachEmailCode()
	if err != nil {
		slog.Error("coach email code: random", "err", err)
		Error(w, http.StatusServiceUnavailable, "unavailable", coachEmailUnavailableReason)
		return
	}
	id := uuid.New()
	status, err := s.storeCoachEmailCode(r.Context(), id, user, identity.SessionID, coachEmailCodeDigest(code, user, identity.SessionID))
	if err != nil {
		slog.Error("coach email code: store", "err", err, "user_id", user.String())
		Error(w, http.StatusServiceUnavailable, "unavailable", coachEmailUnavailableReason)
		return
	}
	switch status {
	case "too_soon":
		slog.Info("coach email code", "user_id", user.String(), "result", "resend_too_soon")
		Error(w, http.StatusTooManyRequests, "code_resend_too_soon", "コードの再送は60秒待ってからにしてください")
		return
	case "limit":
		slog.Info("coach email code", "user_id", user.String(), "result", "send_limit")
		Error(w, http.StatusTooManyRequests, "code_send_limit", "コードの送信回数の上限に達しました。しばらくしてから試してください")
		return
	}

	// コーチ宛てなので登録国判定の言語で送る（本体 #2097）。読めなければブラウザ言語に倒す。
	locale := "ja"
	if loc, ok := s.coachLocale(r.Context(), user); ok {
		locale = loc
	} else if p, err := s.q.GetProfileByID(r.Context(), user); err == nil {
		locale = p.Locale
	}
	if err := s.sendMailOnce(r.Context(), coachEmailCodeMail(identity.Email, code, locale), "coach-email-code-"+id.String()); err != nil {
		// 届いていないコードが使えるまま残らないよう、無効にする。
		if err := s.q.MarkCoachEmailCodeSendFailed(context.WithoutCancel(r.Context()), id); err != nil {
			slog.Error("coach email code: mark send failure", "err", err, "user_id", user.String())
		}
		slog.Error("coach email code", "user_id", user.String(), "result", "send_failed", "err", err)
		Error(w, http.StatusServiceUnavailable, "unavailable", coachEmailUnavailableReason)
		return
	}
	slog.Info("coach email code", "user_id", user.String(), "result", "issued")
	JSON(w, http.StatusOK, map[string]int{"expires_in_seconds": coachEmailCodeTTLSeconds, "resend_after_seconds": coachEmailResendAfter})
}

// storeCoachEmailCode は、送信の制限を確かめてから、そのセッションの古いコードを無効にして新しいコードを入れる。
// 同じ人の発行を1つずつ通すため、トランザクションの間は人ごとの advisory lock を取る（同時の再送で制限をすり抜けない）。
// 制限で止めたときは "too_soon" か "limit"、入れたときは ""。
func (s *Server) storeCoachEmailCode(ctx context.Context, id, user uuid.UUID, session string, digest []byte) (string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('coach_email_code:' || $1::text, 0))`, user); err != nil {
		return "", err
	}
	q := s.q.WithTx(tx)
	sent, err := q.CoachEmailCodeSendState(ctx, user)
	if err != nil {
		return "", err
	}
	switch {
	case sent.TooSoon:
		return "too_soon", nil
	case sent.LastHour >= coachEmailCodesPerHour, sent.AttemptsLastHour >= coachEmailCodeAttemptsPerHour:
		return "limit", nil
	}
	if err := q.SupersedeOpenCoachEmailCodes(ctx, db.SupersedeOpenCoachEmailCodesParams{UserID: user, SessionID: session}); err != nil {
		return "", err
	}
	if err := q.InsertCoachEmailCode(ctx, db.InsertCoachEmailCodeParams{ID: id, UserID: user, SessionID: session, CodeDigest: digest}); err != nil {
		return "", err
	}
	return "", tx.Commit(ctx)
}

type coachEmailCodeReq struct {
	Code string `json:"code"`
}

// verifyCoachEmailCode は、このセッションの最新のコードと照合する。通ればこのセッションを確認済みにする（204）。
// 違う・期限切れ・試行の上限・使用済みは区別せず 422 invalid_code。照合できる行がそもそも無いときだけ 409 code_not_requested。
func (s *Server) verifyCoachEmailCode(w http.ResponseWriter, r *http.Request) {
	identity, _, ok := s.coachEmailCaller(w, r)
	if !ok {
		return
	}
	var req coachEmailCodeReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	user, session := identity.UserID, identity.SessionID
	code := normalizeCoachEmailCode(req.Code)
	result, err := s.checkCoachEmailCode(r.Context(), user, session, code)
	if err != nil {
		slog.Error("coach email code: verify", "err", err, "user_id", user.String())
		Error(w, http.StatusServiceUnavailable, "unavailable", coachEmailUnavailableReason)
		return
	}
	slog.Info("coach email code", "user_id", user.String(), "result", result)
	switch result {
	case "verified":
		s.coachEmail.MarkVerified(user, session)
		w.WriteHeader(http.StatusNoContent)
	case "not_requested":
		Error(w, http.StatusConflict, "code_not_requested", "まずコードを受け取ってください")
	default:
		Error(w, http.StatusUnprocessableEntity, "invalid_code", "コードが違うか、有効期限が切れています")
	}
}

// checkCoachEmailCode は、照合の結果を "verified"・"not_requested"・"invalid"（区別せず失敗）で返す。
func (s *Server) checkCoachEmailCode(ctx context.Context, user uuid.UUID, session, code string) (string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	row, err := q.LatestCoachEmailCodeForSession(ctx, db.LatestCoachEmailCodeForSessionParams{UserID: user, SessionID: session})
	if errors.Is(err, pgx.ErrNoRows) {
		return "not_requested", nil
	}
	if err != nil {
		return "", err
	}
	switch {
	case row.VerifiedAt != nil:
		// 使用済み（1回限り）。
		return "invalid", nil
	case row.SupersededAt != nil && row.Attempts < coachEmailCodeMaxAttempts:
		// 送信の失敗で無効にした行。受け取れていないので、まずコードを受け取ってもらう。
		return "not_requested", nil
	case row.SupersededAt != nil, !row.Live, row.Attempts >= coachEmailCodeMaxAttempts:
		return "invalid", nil
	}
	if !coachEmailCodePattern.MatchString(code) ||
		subtle.ConstantTimeCompare(coachEmailCodeDigest(code, user, session), row.CodeDigest) != 1 {
		if _, err := q.FailCoachEmailCode(ctx, row.ID); err != nil {
			return "", err
		}
		return "invalid", tx.Commit(ctx)
	}
	if err := q.VerifyCoachEmailCode(ctx, row.ID); err != nil {
		return "", err
	}
	return "verified", tx.Commit(ctx)
}
