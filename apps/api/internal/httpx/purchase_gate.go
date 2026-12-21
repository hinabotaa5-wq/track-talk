package httpx

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// reviewConsultationPriceYen は、動画添削のあとの追加質問の1回の料金。都度払いのみ。
// コーチの取り分は coach_payout.go の reviewSharePercent（70%）で決まる。
const reviewConsultationPriceYen int32 = 500

// ticketRuleError は購入系の共通エラー型（識別子の改名は別Issue。本体 #1909）。
type ticketRuleError struct{ code, message string }

func (e *ticketRuleError) Error() string { return e.message }
func writeTicketRuleError(w http.ResponseWriter, err error) bool {
	var e *ticketRuleError
	if !errors.As(err, &e) {
		return false
	}
	Error(w, http.StatusUnprocessableEntity, e.code, e.message)
	return true
}

// チケット制度は完全廃止した（本体 #1909）。旧Web・旧クライアントがチケット指定で
// 申し込んでも、黙ってカード課金に化けず、400 tickets_abolished で明示拒否する。
const (
	ticketsAbolishedMessageJA = "チケットでの申込みは終了しました。カードでお支払いください"
	ticketsAbolishedMessageEN = "Ticket payments have ended. Please pay by card."
)

// errTicketsAbolished は、トランザクションの中でチケット指定を検知したときの合図。
// 呼び出し側が writeTicketsAbolished で400に変換する。
var errTicketsAbolished = errors.New("tickets abolished")

// ticketPaymentRequested は、申込リクエストがチケット払いを指定しているか。
func ticketPaymentRequested(req reviewRequestReq) bool {
	return req.Method == "tickets" || req.UseTickets || req.TicketKind != ""
}

// writeTicketsAbolished はチケット指定の申込を明示拒否する。表示言語（プロフィールの
// locale、なければ Accept-Language）に応じて固定文面を返す。
func writeTicketsAbolished(w http.ResponseWriter, r *http.Request, locale string) {
	msg := ticketsAbolishedMessageJA
	if normalizeLocale(locale) == "en" || acceptLanguageLocale(r.Header.Get("Accept-Language")) == "en" {
		msg = ticketsAbolishedMessageEN
	}
	Error(w, http.StatusBadRequest, "tickets_abolished", msg)
}

// reviewOpenTo は、動画添削（スタンダード）を申し込めるか。支払いのある環境（Stripe 設定済み）では誰でも申し込め、
// Stripe 未設定の検証環境では申し込めない（デモ招待コードで開ける手段は本体 #1546 で撤去）。
func (s *Server) reviewOpenTo(p db.Profile) bool {
	return s.stripe.Configured() || testCoachingOpened(p.ID)
}

// personalCoachingOpenTo は、パーソナル指導（継続プラン）の契約作成・相談作成・相談承諾を受け付けるか。
// 提供していないため、本番では全員一律で閉じる（本体 #1546。以前はデモ参加者だけ通していた）。
// 契約・相談の本体ロジックは将来の提供開始に備えて残し、ここで閉じる。
func personalCoachingOpenTo(p db.Profile) bool {
	return personalCoachingOpenFor(p.ID)
}

// personalCoachingOpenFor は personalCoachingOpenTo の、選手の ID だけで判定する形。コーチや保護者が操作する
// 経路（提案・保護者の同意）では、操作する人ではなく相談・契約の選手で判定する（本体 #2170）。
func personalCoachingOpenFor(athleteID uuid.UUID) bool {
	return testCoachingOpened(athleteID)
}

// writePersonalCoachingClosed は、パーソナル指導を閉じている間の拒否（大人の承諾と同じ 403）。
func writePersonalCoachingClosed(w http.ResponseWriter) {
	Error(w, http.StatusForbidden, "forbidden", "パーソナル指導は準備中です")
}

// testCoachingOpenProfiles は、テストだけが登録する「申込みを開ける利用者」（キーは profiles.id）。
// 書き込むのは export_test.go（go test のビルドにだけ入る）だけなので、本番のビルドでは常に空で、
// 上の2つのゲートは本番に何の影響も持たない。撤去したデモ参加フラグの代わりに、決済なしの申込み・
// 継続プランの流れを既存のテストで動かすために使う（本体 #1546）。
var testCoachingOpenProfiles sync.Map

func testCoachingOpened(id uuid.UUID) bool {
	_, ok := testCoachingOpenProfiles.Load(id)
	return ok
}

// guardianConsentEligibility はサポートプランの追加相談に使う年齢・保護者同意確認。
func (s *Server) guardianConsentEligibility(ctx context.Context, q *db.Queries, p db.Profile) error {
	if err := requireNotUnder13(p, time.Now()); err != nil {
		return err
	}
	if p.BirthMonth == nil {
		return &ticketRuleError{"birth_month_required", "先に生まれた年月を登録してください"}
	}
	// 生年と生年月の若い方で判定する（矛盾データでも成人化しない。本体 #1959）。
	if !possiblyMinor(p, time.Now()) {
		return nil
	}
	c, err := q.GetGuardianConsentByMinor(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && c.Status != "consented") {
		return &ticketRuleError{"guardian_required", "申込みには保護者の同意が必要です"}
	}
	return err
}

// coachingMonthlyBlock は、保護者同意のある未成年の月額上限を超える申込みを止める。
// 超える場合は理由文を、超えなければ空文字を返す。
func (s *Server) coachingMonthlyBlock(ctx context.Context, q *db.Queries, owner, review, contract uuid.UUID, price int32, consultation ...uuid.UUID) (string, error) {
	limit := int32(defaultMinorMonthlyLimit)
	c, err := q.GetGuardianConsentByMinor(ctx, owner)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if err == nil && c.Status == "consented" {
		if c.MonthlyLimitYen == nil {
			return "", nil
		}
		limit = *c.MonthlyLimitYen
	}
	exclude := uuid.Nil
	if len(consultation) > 0 {
		exclude = consultation[0]
	}
	used, err := q.SumMonthlyCoachingSpend(ctx, db.SumMonthlyCoachingSpendParams{OwnerID: owner, ExcludeReviewID: review, ExcludeContractID: contract, ExcludeConsultationID: exclude})
	if err != nil {
		return "", err
	}
	if used+int64(price) <= int64(limit) {
		return "", nil
	}
	left := int32(max(int64(limit)-used, 0))
	return fmt.Sprintf("今月の上限（%s円）を超えます。今月はあと%s円です。指名・添削のお支払いを合算します", formatYenNumber(limit), formatYenNumber(left)), nil
}

// coachCausedEnd は、依頼が運営者・コーチ都合の終了（コーチの辞退・タイムアウト。
// 依頼行の withdrawn_at / timed_out_at が印）かどうかを返す（本体 #797）。
// 依頼行がない・読めない・印がない場合は false を返し、出し直さない（fail-closed）。
func coachCausedEnd(ctx context.Context, q *db.Queries, requestID *uuid.UUID) (bool, error) {
	if requestID == nil {
		return false, nil
	}
	rr, err := q.GetReviewRequest(ctx, *requestID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return rr.WithdrawnAt != nil || rr.TimedOutAt != nil, nil
}
