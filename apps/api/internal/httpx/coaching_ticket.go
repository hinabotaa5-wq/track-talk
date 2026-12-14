package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
	"github.com/jackc/pgx/v5"
)

// reviewConsultationPriceYen は、動画添削のあとの追加質問の1回の料金。都度払いのみで、チケットは使えない
// （チケットは添削本体専用）。コーチの取り分は coach_payout.go の reviewSharePercent（70%）で決まる。
const reviewConsultationPriceYen int32 = 500

// 動画添削はチケット1枚で1回（本体 #569）。コーチの報酬は単発と同じく reviewPriceYen の70%（700円）に固定し、
// まとめ買いの割引分は運営が負担する。
const reviewTicketUnits int32 = 1

// ticketValidity は、チケットの有効期限（決済完了から6か月）。SQL の CreateTicketLot と揃える。
const ticketValidityMonths = 6

// ticketWordingVersion は、チケットの購入画面・最終確認・規約に表示している文面の版（本体 #572 v3、プラン改名で v4、スタンダードプランへの改名で v5（本体 #1007））。
// v6: 表示名から「プラン」を外し「スタンダード」とした（本体 #1018）。
// v7: チケットの販売を終了し、購入の文面を販売終了と「発行済みのチケットは有効期限まで利用できる」旨に改めた（本体 #1031）。
// 購入の確定時に購入ごとに残し、文面の版と購入を突き合わせられるようにする（証拠化）。
const ticketWordingVersion = "v7"

// チケットの販売は終了した（本体 #1031、全商品）。環境変数などで再開する経路は持たない。
// 発行済みのチケット（購入分・紹介特典の無料チケット）は、有効期限まで残高の表示と申込みでの利用ができる。
const ticketSalesClosedMessage = "チケットの販売は終了しました。発行済みのチケットは有効期限まで利用できます。スタンダード・追加質問は申込み時にカードでお支払いください"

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

// reviewOpenTo は、動画添削（スタンダード）を申し込めるか。支払いのある環境（Stripe 設定済み）では誰でも申し込め、
// Stripe 未設定の検証環境では申し込めない（デモ招待コードで開ける手段は本体 #1546 で撤去）。
func (s *Server) reviewOpenTo(p db.Profile) bool {
	return s.stripe.Configured() || testCoachingOpened(p.ID)
}

// personalCoachingOpenTo は、パーソナル指導（継続プラン）の契約作成・相談作成・相談承諾を受け付けるか。
// 提供していないため、本番では全員一律で閉じる（本体 #1546。以前はデモ参加者だけ通していた）。
// 契約・相談の本体ロジックは将来の提供開始に備えて残し、ここで閉じる。
func personalCoachingOpenTo(p db.Profile) bool {
	return testCoachingOpened(p.ID)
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

// ticketEligibility はサポートプランの追加相談に使う既存の年齢・保護者同意確認。
func (s *Server) ticketEligibility(ctx context.Context, q *db.Queries, p db.Profile) error {
	if p.BirthMonth == nil {
		return &ticketRuleError{"birth_month_required", "先に生まれた年月を登録してください"}
	}
	if !isMinor(*p.BirthMonth, time.Now()) {
		return nil
	}
	c, err := q.GetGuardianConsentByMinor(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && c.Status != "consented") {
		return &ticketRuleError{"guardian_required", "チケットの購入・利用には保護者の同意が必要です"}
	}
	return err
}

func (s *Server) coachingMonthlyBlock(ctx context.Context, q *db.Queries, owner, review, contract, purchase uuid.UUID, price int32, consultation ...uuid.UUID) (string, error) {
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
	used, err := q.SumMonthlyCoachingSpend(ctx, db.SumMonthlyCoachingSpendParams{OwnerID: owner, ExcludeReviewID: review, ExcludeContractID: contract, ExcludePurchaseID: purchase, ExcludeConsultationID: exclude})
	if err != nil {
		return "", err
	}
	if used+int64(price) <= int64(limit) {
		return "", nil
	}
	left := int32(max(int64(limit)-used, 0))
	return fmt.Sprintf("今月の上限（%s円）を超えます。今月はあと%s円です。チケット購入と指名・添削のお支払いを合算します", formatYenNumber(limit), formatYenNumber(left)), nil
}

func (s *Server) myTickets(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	balance, err := s.q.TicketBalance(r.Context(), &p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	// 残高と一緒に、いちばん早い失効日時とその枚数を出す（マイページ・購入画面に常に出す。本体 #569）。
	var nextExpiry any
	if next, err := s.q.NextTicketExpiry(r.Context(), &p.ID); err == nil {
		nextExpiry = map[string]any{"expires_at": next.ExpiresAt, "available": next.Available}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		MapDBError(w, err)
		return
	}
	byKind, err := s.ticketBalanceByKind(r.Context(), p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	purchases, err := s.q.ListMyTicketPurchases(r.Context(), &p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	ledger, err := s.q.ListMyTicketLedger(r.Context(), &p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	coupons, err := s.q.CouponBalance(r.Context(), &p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	ledgerOut := publicTicketLedger(ledger)
	// 販売は終了した（本体 #1031）。商品は出さず、残高（発行済みのチケット）とクーポンの保有状況だけを返す。
	// 支払い済みチケットをデモ用にはしない。
	w, read := s.coachingReadOnSuccess(w, r, p.ID, "player", nil, "/me/coaching/tickets")
	defer read()
	JSON(w, 200, map[string]any{"products": []db.CoachingTicketProduct{}, "balance": balance, "next_expiry": nextExpiry, "balance_by_kind": byKind, "purchases": purchases, "ledger": ledgerOut,
		"coupons": couponJSON(coupons), "can_purchase": false, "sales_open": false, "purchase_block_reason": ticketSalesClosedMessage,
		"unit_yen": reviewPriceYen, "single_price_yen": reviewPriceYen,
		"review_units": reviewTicketUnits, "validity_months": ticketValidityMonths, "terms_version": ticketWordingVersion})
}

// ticketLedgerEntry は、本人に見せるチケット台帳の1行。台帳内部の識別キー（operation_key・lot_id）は返さない。
type ticketLedgerEntry struct {
	ID             uuid.UUID  `json:"id"`
	Kind           string     `json:"kind"`
	AvailableDelta int32      `json:"available_delta"`
	ReservedDelta  int32      `json:"reserved_delta"`
	ConsumedDelta  int32      `json:"consumed_delta"`
	RefundedDelta  int32      `json:"refunded_delta"`
	ExpiredDelta   int32      `json:"expired_delta"`
	CreatedAt      time.Time  `json:"created_at"`
	PurchaseRef    *uuid.UUID `json:"purchase_ref"`
}

func publicTicketLedger(rows []db.CoachingTicketLedger) []ticketLedgerEntry {
	out := make([]ticketLedgerEntry, 0, len(rows))
	for _, e := range rows {
		out = append(out, ticketLedgerEntry{ID: e.ID, Kind: e.Kind, AvailableDelta: e.AvailableDelta, ReservedDelta: e.ReservedDelta,
			ConsumedDelta: e.ConsumedDelta, RefundedDelta: e.RefundedDelta, ExpiredDelta: e.ExpiredDelta, CreatedAt: e.CreatedAt, PurchaseRef: e.PurchaseRef})
	}
	return out
}

// チケットの種別（本体 #687）。申込みで選んだ種別のロットだけを確保・消費する。
// normal は紹介特典以外のロット（購入したチケット）、reward は紹介特典のロット（無料チケット）。
const (
	ticketKindNormal = "normal"
	ticketKindReward = "reward"
)

func validTicketKind(kind string) bool {
	return kind == "" || kind == ticketKindNormal || kind == ticketKindReward
}

// ticketLotMatchesKind は、ロットが申込みで選んだ種別に当たるか。種別の指定がなければすべて当たる（従来どおり）。
func ticketLotMatchesKind(l db.CoachingTicketLot, kind string) bool {
	switch kind {
	case ticketKindNormal:
		return l.Kind != "referral_reward"
	case ticketKindReward:
		return l.Kind == "referral_reward"
	}
	return true
}

type ticketKindBalance struct {
	Available     int64      `json:"available"`
	NextExpiresAt *time.Time `json:"next_expires_at"`
}

// ticketBalanceByKind は、サマリ API に追加する種別ごとの残高（追加のみ。balance・next_expiry の意味は変えない）。
func (s *Server) ticketBalanceByKind(ctx context.Context, owner uuid.UUID) (map[string]ticketKindBalance, error) {
	rows, err := s.q.TicketBalanceByKind(ctx, &owner)
	if err != nil {
		return nil, err
	}
	out := map[string]ticketKindBalance{ticketKindNormal: {}, ticketKindReward: {}}
	for _, row := range rows {
		b := ticketKindBalance{Available: row.Available}
		if t, ok := row.NextExpiresAt.(time.Time); ok {
			b.NextExpiresAt = &t
		}
		key := ticketKindNormal
		if row.Reward {
			key = ticketKindReward
		}
		out[key] = b
	}
	return out, nil
}

func writeTicketEligibilityReason(err error, reason *string) bool {
	var e *ticketRuleError
	if !errors.As(err, &e) {
		return false
	}
	*reason = e.message
	return true
}

// checkoutTickets は、チケットの購入を断る。販売は全商品とも終了し（本体 #1031）、環境変数などの値によらず
// 常に 409 ticket_sales_closed を返す。発行済みのチケットの残高・利用・返金はこのハンドラーを通らない。
func (s *Server) checkoutTickets(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireProfile(w, r); !ok {
		return
	}
	Error(w, http.StatusConflict, "ticket_sales_closed", ticketSalesClosedMessage)
}

func moveTickets(ctx context.Context, q *db.Queries, lot uuid.UUID, key, kind string, a, r, c, f int32) error {
	return moveTicketsExpiring(ctx, q, lot, key, kind, a, r, c, f, 0)
}

// moveTicketsExpiring は moveTickets に失効した枚数（e）を足したもの。ロットの行も台帳の行も消さない。
// 台帳の purchase_ref はロットの purchase_id から写す（ロットと購入の分離、000168）。
// 紹介特典のロットには購入がないため、その行の purchase_ref は NULL になる。
func moveTicketsExpiring(ctx context.Context, q *db.Queries, lot uuid.UUID, key, kind string, a, r, c, f, e int32) error {
	if err := q.MoveTicketLot(ctx, db.MoveTicketLotParams{ID: lot, AvailableDelta: a, ReservedDelta: r, ConsumedDelta: c, RefundedDelta: f, ExpiredDelta: e}); err != nil {
		return err
	}
	l, err := q.GetTicketLot(ctx, lot)
	if err != nil {
		return err
	}
	return q.InsertTicketLedger(ctx, db.InsertTicketLedgerParams{ID: uuid.New(), LotID: lot, PurchaseRef: l.PurchaseID, OperationKey: key, Kind: kind, AvailableDelta: a, ReservedDelta: r, ConsumedDelta: c, RefundedDelta: f, ExpiredDelta: e})
}

// expireTickets は tick から呼ぶ。決済完了から6か月を過ぎたロットの未使用分を失効させる（延長・救済はしない）。
// 予約中（添削の返却待ち）の枚数は、返却で消費するか、戻すときに失効に回す（settleReviewTickets）。
func (s *Server) expireTickets(ctx context.Context) (int, error) {
	ids, err := s.q.ListTicketLotsToExpire(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		err := s.tx(ctx, func(q *db.Queries) error {
			l, err := q.LockTicketLot(ctx, id)
			if err != nil {
				return err
			}
			if l.Available == 0 || l.ExpiresAt == nil || l.ExpiresAt.After(time.Now()) {
				return nil
			}
			n += int(l.Available)
			return moveTicketsExpiring(ctx, q, l.ID, fmt.Sprintf("expire-%s-%d", l.ID, l.Expired+l.Available), "expire", -l.Available, 0, 0, 0, l.Available)
		})
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

func (s *Server) completeTicketCheckout(ctx context.Context, sess stripe.CheckoutSession) error {
	if sess.PaymentStatus != "paid" || sess.PaymentIntent == "" {
		return nil
	}
	id, err := uuid.Parse(sess.Metadata["purchase_id"])
	if err != nil {
		return fmt.Errorf("%w: ticket checkout missing purchase id", errWebhookPermanent)
	}
	// 海外で発行されたカードの購入は、チケットを使える形で付与せず全額を返金する（単発の #796 と同じ判定）。
	// 即時確定で仮押さえがないため、確定と同じトランザクションの中で全量を返金に回し、使える枚数が
	// 一度も 0 を超えた状態で確定しないようにする。発行国が取れないときはブロックしない。
	// 発行国は支払い待ちの購入にだけ読む（確定済みの購入への再送では Stripe を呼ばない）。
	nonJP, country := false, ""
	if pre, err := s.q.GetTicketPurchase(ctx, id); err == nil && pre.Status == "pending" {
		pi, err := s.stripe.GetPaymentIntent(ctx, sess.PaymentIntent)
		if err != nil {
			return fmt.Errorf("%w: %w", errStripe, err)
		}
		blocked, err := s.cardCountryBlocked(ctx, s.q, pre.OwnerID, pi)
		if err != nil {
			return err
		}
		nonJP, country = blocked, pi.CardCountry
		logUnknownCardCountry(cardKindTicket, id.String(), pi)
	} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	var orphan bool
	var blockedRefund *uuid.UUID
	err = s.tx(ctx, func(q *db.Queries) error {
		p, err := q.LockTicketPurchase(ctx, id)
		if err != nil {
			return err
		}
		orphan = p.OwnerID == nil && p.Status != "refunded"
		if p.Status != "pending" {
			return nil
		}
		if (p.CheckoutSessionID != nil && *p.CheckoutSessionID != sess.ID) || sess.ClientReferenceID != id.String() || sess.AmountTotal != int(p.AmountYen) || sess.Currency != "jpy" {
			return fmt.Errorf("%w: ticket checkout does not match purchase", errWebhookPermanent)
		}
		p, err = q.MarkTicketPurchasePaid(ctx, db.MarkTicketPurchasePaidParams{ID: id, PaymentIntentID: &sess.PaymentIntent, CheckoutSessionID: &sess.ID})
		if err != nil {
			return err
		}
		version := ticketWordingVersion
		if err := q.UpdateTicketPurchaseWording(ctx, db.UpdateTicketPurchaseWordingParams{ID: id, WordingVersion: &version}); err != nil {
			return err
		}
		// ロットの id は購入の id とは別の固有値にする（000168）。購入との対応は purchase_id。
		lotID := uuid.New()
		if err := q.CreateTicketLot(ctx, db.CreateTicketLotParams{ID: lotID, PurchaseID: &id, OwnerID: p.OwnerID, Quantity: p.Quantity, PaidAt: *p.PaidAt}); err != nil {
			return err
		}
		if err := q.InsertTicketLedger(ctx, db.InsertTicketLedgerParams{ID: uuid.New(), LotID: lotID, PurchaseRef: &id, OperationKey: "purchase-" + id.String(), Kind: "purchase", AvailableDelta: p.Quantity}); err != nil {
			return err
		}
		if nonJP {
			// 全量を返金に回す（利用可能残高 0）。返金される購入は紹介の起点にしない。
			refund, err := reserveTicketRefund(ctx, q, id)
			if err != nil {
				return err
			}
			blockedRefund = &refund.ID
			return nil
		}
		orphan = p.OwnerID == nil
		if p.ProductID == "six" || p.ProductID == "single" {
			return recordCoachingReferral(ctx, q, p.OwnerID, &p.ID, nil, p.ReferralCode)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if blockedRefund != nil {
		slog.Warn("non-jp card blocked", "ticket_purchase", id, "country", country)
		// 返金の記録は確定済み。Stripe への返金が一時的に失敗しても tick が拾い直す。
		if err := s.processTicketRefund(ctx, *blockedRefund); err != nil {
			slog.Error("non-jp ticket refund", "refund", *blockedRefund, "err", err)
		}
		return nil
	}
	// 決済中に退会済みだった場合は利用先がないため、未使用分の返金を確保する。
	if orphan {
		_, err = s.prepareTicketRefund(ctx, id)
	}
	return err
}

// 呼び出し側は利用者のロックを持つ。依頼作成と予約を同じトランザクションにする。
// 1回の添削にチケット1枚。報酬の元になる額（nominal_yen）は単発の料金と同じにし、報酬は700円に固定する。
// 予約で使える枚数から外し（申込み時点で残高が減る）、返却で消費・報酬を計上し、返却されずに終わったら戻す。
// kind（normal／reward）を指定したら、その種別のロットだけから確保する。足りなくても他の種別では代用しない（本体 #687）。
// ロットは失効の早いものから使う（ListTicketLots の並び）。
func (s *Server) reserveReviewTickets(ctx context.Context, q *db.Queries, p db.Profile, rr db.ReviewRequest, kind string) error {
	units := reviewTicketUnits
	price := reviewPriceYen
	all, err := q.ListTicketLots(ctx, &p.ID)
	if err != nil {
		return err
	}
	lots := make([]db.CoachingTicketLot, 0, len(all))
	var available int64
	for _, l := range all {
		if !ticketLotMatchesKind(l, kind) {
			continue
		}
		lots = append(lots, l)
		available += int64(l.Available)
	}
	if available < int64(units) {
		switch kind {
		case ticketKindNormal:
			return &ticketRuleError{"ticket_kind_unavailable", "通常チケットの残りがありません。お支払い方法を選び直してください"}
		case ticketKindReward:
			return &ticketRuleError{"ticket_kind_unavailable", "無料チケットの残りがありません。お支払い方法を選び直してください"}
		}
		return &ticketRuleError{"insufficient_tickets", "チケットが不足しています。購入後にもう一度送信してください"}
	}
	reservation, err := q.CreateTicketReservation(ctx, db.CreateTicketReservationParams{ID: uuid.New(), OwnerID: &p.ID, RequestID: &rr.ID, Quantity: units, NominalYen: price, SharePercent: reviewSharePercent})
	if err != nil {
		return err
	}
	remaining := units
	for _, l := range lots {
		n := min(remaining, l.Available)
		if n == 0 {
			break
		}
		if err := q.CreateTicketAllocation(ctx, db.CreateTicketAllocationParams{ReservationID: reservation.ID, LotID: l.ID, Quantity: n}); err != nil {
			return err
		}
		if err := moveTickets(ctx, q, l.ID, "reserve-"+reservation.ID.String()+"-"+l.ID.String(), "reserve", -n, n, 0, 0); err != nil {
			return err
		}
		remaining -= n
	}
	return nil
}

// coachCausedReviewEnd は、戻し対象の予約に紐づく依頼が運営者・コーチ都合の終了
// （コーチの辞退・タイムアウト。依頼行の withdrawn_at / timed_out_at が印）かどうかを返す（本体 #797）。
// 依頼行がない・読めない・印がない場合（選手キャンセル・再提出期限切れ・未割当の期限切れ・
// 相談の予約・依頼が消えている場合を含む）は false を返し、出し直さない（fail-closed）。
func coachCausedReviewEnd(ctx context.Context, q *db.Queries, reservation db.CoachingTicketReservation) (bool, error) {
	return coachCausedEnd(ctx, q, reservation.RequestID)
}

// coachCausedEnd は coachCausedReviewEnd の依頼IDだけを取る形（クーポンの戻しでも使う。本体 #1031）。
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

// reissueExpiredRewardLot は、期限切れで失効に回った特典ロットを、出し直した日を付与日とする
// 新規ロット1枚として出し直す（本体 #797）。旧ロットの期限延長ではない。
// 紹介の付与回数制限に触れないよう rewards 行は作らず、台帳は既存の 'referral_grant' 種別で
// 操作キーに reissue を含めて出し直しと分かるように残す。通知は紹介特典付与時の流儀に合わせる。
func reissueExpiredRewardLot(ctx context.Context, q *db.Queries, lot db.CoachingTicketLot, reservation db.CoachingTicketReservation) error {
	if lot.OwnerID == nil {
		return nil
	}
	id := uuid.New()
	if err := q.CreateReferralReissueLot(ctx, db.CreateReferralReissueLotParams{ID: id, OwnerID: lot.OwnerID}); err != nil {
		return err
	}
	if err := q.InsertTicketLedger(ctx, db.InsertTicketLedgerParams{ID: uuid.New(), LotID: id, OperationKey: "reissue-" + reservation.ID.String() + "-" + lot.ID.String(), Kind: "referral_grant", AvailableDelta: 1}); err != nil {
		return err
	}
	wanted, err := notificationWanted(ctx, q, *lot.OwnerID, notifyCoaching, true)
	if err != nil {
		return err
	}
	if !wanted {
		return nil
	}
	title := "紹介特典：期限切れの無料チケットを出し直しました"
	body := "運営者・コーチの都合で終わったスタンダードで使った分を出し直しました。新しい" + legacyRewardTicketTerms
	url, role := "/me/coaching/tickets", "player"
	title, body = localizeNotificationText(ctx, q, *lot.OwnerID, title, body)
	return q.InsertMessageNotification(ctx, db.InsertMessageNotificationParams{
		ID: uuid.New(), RecipientID: *lot.OwnerID, Title: &title, Body: &body, Url: &url, CoachingRole: &role,
	})
}

func settleReviewTickets(ctx context.Context, q *db.Queries, reservation db.CoachingTicketReservation, consume bool) error {
	t, err := q.LockTicketReservation(ctx, reservation.ID)
	if err != nil {
		return err
	}
	if t.Status != "reserved" {
		return nil
	}
	allocations, err := q.ListTicketAllocations(ctx, t.ID)
	if err != nil {
		return err
	}
	kind := "release"
	if consume {
		kind = "consume"
	}
	var reissueLots []db.CoachingTicketLot
	for _, a := range allocations {
		available, consumed, expired := a.Quantity, int32(0), int32(0)
		if consume {
			available = 0
			consumed = a.Quantity
		} else {
			// 戻す時点でロットの期限を過ぎていたら、使える枚数には戻さず失効に回す。
			l, err := q.LockTicketLot(ctx, a.LotID)
			if err != nil {
				return err
			}
			forfeit := l.ExpiresAt != nil && !l.ExpiresAt.After(time.Now())
			refundInvalidated := false
			if l.Kind == "referral_reward" {
				refunded, err := q.ReferralRewardHasRefund(ctx, l.ID)
				if err != nil {
					return err
				}
				refundInvalidated = refunded
				forfeit = forfeit || refunded
			}
			if forfeit {
				available, expired = 0, a.Quantity
			}
			// 本体 #797：特典ロットが期限切れで失効に回り、返金による取消しではなく、
			// 運営者・コーチ都合の終了なら、新規ロット1枚を出し直す。
			if l.Kind == "referral_reward" && expired > 0 && !refundInvalidated {
				coachCaused, err := coachCausedReviewEnd(ctx, q, t)
				if err != nil {
					return err
				}
				if coachCaused {
					reissueLots = append(reissueLots, l)
				}
			}
		}
		k := kind
		if expired > 0 {
			k = "expire"
		}
		if err := moveTicketsExpiring(ctx, q, a.LotID, kind+"-"+t.ID.String()+"-"+a.LotID.String(), k, available, -a.Quantity, consumed, 0, expired); err != nil {
			return err
		}
		if !consume && expired > 0 {
			if err := q.CancelReleasedReferralReward(ctx, a.LotID); err != nil {
				return err
			}
		}
	}
	for _, l := range reissueLots {
		if err := reissueExpiredRewardLot(ctx, q, l, t); err != nil {
			return err
		}
	}
	state := "released"
	if consume {
		state = "consumed"
	}
	if err := q.SettleTicketReservation(ctx, db.SettleTicketReservationParams{ID: t.ID, Status: state}); err != nil {
		return err
	}
	if consume {
		return q.RecordTicketReviewEarnings(ctx, t.ID)
	}
	return nil
}

func (s *Server) releaseExpiredTickets(ctx context.Context) (int, error) {
	rows, err := s.q.ListTicketReservationsToRelease(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, t := range rows {
		released := false
		err = s.tx(ctx, func(q *db.Queries) error {
			// 回答処理と同じ順（依頼→予約→ロット）でロックする。
			if t.RequestID != nil {
				rr, e := q.LockTicketReview(ctx, *t.RequestID)
				if e != nil && !errors.Is(e, pgx.ErrNoRows) {
					return e
				}
				if e == nil && rr.Status != "expired" {
					return nil
				}
			}
			current, e := q.LockTicketReservation(ctx, t.ID)
			if e != nil {
				return e
			}
			if current.Status != "reserved" {
				return nil
			}
			if e = settleReviewTickets(ctx, q, current, false); e != nil {
				return e
			}
			released = true
			return nil
		})
		if err != nil {
			return n, err
		}
		if released {
			n++
		}
	}
	return n, nil
}

func (s *Server) attachTicketReservation(ctx context.Context, out map[string]any, id uuid.UUID) error {
	t, err := s.q.GetTicketReservationForReview(ctx, &id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	out["tickets"] = map[string]any{"quantity": t.Quantity, "status": t.Status, "nominal_yen": t.NominalYen}
	return nil
}

func (s *Server) myTicketPurchase(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	purchase, err := s.q.GetTicketPurchase(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (purchase.OwnerID == nil || *purchase.OwnerID != p.ID)) {
		Error(w, 404, "not_found", "見つかりませんでした")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	// 戻り画面は URL（?purchase=）だけで「購入済み」と決めない。支払い待ちの間は Stripe の支払い画面の状態を読み、
	// 完了していれば Webhook と同じ処理で残高を付ける（何度通しても1回分。Webhook を正とする設計は変えない。本体 #569）。
	checkout := ""
	if purchase.Status == "pending" && purchase.CheckoutSessionID != nil && s.stripe.Configured() {
		sess, err := s.stripe.GetCheckoutSession(r.Context(), *purchase.CheckoutSessionID)
		if err != nil {
			writeCheckoutError(w, fmt.Errorf("%w: %w", errStripe, err))
			return
		}
		checkout = sess.Status
		if sess.ID == *purchase.CheckoutSessionID && sess.Status == "complete" {
			if err := s.completeTicketCheckout(r.Context(), sess); err != nil {
				MapDBError(w, err)
				return
			}
			if purchase, err = s.q.GetTicketPurchase(r.Context(), id); err != nil {
				MapDBError(w, err)
				return
			}
		}
	}
	out := map[string]any{"id": purchase.ID, "status": purchase.Status, "return_path": purchase.ReturnPath, "checkout_status": checkout,
		"quantity": purchase.Quantity, "amount_yen": purchase.AmountYen, "paid_at": purchase.PaidAt, "expires_at": nil}
	if purchase.Status != "pending" {
		if l, err := s.q.GetPurchasedTicketLot(r.Context(), &id); err == nil {
			out["expires_at"] = l.ExpiresAt
			// 海外発行カードで全量を返金に回した購入は、戻り画面に単発と同じ理由を返す（本体 #796 と同じ文言）。
			// 全量が一度も使われずに返金へ回った購入だけ発行国を読み直す（それ以外では Stripe を呼ばない）。
			if l.Refunded == purchase.Quantity && l.Consumed == 0 && l.Reserved == 0 && l.Expired == 0 &&
				purchase.PaymentIntentID != nil && s.stripe.Configured() {
				if pi, err := s.stripe.GetPaymentIntent(r.Context(), *purchase.PaymentIntentID); err == nil {
					if blocked, berr := s.cardCountryBlocked(r.Context(), s.q, purchase.OwnerID, pi); berr == nil && blocked {
						Error(w, http.StatusUnprocessableEntity, "card_country_not_supported", nonJPCardMessage)
						return
					}
				}
			}
		}
	}
	JSON(w, 200, out)
}

// remindTicketExpiry は tick から呼ぶ。失効の7日前と30日前に、未使用の枚数と失効日時を本人に知らせる（本体 #569）。
// 7日前を先に見るので、7日前を切ってから見つけたロットには7日前の知らせだけを送る。送る前に印を付け、二重に送らない。
func (s *Server) remindTicketExpiry(ctx context.Context) (int, error) {
	n := 0
	for _, days := range []int32{7, 30} {
		rows, err := s.q.ListTicketLotsToRemind(ctx, days)
		if err != nil {
			return n, err
		}
		for _, l := range rows {
			if _, err := s.q.MarkTicketLotReminded(ctx, db.MarkTicketLotRemindedParams{ID: l.ID, Days: days}); errors.Is(err, pgx.ErrNoRows) {
				continue
			} else if err != nil {
				return n, err
			}
			s.notify(ctx, *l.OwnerID, notifyImportant, ticketExpiryMessage(l.ID, days), 24*time.Hour)
			n++
		}
	}
	return n, nil
}

// ticketExpiryMessage は、チケットの失効が近いことの知らせ。表題1行だけにし、
// 枚数と失効日時はマイページのチケットの画面で見せる（本体 #609）。
func ticketExpiryMessage(lot uuid.UUID, days int32) push.Message {
	return push.Message{
		Title: fmt.Sprintf("チケットの有効期限まであと%d日以内です", days),
		URL:   "/me/coaching/tickets",
		Tag:   fmt.Sprintf("ticket-expiry-%d-%s", days, lot),
	}
}
