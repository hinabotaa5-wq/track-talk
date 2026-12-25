package httpx

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/logval"
	"github.com/hinata/track-talk/apps/api/internal/stripe"
	"github.com/jackc/pgx/v5"
)

// フォーム添削の支払い（Stripe Checkout）。Stripe の鍵があるときだけ使い、なければ支払いなしのデモ版。
// 送ると支払い画面に進み、支払いが届いたら選んだコーチに依頼が届く。
// カード（Apple Pay・Google Pay を含む）は仮押さえして、返却で確定、目安を過ぎたら取り消す。
// PayPay は仮押さえができないので、その場で払って、目安を過ぎたら返金する（今は受け付けていない。reviewPaymentMethods）。

// 動画添削（スタンダード）の共通の料金（単発1回）。価格申請制（本体 #1052）で、コーチごとの有効価格
// （coach_prices、承認・切り替え済みのもの）があればそれを使い、価格が未設定のコーチにはこの額を使う（フォールバック）。
// 依頼の base_price_yen は作成時の価格で固定され、報酬はその70%。
// 変えるときは migrations の review_requests.base_price_yen の既定値と、画面の lib/review-pricing.ts も揃える。
const reviewPriceYen int32 = 1000

// 保護者が同意していない18歳未満の、保護者が払う契約の上限（design-review.md「18歳未満の支払い」）。
// 本人が自分で払う動画添削・追加相談は、この上限ではなく購入のたびの宣言で確かめる（minor_purchase.go）。
const defaultMinorMonthlyLimit = 3000

// fullPriceReviewPayment は、クーポンを使わずにその依頼の価格どおりに払った支払いか（紹介の対象）。
func fullPriceReviewPayment(pay db.ReviewPayment, rr db.ReviewRequest) bool {
	return !rr.UseTickets && rr.CouponDiscountYen == 0 && pay.AmountYen == rr.BasePriceYen
}

// validReviewPayMethod は、動画添削の申込みで受け付ける支払い方法か。今使えない方法（PayPay）は断る。
func validReviewPayMethod(m string) bool { return slices.Contains(reviewPaymentMethods, m) }

func reviewPaymentJSON(p db.ReviewPayment) map[string]any {
	return map[string]any{
		"method":      p.Method,
		"amount_yen":  p.AmountYen,
		"status":      p.Status,
		"captured_at": p.CapturedAt,
		"canceled_at": p.CanceledAt,
		"refunded_at": p.RefundedAt,
	}
}

// attachReviewPayment は、依頼の JSON に支払いを足す。支払いがなければ null。
// 割引の種類（discount_kind：referral_code／coupon、記録の無い古い依頼は null）も足し、
// 申込後の注文内容で紹介コード割引をクーポンと書かないようにする（本体 #2492）。
func (s *Server) attachReviewPayment(ctx context.Context, out map[string]any, id uuid.UUID) error {
	out["payment"] = nil
	out["discount_kind"] = nil
	kind, _, _, _, _, _, err := s.q.ReviewDiscountSnapshot(ctx, id)
	if err != nil {
		return err
	}
	if kind != nil {
		out["discount_kind"] = *kind
	}
	p, err := s.q.GetLatestReviewPayment(ctx, &id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	out["payment"] = reviewPaymentJSON(p)
	return nil
}

// attachReviewPaymentAndUSD は、依頼者向けの詳細に支払いを足す。ドルの依頼は円の金額を外し、
// ドルの請求額と支払い状態（usd_payment）を足す（本体 #2487）。
func (s *Server) attachReviewPaymentAndUSD(ctx context.Context, out map[string]any, id uuid.UUID) error {
	if err := s.attachReviewPayment(ctx, out, id); err != nil {
		return err
	}
	return s.attachRequesterUSDAmount(ctx, s.q, out)
}

// reviewCheckoutName は、Stripe Checkout（Apple Pay シート・領収明細を含む）に
// 出る商品名。プレミアムは「プレミアム／Premium review」、それ以外は従来どおり
// 「スタンダード／Standard review」（本体 #2091）。
func reviewCheckoutName(plan, locale string) string {
	if locale == "en" {
		if plan == planPremium {
			return "Premium review"
		}
		return "Standard review"
	}
	if plan == planPremium {
		return "プレミアム"
	}
	return "スタンダード"
}

// checkoutContactEmail は、Stripe 決済の連絡先メールに事前入力するログイン中メールを返す（本体 #2283）。
// 支払う本人がログインしている場合だけ使う。別人・未ログイン・メール無しでは空を返し、手入力に任せる。
// 保護者が払う経路では呼ばない（支払う人のメールとログイン中メールが違うため）。
func checkoutContactEmail(ctx context.Context, payer uuid.UUID) string {
	identity, ok := userIdentity(ctx)
	if !ok || identity.UserID != payer {
		return ""
	}
	return strings.TrimSpace(identity.Email)
}

// reviewCheckoutURL は、依頼の支払い画面の URL を返す。まだ使える画面があればそれを、なければ新しく作る。
// minor は、18歳未満の本人が自分で払う支払いか。支払いの行に印を付け、返金を後から集計できるようにする。
func (s *Server) reviewCheckoutURL(ctx context.Context, q *db.Queries, rr db.ReviewRequest, method string, code *string, minor bool) (string, uuid.UUID, error) {
	p, err := q.GetReusableReviewPayment(ctx, db.GetReusableReviewPaymentParams{RequestID: &rr.ID, Method: method})
	if err == nil {
		return p.CheckoutUrl, p.ID, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", uuid.Nil, err
	}
	price := reviewCashPrice(rr)
	id := uuid.New()
	page := s.cfg.WebBaseURL + "/coaching/requests/" + rr.ID.String()
	// q はロックを持つトランザクションのクエリのことがある。プールから
	// 別の接続を取ると、接続が尽きたときに全員が止まるので q で読む。
	locale := recipientLocaleQ(ctx, q, rr.RequesterID)
	// 商品名は plan で出し分ける（本体 #2091）。tier はコーチ区分（"coach"）で
	// プランではないため、tier で判定するとプレミアムでも「スタンダード」に
	// なっていた。
	name := reviewCheckoutName(rr.Plan, locale)
	params := stripe.CheckoutParams{
		Name:           name,
		Locale:         locale,
		AmountYen:      int(price),
		SuccessURL:     page + "?paid=1",
		CancelURL:      page,
		Reference:      id.String(),
		Metadata:       withCoachMetadata(map[string]string{"kind": "review", "request_id": rr.ID.String(), "payment_id": id.String()}, paymentCoach(rr.CoachID, rr.RequestedCoachID), int64(rr.BasePriceYen)),
		ExpiresAt:      time.Now().Add(checkoutMinLife),
		IdempotencyKey: "checkout-" + id.String(),
		CustomerEmail:  checkoutContactEmail(ctx, rr.RequesterID),
	}
	if method == "card" {
		// Apple Pay・Google Pay はカードとして出る。
		params.PaymentMethodTypes = []string{"card"}
		params.CaptureManual = true
	} else {
		params.PaymentMethodTypes = []string{"paypay"}
	}
	sess, err := s.stripe.CreateCheckoutSession(ctx, params)
	if err != nil {
		return "", uuid.Nil, fmt.Errorf("%w: %w", errStripe, err)
	}
	expires := params.ExpiresAt
	if sess.ExpiresAt > 0 {
		expires = time.Unix(sess.ExpiresAt, 0)
	}
	if _, err := q.CreateReviewPayment(ctx, db.CreateReviewPaymentParams{
		ID: id, RequestID: &rr.ID, PayerID: &rr.RequesterID, Method: method, AmountYen: price,
		CheckoutSessionID: sess.ID, CheckoutUrl: sess.URL, SessionExpiresAt: expires, Minor: minor, ReferralCode: code,
	}); err != nil {
		return "", uuid.Nil, err
	}
	if err := q.RecordPaymentSource(ctx, rr.ID, id); err != nil {
		return "", uuid.Nil, err
	}
	return sess.URL, id, nil
}

// unpaidReviewRetention は、未払いの依頼を消すまでの時間（queries/review_payment.sql の
// DeleteUnpaidReviewRequests の interval '2 hours' と揃える）。
const unpaidReviewRetention = 2 * time.Hour

// maxUnpaidReviews は、同じ人が同時に持てる未払いの依頼の数（穴調査 9-5）。
const maxUnpaidReviews = 3

// requireUnpaidReviewRoom は、未払いの依頼が上限に達していれば 429 を返して false にする。
// 同じ人の作成を1つずつにするロック（LockReviewRequester）の中で数える。locked は呼び出し側で取得済みか。
func requireUnpaidReviewRoom(w http.ResponseWriter, r *http.Request, q *db.Queries, requester uuid.UUID, locked bool) bool {
	if !locked {
		if err := q.LockReviewRequester(r.Context(), requester); err != nil {
			MapDBError(w, err)
			return false
		}
	}
	n, err := q.CountAwaitingPaymentReviews(r.Context(), requester)
	if err != nil {
		MapDBError(w, err)
		return false
	}
	if n >= maxUnpaidReviews {
		Error(w, http.StatusTooManyRequests, "too_many_unpaid", "お支払いがまだの申込みが3件あります。お支払いを済ませるか取り消してから、もう一度お申し込みください")
		return false
	}
	return true
}

// checkoutReviewRequest は、支払いがまだの依頼の支払い画面を開き直す。
// 18歳未満は、開き直すときも宣言（guardian_permission）が要る。
func (s *Server) checkoutReviewRequest(w http.ResponseWriter, r *http.Request) {
	rr, ok := s.requesterReview(w, r)
	if !ok {
		return
	}
	var req struct {
		Method       string `json:"method"`
		ReferralCode string `json:"referral_code"`
		minorDeclarationReq
	}
	if err := DecodeJSON(r, &req); err != nil || !validReviewPayMethod(req.Method) {
		FieldError(w, map[string]string{"method": "支払い方法を選んでください"})
		return
	}
	if rr.HealthHoldAt != nil || rr.Status != "awaiting_payment" || !rr.DueAt.After(time.Now().Add(checkoutMinLife)) {
		Error(w, http.StatusConflict, "conflict", "この依頼はお支払いを待っていません")
		return
	}
	// 未払いの依頼は作成から2時間で消える（DeleteUnpaidReviewRequests）。開き直した支払い画面が
	// 依頼の削除後に払われないよう、削除予定時刻より前に閉じる画面だけを開く（穴調査 3-8）。
	cleanupAt := rr.CreatedAt.Add(unpaidReviewRetention)
	if rr.UnpaidCleanupAt != nil {
		cleanupAt = *rr.UnpaidCleanupAt
	}
	if !cleanupAt.After(time.Now().Add(checkoutMinLife)) {
		Error(w, http.StatusConflict, "checkout_window_closed", "お支払いの期限が過ぎました。もう一度お申し込みください")
		return
	}
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	// 開き直しでは紹介コードを受け付けない（#2151）。申込み時に紹介コード割引が付いた依頼は、
	// reviewCheckoutFor が申込み時のコード（スナップショット）を使う。それ以外では、古い Web から
	// referral_code が届いても割引されない支払いに紹介を記録しないよう、エラーにせず無視する。
	url, err := s.reviewCheckoutFor(r.Context(), rr, p, req.Method, "", req.minorDeclarationReq)
	if err != nil {
		writeCheckoutError(w, err)
		return
	}
	out := s.reviewRequestJSON(rr)
	out["checkout_url"] = url
	JSON(w, http.StatusOK, out)
}

// reviewCheckoutFor は、未成年（の可能性がある人）の購入前チェック（decl）を確かめ、支払い画面の URL を返す。
// 支払い画面を作るのと同じトランザクションで宣言を残す。保護者同意の有無とその月の上限では止めない（未成年の当月累計上限は別に判定する）。
// 本人・依頼のロック内で記録する。成人と確定できる人はチェックを求めず、記録も作らない（本体 #1045）。
func (s *Server) reviewCheckoutFor(ctx context.Context, rr db.ReviewRequest, p db.Profile, method, referralCode string, decl minorDeclarationReq) (string, error) {
	// 購入資格は支払い画面を作る直前にも確かめる。申込作成後にスイッチが切れた・居住地が
	// 変わった場合の開き直しも新規購入として止める（US配線 A02）。
	if err := s.requireReviewPurchaseEligible(ctx, p.ID); err != nil {
		return "", err
	}
	if err := requireMinorPurchaseAmount(p, reviewCashPrice(rr), time.Now()); err != nil {
		return "", err
	}
	// 未成年（の可能性がある人）の海外コーチ申込みは、支払い画面の開き直しでも進めない（本体 #2090）。
	// 保護者許可チェックを求める前に、正しい理由で止める。
	coachID := rr.RequestedCoachID
	if coachID == nil {
		coachID = rr.CoachID
	}
	if coachID != nil {
		if coachProfile, err := s.q.GetCoachProfile(ctx, *coachID); err == nil {
			if err := requireCoachAgeEligible(p, coachProfile.CountryCode, time.Now()); err != nil {
				return "", err
			}
		}
	}
	if err := requireReviewDeclaration(ctx, p, true, decl); err != nil {
		return "", err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	q := s.q.WithTx(tx)
	// 1つの申込みに支払い画面は1つ（本体 #569）。同時に開き直しても、依頼の行のロックで順に通し、
	// 2つ目は1つ目が作った画面をそのまま返す（GetReusableReviewPayment）。
	if _, err := q.LockReviewRequest(ctx, rr.ID); err != nil {
		return "", err
	}
	if err := q.LockReviewRequester(ctx, p.ID); err != nil {
		return "", err
	}
	// 当月累計上限（本体 #1594）は本人ロックの中で判定し、同時購入で上限をすり抜けないようにする。
	// 同じ依頼の既存の決済画面は累計から除き、二重に数えない。
	if err := requireMinorMonthlyCumulative(ctx, tx, p, reviewCashPrice(rr), time.Now(), &rr.ID, nil); err != nil {
		return "", err
	}
	// 指名したコーチが今も受け付けているかを、支払い画面を作る（開き直す）たびに確かめる（本体 #2000）。
	// 申込みを作った後に受付を止めた・国内コーチの報酬口座が無効になったコーチには払えないようにする。
	if err := requireReviewCoachAccepting(ctx, q, rr.RequestedCoachID); err != nil {
		return "", err
	}
	coach := rr.RequestedCoachID
	if coach == nil {
		coach = rr.CoachID
	}
	// 支払いの行もロックを持つ接続で作る。別の接続を待つと、同時に来たときに接続が尽きて止まる。
	code, err := usableReferralCode(ctx, q, p.ID, referralCode)
	if err != nil {
		return "", err
	}
	// 紹介コード割引の依頼は申込時点のコードで固定する（開き直しで差し替えない）。
	if kind, _, _, _, _, snap, err := q.ReviewDiscountSnapshot(ctx, rr.ID); err == nil &&
		kind != nil && *kind == "referral_code" && snap != nil {
		code = snap
	}
	url, paymentID, err := s.reviewCheckoutURL(ctx, q, rr, method, code, false)
	if err != nil {
		return "", err
	}
	if err := recordPurchaseNotice(ctx, q, p, minorPurchase{paymentID: &paymentID, refType: "review", refID: rr.ID, amount: reviewCashPrice(rr), coachID: coach}, decl); err != nil {
		return "", err
	}
	return url, tx.Commit(ctx)
}

// completeReviewCheckout は、添削の支払い（カードは仮押さえ）が届いたら依頼を割り当ての待ち行列に入れる。
// 入れられないもの（目安を過ぎた、二重の支払い）は取り消すか返金する。
func (s *Server) completeReviewCheckout(ctx context.Context, sess stripe.CheckoutSession) error {
	if sess.PaymentIntent == "" {
		return nil
	}
	pay, err := s.q.GetReviewPaymentBySession(ctx, sess.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		// 支払い行の無い完了（セッション作成後に DB 記録が失敗した孤児 Checkout）。仮押さえが残ったままに
		// ならないよう運営に知らせる（穴調査 3-5）。自動の返金・取り消しはしない。再送ループにもしない。
		s.alertUnknownCheckout(ctx, sess)
		return nil
	}
	if err == nil && pay.Status != "pending" {
		return nil
	}
	if err != nil {
		return err
	}
	// 支払い画面の金額・通貨が、こちらが作った支払いと一致することを確かめる。合わないものは完了させない。
	if sess.AmountTotal != int(pay.AmountYen) || sess.Currency != "jpy" {
		slog.Warn("review checkout mismatch", "payment", pay.ID, "want", pay.AmountYen, "got", sess.AmountTotal, "currency", logval.String(sess.Currency))
		return fmt.Errorf("%w: review checkout does not match payment", errWebhookPermanent)
	}
	status := "captured"
	if pay.Method == "card" {
		// 仮押さえのときは payment_status が unpaid のまま届くので、支払いそのものの状態を確かめる。
		pi, err := s.stripe.GetPaymentIntent(ctx, sess.PaymentIntent)
		if err != nil {
			return err
		}
		switch pi.Status {
		case "requires_capture":
			status = "authorized"
		case "succeeded":
		default:
			return nil
		}
		// 申告居住国の条件に合わないカードは、仮押さえ成立後・打診（申込み）作成前に
		// 取り消す（本体 #796、US配線 A02 で居住国切替）。発行国が取れないときはブロックしない。
		if status == "authorized" {
			logUnknownCardCountry(cardKindReview, pay.ID.String(), pi)
			blocked, err := s.cardCountryBlocked(ctx, s.q, pay.PayerID, pi)
			if err != nil {
				return err
			}
			if blocked {
				return s.cancelNonJPCardCheckout(ctx, pay, sess.PaymentIntent, pi.CardCountry)
			}
		}
	} else if sess.PaymentStatus != "paid" {
		return nil
	}
	var started *db.ReviewRequest
	err = s.txRaw(ctx, func(q *db.Queries, tx pgx.Tx) error {
		if err := q.LockReviewAssignment(ctx); err != nil {
			return err
		}
		// 未成年の当月累計上限は、成立した時点でも本人ロックの中で再検査する（監査 B-01）。
		// 期限を過ぎて遅れて届いた正規通知が、間の別購入と合わせて上限を超える場合は
		// 依頼を始めず、started が nil のまま下の解放経路（仮押さえ取消・返金）に回す。
		exceeds := false
		if pay.PayerID != nil {
			if err := q.LockReviewRequester(ctx, *pay.PayerID); err != nil {
				return err
			}
			payer, err := q.GetProfileByID(ctx, *pay.PayerID)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if err == nil {
				exceeds, err = minorCompletionExceedsLimit(ctx, tx, payer, pay.AmountYen, time.Now())
				if err != nil {
					return err
				}
			}
		}
		var err error
		pay, err = q.MarkReviewPaymentPaid(ctx, db.MarkReviewPaymentPaidParams{
			Status: status, PaymentIntentID: &sess.PaymentIntent, CheckoutSessionID: sess.ID,
		})
		if err != nil {
			return err
		}
		if exceeds {
			slog.Warn("minor monthly limit exceeded at payment completion", "payment", pay.ID)
			return nil
		}
		// 依頼が消えている（支払い画面を開いたまま退会した等、#2345）なら、started が nil のまま
		// 下の解放経路で仮押さえを取り消す（payer_id の有無は問わない）。
		if pay.RequestID == nil {
			return nil
		}
		// 支払い画面を作った後に指名コーチが受付を止めた（口座が無効になった）ら、割り当てずに
		// started が nil のまま下の解放経路（仮押さえの取り消し・返金と、その通知）に回す（本体 #2000）。
		if waiting, err := q.GetReviewRequest(ctx, *pay.RequestID); err == nil && waiting.RequestedCoachID != nil {
			accepting, err := q.ReviewCoachAcceptingPayments(ctx, *waiting.RequestedCoachID)
			if err != nil {
				return err
			}
			if !accepting {
				slog.Warn("nominated coach stopped accepting before payment completed", "payment", pay.ID)
				return nil
			}
		} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		rr, err := q.StartPaidReviewRequest(ctx, *pay.RequestID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		rr, err = s.assignReview(ctx, q, rr)
		if err != nil {
			return err
		}
		started = &rr
		if err := q.ConfirmGuardianPurchase(ctx, db.ConfirmGuardianPurchaseParams{Payment: pay.ID, Coach: rr.RequestedCoachName}); err != nil {
			return err
		}
		// 紹介の対象はクーポン利用以外の購入（紹介コード割引購入を含む、#2088）。
		fullPrice := fullPriceReviewPayment(pay, rr)
		if status == "captured" && !rr.UseTickets && pay.AmountYen == rr.BasePriceYen-rr.CouponDiscountYen {
			return recordCoachingReferral(ctx, q, pay.PayerID, &pay.ID, pay.ReferralCode)
		}
		// 単発カードは決済完了（仮押さえ）の時点で紹介コードを発行し、カウントは capture で行う（本体 #686）。
		// 紹介コードを入れた購入は capture で数えられ得るので、ここでは起点にしない（数えられなければ capture で発行）。
		// この起点の周は capture まで付与を保留し、仮押さえが解放されたら DB のトリガーで無効になる。
		if status == "authorized" && fullPrice && pay.PayerID != nil && pay.ReferralCode == nil {
			return q.IssueCoachingReferralOrigin(ctx, db.IssueCoachingReferralOriginParams{Owner: *pay.PayerID, PaymentID: &pay.ID})
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if started == nil {
		if err := s.releaseReviewPayment(ctx, pay); err != nil {
			// 取り消せなかったものは tick が拾い直す（ListReviewPaymentsToRelease。退会後に払われた親のない
			// 仮押さえも対象、#2345）。Webhook を失敗にしても、再送時には pending でないので取り消しに進まない。
			slog.Error("release unstarted review payment", "payment", pay.ID, "err", err)
		}
		return nil
	}
	if err := s.deliverGuardianPurchase(ctx, pay.ID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		slog.Error("guardian purchase notice failed", "payment", pay.ID)
	}
	s.sendPendingOutbox(ctx, pushOutboxBatch)
	// 支払いのあとにコーチが決まった依頼は、相談文を訳す（海外コーチのときだけ）。Webhook を待たせないよう裏で行い、失敗はログだけ。
	if started.CoachID != nil {
		id := started.ID
		go s.translateReviewByID(context.WithoutCancel(ctx), id)
	}
	return nil
}

// nonJPCardMessage は、海外で発行されたカードを断ったときの理由の文言。
const nonJPCardMessage = "海外で発行されたカードはご利用いただけません。日本で発行された別のカードでお申し込みください。"

// cancelNonJPCardCheckout は、非JPカードの仮押さえを取り消し、依頼を作らずに
// 支払いを取り消し済みにする（本体 #796）。migration なし（通知の種別も増やさない）。
// 利用者への理由の表示は戻り値の文言で返し、戻り画面の sync が 422 で返す。
// 取り消しに成功したら理由の文言を返し、Webhook は再送で収束する（2回目は
// 支払いが pending でないため nil）。取り消し自体に失敗したときだけ err を返す。
func (s *Server) cancelNonJPCardCheckout(ctx context.Context, pay db.ReviewPayment, intentID, country string) error {
	slog.Warn("non-jp card blocked", "payment", pay.ID, "country", country)
	err := s.refundTx(ctx, func(tx pgx.Tx) error {
		q := db.New(tx)
		marked, err := q.MarkReviewPaymentPaid(ctx, db.MarkReviewPaymentPaidParams{
			Status: "authorized", PaymentIntentID: &intentID, CheckoutSessionID: pay.CheckoutSessionID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		canceled, err := s.stripe.CancelPaymentIntent(ctx, intentID, "non-jp-cancel-"+marked.ID.String())
		if err != nil {
			return fmt.Errorf("%w: %w", errStripe, err)
		}
		if canceled.Status != "canceled" || canceled.ID != intentID {
			return fmt.Errorf("%w: non-jp cancel unexpected status %q", errStripe, canceled.Status)
		}
		if _, err := q.MarkReviewPaymentReleased(ctx, marked.ID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	return &ticketRuleError{
		code:    "card_country_not_supported",
		message: nonJPCardMessage,
	}
}

// releaseReviewPayment は、仮押さえを取り消すか、確定済み（PayPay）なら全額を返金する。
func (s *Server) releaseReviewPayment(ctx context.Context, pay db.ReviewPayment) error {
	var notify bool
	err := s.refundTx(ctx, func(tx pgx.Tx) error {
		q := db.New(tx)
		var err error
		pay, err = q.GetReviewPaymentForRefund(ctx, pay.ID)
		if err != nil {
			return err
		}
		if pay.Status != "authorized" && pay.Status != "captured" {
			return nil
		}
		if pay.PaymentIntentID == nil {
			return errors.New("payment has no payment intent")
		}
		kind := ""
		var pendingRefundID *string
		if pay.Status == "authorized" {
			var canceled stripe.PaymentIntent
			canceled, err = s.stripe.CancelPaymentIntent(ctx, *pay.PaymentIntentID, "cancel-"+pay.ID.String())
			if canceled.Status == "canceled" && canceled.ID == *pay.PaymentIntentID {
				kind = "review_cancel"
			}
			if err != nil {
				// Stripe 側で既に取り消し・失効していた仮押さえは取り消せずに断られる。そのときは DB も
				// 取り消し済みに寄せ、tick が毎回同じ行で失敗し続けないようにする（#2345）。
				// こちらが取り消したのではないので、取り消しの通知は出さない。
				if pi, gerr := s.stripe.GetPaymentIntent(ctx, *pay.PaymentIntentID); gerr == nil && pi.ID == *pay.PaymentIntentID && pi.Status == "canceled" {
					slog.Warn("review payment already canceled on stripe", "payment", pay.ID)
					if _, err := q.MarkReviewPaymentReleased(ctx, pay.ID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
						return err
					}
					return nil
				}
			}
		} else {
			var refund stripe.Refund
			key, failedBefore, kerr := s.reviewRefundKey(ctx, pay)
			if kerr != nil {
				return fmt.Errorf("%w: %w", errStripe, kerr)
			}
			if failedBefore >= reviewRefundMaxAttempts {
				// 上限まで失敗した返金は作り直さず、運営の手作業に回す（差分監査 M-2）。
				// 止めたことは、1回目の失敗の知らせとは別のキーで1回だけ知らせる（再監査 M2-C）。
				s.alertReviewRefundExhausted(ctx, pay, failedBefore)
				return fmt.Errorf("%w: %w (%d times)", errStripe, errReviewRefundExhausted, failedBefore)
			}
			refund, err = s.stripe.CreateReviewRefund(ctx, *pay.PaymentIntentID, int(pay.AmountYen), key, pay.ID.String())
			if refund.ID != "" && refund.Amount == int(pay.AmountYen) {
				switch refund.Status {
				case "succeeded":
					kind = "review_refund"
				case "pending", "requires_action":
					kind, pendingRefundID = "review_refund", &refund.ID
				}
			}
			if err == nil && kind == "" {
				// failed / canceled（や想定外の状態・金額不一致）は返金できていない。
				// 種類が空のまま返金済みにせず、captured のまま残してエラーにし、
				// 既存の再試行（tick の ListReviewPaymentsToRelease が拾い直し、
				// 失敗分は TouchReviewPayment で後ろに回る）に乗せる（本体 #2496）。
				err = fmt.Errorf("review refund not completed: status %q failure_reason %q amount %d",
					refund.Status, refund.FailureReason, refund.Amount)
				if reviewRefundTerminalFailure(refund.Status) {
					s.alertReviewRefundFailed(ctx, pay, failedBefore+1)
				}
			}
		}
		if err != nil {
			return fmt.Errorf("%w: %w", errStripe, err)
		}
		_, err = q.MarkReviewPaymentReleased(ctx, pay.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil || kind == "" || pay.PayerID == nil {
			return err
		}
		if kind == "review_cancel" && pay.RequestID != nil {
			// 期限切れ系の取り消しは期限切れ通知の1通に統合したため、別通知は出さない（本体 #573）。
			// 実際の返金（review_refund）は資金の移動があるため従来どおり知らせる。
			if rr, err := q.GetReviewRequest(ctx, *pay.RequestID); err == nil && rr.Status == "expired" {
				return nil
			}
		}
		notify = pendingRefundID == nil
		return q.EnqueueReviewRefundNotice(ctx, db.EnqueueReviewRefundNoticeParams{
			OperationID: pay.ID, PaymentID: pay.ID, Kind: kind, PendingStripeRefundID: pendingRefundID,
		})
	})
	if err == nil && notify {
		s.deliverRefundCompletionNotice(ctx, pay.ID)
	}
	return err
}

// reviewRefundMaxAttempts は、添削の全額返金を作り直す回数の上限（差分監査 M-2）。
// 返金が failed / canceled で終わるのはカードの解約などで、すぐ作り直しても同じ結果になりやすいので、
// 上限に達したら作り直さずに運営へ知らせる。
const reviewRefundMaxAttempts = 3

// reviewRefundKey は、添削の全額返金に使う冪等キーと、それまでに failed / canceled で終わった返金の数を返す。
// 1回目は従来どおり refund-<支払いID>。前の返金が失敗で終わっていたら、失敗の数を付けた別のキーにする
// （同じキーでは Stripe がキーの有効期間の24時間、同じ失敗の返金を返し続けて作り直せないため。差分監査 M-2）。
// キーは Stripe 側の返金の状態だけで決まるので、成功した応答を受け取り損ねた再送でも同じキーになり、二重に返金しない。
func (s *Server) reviewRefundKey(ctx context.Context, pay db.ReviewPayment) (string, int, error) {
	key := "refund-" + pay.ID.String()
	refunds, err := s.stripe.ListPaymentIntentRefunds(ctx, *pay.PaymentIntentID)
	if err != nil {
		return "", 0, err
	}
	failed := 0
	for _, r := range refunds {
		if reviewRefundTerminalFailure(r.Status) {
			failed++
		}
	}
	if failed == 0 {
		return key, 0, nil
	}
	return fmt.Sprintf("%s-retry-%d", key, failed), failed, nil
}

// errReviewRefundExhausted は、添削の返金が上限まで失敗して作り直しを止めている状態（再監査 M2-C）。
// 運営へは知らせ済みで、定期処理では毎回 ERROR にせず WARN で記録する。
var errReviewRefundExhausted = errors.New("review refund failed up to the limit; manual action needed")

// reviewRefundTerminalFailure は、Stripe の返金がお金を動かさずに終わった状態か。
func reviewRefundTerminalFailure(status string) bool {
	return status == "failed" || status == "canceled"
}

// alertReviewRefundExhausted は、上限まで失敗して作り直しを止めたことを運営へ1回だけ知らせる（再監査 M2-C）。
// 1回目の失敗の知らせ（alertReviewRefundFailed）とはキーを分け、両方が届くようにする。
func (s *Server) alertReviewRefundExhausted(ctx context.Context, pay db.ReviewPayment, failed int) {
	intent := ""
	if pay.PaymentIntentID != nil {
		intent = *pay.PaymentIntentID
	}
	s.alertOps(ctx, "添削の返金の作り直しを止めました",
		fmt.Sprintf("添削の全額返金が Stripe で %d 回失敗（failed / canceled）したため、自動の作り直しを止めました。"+
			"利用者へはまだ返金されていません。Stripe のダッシュボードで原因を確認し、手動で返金してください。\n\n"+
			"payment: %s\npayment_intent: %s\nダッシュボード: https://dashboard.stripe.com/payments/%s",
			failed, pay.ID, intent, intent),
		"review-refund-exhausted-"+pay.ID.String())
}

// alertReviewRefundFailedLater は、返金済みにした添削の返金（pending で受け付けられたもの）が、
// 後から Stripe で failed / canceled になったことを運営へ知らせる（再監査 M2-A）。
// この場合、支払いの記録は返金済み（refunded）のまま残り、利用者へは返金されていない。記録は戻さず、
// 手動での返金を促す。同じ支払いに成功・処理中の返金が合計で全額分あるとき（#2539 の作り直しが通ったあとに
// 前の失敗が届いた、など）は知らせない。運営の一部返金（captured_payment_refunds）の失敗はそちらの記録が扱う。
// Webhook と日次照合の両方から呼ばれ、同じ返金につき1通だけ送る。知らせたら true。
func (s *Server) alertReviewRefundFailedLater(ctx context.Context, remote stripe.Refund) bool {
	if !reviewRefundTerminalFailure(remote.Status) || remote.PaymentIntent == "" || remote.ID == "" || remote.Currency != "jpy" {
		return false
	}
	var payID uuid.UUID
	var amount int32
	err := s.pool.QueryRow(ctx, `SELECT id, amount_yen FROM review_payments
 WHERE payment_intent_id=$1 AND status='refunded' AND refunded_at IS NOT NULL AND amount_yen=$2
   AND NOT EXISTS (SELECT 1 FROM captured_payment_refunds c WHERE c.stripe_refund_id=$3)
 LIMIT 1`, remote.PaymentIntent, remote.Amount, remote.ID).Scan(&payID, &amount)
	if errors.Is(err, pgx.ErrNoRows) {
		return false
	}
	if err != nil {
		slog.Warn("review refund failure check", "refund", logval.String(remote.ID), "err", err)
		return false
	}
	refunds, err := s.stripe.ListPaymentIntentRefunds(ctx, remote.PaymentIntent)
	if err != nil {
		slog.Warn("review refund failure check: list refunds", "refund", logval.String(remote.ID), "err", err)
		return false
	}
	covered := 0
	for _, r := range refunds {
		if r.ID == remote.ID || reviewRefundTerminalFailure(r.Status) {
			continue
		}
		covered += r.Amount
	}
	if covered >= int(amount) {
		return false
	}
	slog.Warn("review refund failed after being recorded as refunded", "payment", payID, "refund", logval.String(remote.ID))
	return s.alertOps(ctx, "添削の返金が後から失敗しました",
		fmt.Sprintf("返金済みにした添削の全額返金が、後から Stripe で失敗（%s）しました。アプリの記録は返金済みのままですが、"+
			"利用者へは返金されていません。Stripe のダッシュボードで原因を確認し、手動で返金してください。\n\n"+
			"payment: %s\nStripe 返金: %s\npayment_intent: %s\nダッシュボード: https://dashboard.stripe.com/payments/%s",
			remote.Status, payID, remote.ID, remote.PaymentIntent, remote.PaymentIntent),
		"review-refund-failed-later-"+remote.ID)
}

// alertReviewRefundFailed は、添削の返金が失敗で終わったことを運営へ1回だけ知らせる（差分監査 M-2）。
// 本文は支払いを特定できる ID だけにし、個人の情報は入れない。
func (s *Server) alertReviewRefundFailed(ctx context.Context, pay db.ReviewPayment, failed int) {
	intent := ""
	if pay.PaymentIntentID != nil {
		intent = *pay.PaymentIntentID
	}
	s.alertOps(ctx, "添削の返金が失敗しています",
		fmt.Sprintf("添削の全額返金が Stripe で失敗（failed / canceled）しました（これまで %d 回）。"+
			"%d 回までは定期処理が作り直し、それでも失敗したら作り直しを止めます。Stripe のダッシュボードで原因を確認し、"+
			"必要なら手動で返金してください。\n\npayment: %s\npayment_intent: %s\nダッシュボード: https://dashboard.stripe.com/payments/%s",
			failed, reviewRefundMaxAttempts, pay.ID, intent, intent),
		"review-refund-failed-"+pay.ID.String())
}

// captureReviewPayment は、返却された依頼の仮押さえを確定する。
func (s *Server) captureReviewPayment(ctx context.Context, pay db.ReviewPayment) error {
	if pay.PaymentIntentID == nil {
		return errors.New("payment has no payment intent")
	}
	if _, err := s.stripe.CapturePaymentIntent(ctx, *pay.PaymentIntentID, "capture-"+pay.ID.String()); err != nil {
		return fmt.Errorf("%w: %w", errStripe, err)
	}
	return s.tx(ctx, func(q *db.Queries) error {
		captured, err := q.MarkReviewPaymentCaptured(ctx, pay.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil || captured.RequestID == nil {
			return err
		}
		rr, err := q.GetReviewRequest(ctx, *captured.RequestID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil || rr.UseTickets || captured.AmountYen != rr.BasePriceYen-rr.CouponDiscountYen {
			return err
		}
		return recordCoachingReferral(ctx, q, captured.PayerID, &captured.ID, captured.ReferralCode)
	})
}

// captureReturnedReview は、返答を出したあとに呼ぶ。確定できなかったものは tick が拾い直す。
// 返却時点で紹介クーポンを有効化する（#2142）。PayPay等で付与が返却より先に
// 済んでいる場合も、読み取り・tickを待たずに使えるようにして通知する。
func (s *Server) captureReturnedReview(ctx context.Context, requestID uuid.UUID) {
	defer func() {
		if err := s.activateReferralGrants(ctx, uuid.Nil); err != nil {
			slog.Error("activate referral grants on return", "request", requestID, "err", err)
		}
	}()
	if !s.stripe.Configured() {
		return
	}
	pay, err := s.q.GetLatestReviewPayment(ctx, &requestID)
	if err != nil || pay.Status != "authorized" {
		return
	}
	if err := s.captureReviewPayment(ctx, pay); err != nil {
		slog.Error("capture review payment", "payment", pay.ID, "err", err)
		s.noteCaptureFailure(ctx, pay)
	}
}

// syncReviewPaymentIntentCanceled は、Stripe 側で取り消された・失効した仮押さえ（payment_intent.canceled）を
// 円の添削の支払いに写す（#2345）。これがないと、Stripe で仮押さえが失効しても DB は authorized のまま残る。
// 確定（captured）以降は変えない。対応する行がない（USD・パーソナル指導などの支払い）ときは何もしない。
func (s *Server) syncReviewPaymentIntentCanceled(ctx context.Context, pi stripe.PaymentIntent) error {
	if pi.ID == "" || pi.Status != "canceled" {
		return nil
	}
	// 返却前の依頼は終えて、選手・コーチ・運営者に知らせる（本体 B-1、review_auth_expiry.go）。
	return s.applyStripeAuthCanceled(ctx, pi.ID)
}

// touchReviewPayment は、Stripe で処理できなかった支払いを次の tick で後ろに回す。
// 断られ続ける支払いが50件たまっても、ほかの支払いが処理されないままにならないようにする。
func (s *Server) touchReviewPayment(ctx context.Context, id uuid.UUID) {
	if err := s.q.TouchReviewPayment(ctx, id); err != nil {
		slog.Error("touch review payment", "payment", id, "err", err)
	}
}

// settleReviewPayments は tick から呼ぶ。返却されたものを確定し、目安を過ぎたもの・始められなかったものを
// 取り消すか返金し、払わないまま支払い画面が閉じた依頼を消す。
func (s *Server) settleReviewPayments(ctx context.Context) (released int, err error) {
	if !s.stripe.Configured() {
		return 0, nil
	}
	// 返金の確定・capture・解放・未払い依頼の削除は互いに隔離し、1つの失敗で他を止めない（本体 #1979）。
	// 支払い1件ごとの失敗は Touch して後ろに回す既存設計のまま、段の失敗には数えない。
	var errs []error
	if err := s.settleCapturedRefunds(ctx); err != nil {
		errs = append(errs, fmt.Errorf("settle captured refunds: %w", err))
	}
	if capture, err := s.q.ListReviewPaymentsToCapture(ctx); err != nil {
		errs = append(errs, fmt.Errorf("list payments to capture: %w", err))
	} else {
		for _, pay := range capture {
			if err := s.captureReviewPayment(ctx, pay); err != nil {
				slog.Error("capture review payment", "payment", pay.ID, "err", err)
				// Stripe で仮押さえが失効していたら canceled に寄せる（本体 B-1）。そうでなければ後ろに回す。
				if !s.noteCaptureFailure(ctx, pay) {
					s.touchReviewPayment(ctx, pay.ID)
				}
			}
		}
	}
	if release, err := s.q.ListReviewPaymentsToRelease(ctx); err != nil {
		errs = append(errs, fmt.Errorf("list payments to release: %w", err))
	} else {
		for _, pay := range release {
			if err := s.releaseReviewPayment(ctx, pay); err != nil {
				if errors.Is(err, errReviewRefundExhausted) {
					// 運営へは知らせ済み。毎回の ERROR でログのアラートを鳴らし続けない（再監査 M2-C）。
					slog.Warn("release review payment", "payment", pay.ID, "err", err)
				} else {
					slog.Error("release review payment", "payment", pay.ID, "err", err)
				}
				s.touchReviewPayment(ctx, pay.ID)
				continue
			}
			released++
		}
	}
	if err := s.deleteUnpaidReviewRequestsWithCoupon(ctx); err != nil {
		errs = append(errs, fmt.Errorf("delete unpaid review requests with coupon: %w", err))
	}
	if _, err := s.q.DeleteUnpaidReviewRequests(ctx); err != nil {
		errs = append(errs, fmt.Errorf("delete unpaid review requests: %w", err))
	}
	return released, errors.Join(errs...)
}

// errUnpaidRequestKept は、確認の間に削除条件を外れた依頼（支払いが届いた等）を消さずに戻すための印。
var errUnpaidRequestKept = errors.New("unpaid review request kept")

// deleteUnpaidReviewRequestsWithCoupon は、クーポンを確保したまま2時間で消える未払いの依頼を、
// 同じトランザクションでクーポンを戻してから消す（#2148）。依頼が先に消えると request_id が NULL になり、
// 確保時に差し引いた相殺額を戻せず、取消し待ちの特典も判定できなくなるため。
// 1件ごとに分け、1件の失敗で他を止めない。
func (s *Server) deleteUnpaidReviewRequestsWithCoupon(ctx context.Context) error {
	ids, err := s.q.UnpaidReviewRequestsWithReservedCoupon(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		err := s.tx(ctx, func(q *db.Queries) error {
			// 回答処理・tick と同じ順（依頼→クーポン）でロックする。
			if _, err := q.LockReviewRequest(ctx, id); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return nil
				}
				return err
			}
			if err := releaseReviewCouponFor(ctx, q, id); err != nil {
				return err
			}
			deleted, err := q.DeleteUnpaidReviewRequest(ctx, id)
			if err != nil {
				return err
			}
			if !deleted {
				return errUnpaidRequestKept
			}
			return nil
		})
		if err != nil && !errors.Is(err, errUnpaidRequestKept) {
			errs = append(errs, fmt.Errorf("request %s: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

// syncReviewPayment は、支払い画面から戻ったとき（成功・キャンセルとも）に呼ぶ。戻った URL ではなく、
// Stripe の支払い画面の今の状態を読み、完了していれば Webhook と同じ処理（completeReviewCheckout）を通す。
// Webhook を正とする設計は変えない。同じ処理は何度通しても1回分しか効かないので、Webhook が先でも後でもよい（本体 #569）。
func (s *Server) syncReviewPayment(w http.ResponseWriter, r *http.Request) {
	rr, ok := s.requesterReview(w, r)
	if !ok {
		return
	}
	checkout := ""
	if s.stripe.Configured() && rr.Status == "awaiting_payment" {
		pending, err := s.q.ListPendingReviewPayments(r.Context(), &rr.ID)
		if err != nil {
			MapDBError(w, err)
			return
		}
		for _, pay := range pending {
			sess, err := s.stripe.GetCheckoutSession(r.Context(), pay.CheckoutSessionID)
			if err != nil {
				writeCheckoutError(w, fmt.Errorf("%w: %w", errStripe, err))
				return
			}
			if checkout == "" || sess.Status == "complete" {
				checkout = sess.Status
			}
			if sess.ID == pay.CheckoutSessionID && sess.Status == "complete" {
				if err := s.completeReviewCheckout(r.Context(), sess); err != nil {
					// 非JPカードの取り消しなど、理由を利用者に返すものは 422 で返す（本体 #796）。
					if writeTicketRuleError(w, err) {
						return
					}
					MapDBError(w, err)
					return
				}
			}
		}
		if fresh, err := s.q.GetReviewRequest(r.Context(), rr.ID); err == nil {
			rr = fresh
		}
	}
	out := s.reviewRequestJSON(rr)
	if err := s.attachReviewPaymentAndUSD(r.Context(), out, rr.ID); err != nil {
		MapDBError(w, err)
		return
	}
	out["checkout_status"] = checkout
	JSON(w, http.StatusOK, out)
}
