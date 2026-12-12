package httpx

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/baseprice"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/push"
	"github.com/jackc/pgx/v5"
)

// コーチの価格申請制（本体 #1052、運営者決定 2026-11-25／2026-11-26）。
// コーチはプラン（スタンダード／プレミアム）ごとに価格を申請し、運営が承認または却下する。
// 当初は却下しない方針だったが、運営者決定（2026-12-10、本体 #1551）で承認待ちの申請だけを却下できるようにした。
// 却下は pending → rejected のみで、有効価格・受付状態・切り替え待ちの承認済み申請には影響しない。却下のあとはすぐに申請し直せる。
// 承認しても即時には切り替えない。承認の時点でそのコーチが対応中だった依頼がすべて終わってから有効になる
// （ApplyDueCoachPrices）。切り替えまでの新規申込みは旧価格で受け付け、進行中の依頼は作成時の base_price_yen のまま完走する。
// CM-02: 申請額は基準通貨・基準額を正とし、price_yen は既存経路との互換用スナップショット。

const (
	coachPlanStandard = "standard"
	coachPlanPremium  = "premium"
	// 申請できる下限（円）。上限は設けない。
	coachPriceMinYen int32 = 500
	// 入力の桁あふれを防ぐだけの技術的な上限（int32 に収まる範囲）。運営の方針としての上限ではない。
	coachPriceInputMaxYen int64 = 2_000_000_000
	// 却下理由の上限（ルーン数、本体 #1551）。
	coachPriceRejectionReasonMax = 500
	// 却下の push 本文に載せる理由の上限（ルーン数）。全文は価格画面で読める。
	coachPriceRejectionPushReasonMax = 100
)

func validCoachPlan(plan string) bool { return plan == coachPlanStandard || plan == coachPlanPremium }

// CM-02: 未設定の単発には販売用の代替価格を作らない（StandardSet=false）。
var errCoachPriceUnconfirmed = errors.New("coach price is unconfirmed")

type coachPriceSet struct {
	Standard    int32
	StandardSet bool
	Premium     *int32
	Base        map[string]baseprice.Price
	Quotes      map[string]map[string]baseprice.Quote
}

// coachPriceError は、申請金額の入力チェック。下限500円のみ（上限なし）。
func coachPriceError(v *int64) string {
	if v == nil {
		return "金額を入力してください"
	}
	if *v < int64(coachPriceMinYen) {
		return "価格は500円以上で入力してください"
	}
	if *v > coachPriceInputMaxYen {
		return "金額が大きすぎます"
	}
	return ""
}

// applyDueCoachPrices は、切り替えの条件を満たした承認済みの申請を有効にし、コーチに知らせる。
// coachIDs が空なら全コーチ（tick）。同じ申請は1回しか切り替わらないので、知らせも1回だけ届く。
func (s *Server) applyDueCoachPrices(ctx context.Context, coachIDs ...uuid.UUID) (int, error) {
	if coachIDs == nil {
		coachIDs = []uuid.UUID{}
	}
	rows, err := s.q.ApplyDueCoachPrices(ctx, coachIDs)
	if err != nil {
		return 0, err
	}
	for _, row := range rows {
		s.notifyCoachPriceApplied(ctx, row.CoachID)
	}
	return len(rows), nil
}

// effectiveCoachPrices は、コーチたちのいま有効な価格を返す。読む前に、切り替えの条件を満たした申請を有効にする。
// 切り替えに失敗しても、いまの有効価格で答える（表示や申込みを止めない。tick が拾い直す）。
func (s *Server) effectiveCoachPrices(ctx context.Context, q *db.Queries, coachIDs []uuid.UUID) (map[uuid.UUID]coachPriceSet, error) {
	out := make(map[uuid.UUID]coachPriceSet, len(coachIDs))
	if len(coachIDs) == 0 {
		return out, nil
	}
	if q == s.q {
		if _, err := s.applyDueCoachPrices(ctx, coachIDs...); err != nil {
			slog.Warn("apply due coach prices", "err", err)
		}
	}

	for _, id := range coachIDs {
		out[id] = coachPriceSet{Base: map[string]baseprice.Price{}, Quotes: map[string]map[string]baseprice.Quote{}}
	}
	rows, err := q.ListCoachBasePrices(ctx, coachIDs)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		set := out[row.CoachID]
		set.Base[row.Plan] = row.Price
		set.Quotes[row.Plan] = map[string]baseprice.Quote{}
		for _, country := range []string{"JP", "US"} {
			quote, err := baseprice.Calculate(row.Plan, &row.Price, country, row.Rates, row.ElliotException)
			if err != nil {
				return nil, err
			}
			if row.Price.Currency != quote.Currency {
				quote.RateMonth, quote.RateEffectiveAt = row.RateMonth, row.RateEffectiveAt
			}
			set.Quotes[row.Plan][country] = quote
			if country == "JP" {
				price := int32(quote.Amount)
				if row.Plan == coachPlanStandard {
					set.Standard, set.StandardSet = price, true
				} else {
					set.Premium = &price
				}
			}
		}
		out[row.CoachID] = set
	}
	for _, id := range coachIDs {
		set := out[id]
		for _, plan := range []string{coachPlanStandard, coachPlanPremium} {
			if set.Quotes[plan] == nil {
				set.Quotes[plan] = map[string]baseprice.Quote{
					"JP": {Currency: "JPY", Reason: "price_unconfirmed"}, "US": {Currency: "USD", Reason: "price_unconfirmed"},
				}
			}
		}
		out[id] = set
	}

	return out, nil
}

// coachStandardPriceYen は新規注文のJPY価格。指名コーチの価格未確定は販売不可。
func (s *Server) coachStandardPriceYen(ctx context.Context, q *db.Queries, coachID *uuid.UUID) (int32, error) {
	if coachID == nil {
		return reviewPriceYen, nil
	}
	prices, err := s.effectiveCoachPrices(ctx, q, []uuid.UUID{*coachID})
	if err != nil {
		return 0, err
	}
	if !prices[*coachID].StandardSet {
		return 0, errCoachPriceUnconfirmed
	}
	return prices[*coachID].Standard, nil
}

// coachPremiumPriceYen は、コーチのプレミアムの有効価格。未設定（まだ承認・切り替えされていない）なら nil。
// プレミアムの申込み（本体 #1053）はこの値を使う。
func (s *Server) coachPremiumPriceYen(ctx context.Context, q *db.Queries, coachID uuid.UUID) (*int32, error) {
	prices, err := s.effectiveCoachPrices(ctx, q, []uuid.UUID{coachID})
	if err != nil {
		return nil, err
	}
	return prices[coachID].Premium, nil
}

func coachPriceApplicationJSON(a db.CoachPriceApplication) map[string]any {
	return map[string]any{
		"id": a.ID, "plan": a.Plan, "price_yen": a.PriceYen, "source": a.Source, "status": a.Status,
		"created_at": a.CreatedAt, "updated_at": a.UpdatedAt, "approved_at": a.ApprovedAt, "applied_at": a.AppliedAt,
		// 却下（本体 #1551）。却下した運営の ID（rejected_by）はコーチに見せない。
		"rejected_at": a.RejectedAt, "rejection_reason": a.RejectionReason,
	}
}

// requireApprovedCoach は、承認されたコーチ本人だけを通す。
func (s *Server) requireApprovedCoach(w http.ResponseWriter, r *http.Request) (db.Profile, bool) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return db.Profile{}, false
	}
	c, err := s.q.GetCoachProfile(r.Context(), p.ID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && c.Status != "approved") {
		Error(w, http.StatusForbidden, "forbidden", "承認されたコーチだけが価格を申請できます")
		return db.Profile{}, false
	}
	if err != nil {
		MapDBError(w, err)
		return db.Profile{}, false
	}
	return p, true
}

// myCoachPrices は、コーチ本人の価格（プランごとの有効価格と、承認待ち・切り替え待ちの申請、最新の却下）。
func (s *Server) myCoachPrices(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireApprovedCoach(w, r)
	if !ok {
		return
	}
	w, read := s.coachingReadOnSuccess(w, r, p.ID, "coach", nil, "/coach/price")
	defer read()
	s.writeMyCoachPrices(w, r, p.ID)
}

func (s *Server) writeMyCoachPrices(w http.ResponseWriter, r *http.Request, coachID uuid.UUID) {
	prices, err := s.effectiveCoachPrices(r.Context(), s.q, []uuid.UUID{coachID})
	if err != nil {
		MapDBError(w, err)
		return
	}
	apps, err := s.q.ListCoachPriceApplicationsFor(r.Context(), coachID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	rejected, err := s.q.ListLatestRejectedCoachPrices(r.Context(), coachID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	set := prices[coachID]
	plans := make([]map[string]any, 0, 2)
	for _, plan := range []string{coachPlanStandard, coachPlanPremium} {
		// rejected は、そのプランの最新の却下（本体 #1551）。承認待ちがあっても返し、出し分けは画面側で行う。
		entry := map[string]any{"plan": plan, "pending": nil, "approved": nil, "rejected": nil, "base_price": nil, "quotes": set.Quotes[plan]}
		if bp, ok := set.Base[plan]; ok {
			entry["base_price"] = bp
		}
		if plan == coachPlanStandard {
			if set.StandardSet {
				entry["price_yen"] = set.Standard
			} else {
				entry["price_yen"] = nil
			}
			// CM-02では未確定価格を販売用の共通価格に置き換えない。
			entry["is_default"] = false
		} else {
			entry["price_yen"] = set.Premium
			entry["is_default"] = false
		}
		for _, a := range apps {
			if a.Plan != plan {
				continue
			}
			switch a.Status {
			case "pending":
				entry["pending"] = s.basePriceApplicationJSON(r.Context(), a)
			case "approved":
				entry["approved"] = s.basePriceApplicationJSON(r.Context(), a)
			}
		}
		for _, a := range rejected {
			if a.Plan == plan {
				entry["rejected"] = s.basePriceApplicationJSON(r.Context(), a)
			}
		}
		plans = append(plans, entry)
	}
	JSON(w, http.StatusOK, map[string]any{"plans": plans, "min_price_yen": coachPriceMinYen, "default_price_yen": reviewPriceYen})
}

type coachPriceReq struct {
	PriceYen     *int64 `json:"price_yen"`
	BaseCurrency string `json:"base_currency"`
	BaseAmount   string `json:"base_amount"`
}

// applyCoachPrice は、プランの価格を申請する。承認待ちがあれば金額を書き換える（上書き申請）。
// 承認されたあとの申請はコーチからは変えられない（新しい申請を出すことはできる。頻度の制限はない）。
func (s *Server) applyCoachPrice(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireApprovedCoach(w, r)
	if !ok {
		return
	}
	plan := chi.URLParam(r, "plan")
	if !validCoachPlan(plan) {
		Error(w, http.StatusNotFound, "not_found", "プランが見つかりません")
		return
	}
	var req coachPriceReq
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}

	var price baseprice.Price
	var err error
	if req.BaseCurrency != "" || req.BaseAmount != "" {
		if req.PriceYen != nil {
			FieldError(w, map[string]string{"base_amount": "価格の指定が重複しています"})
			return
		}
		price, err = baseprice.Parse(req.BaseCurrency, req.BaseAmount)
	} else if req.PriceYen != nil {
		price = baseprice.Price{Currency: "JPY", Amount: *req.PriceYen}
	} else {
		err = baseprice.ErrPrice
	}
	if err != nil || baseprice.Validate(plan, price) != nil {
		FieldError(w, map[string]string{"base_amount": "基準通貨と最低価格を確認してください", "price_yen": "基準通貨と最低価格を確認してください"})
		return
	}
	err = s.tx(r.Context(), func(q *db.Queries) error {
		if err := q.LockCoachPrices(r.Context(), p.ID); err != nil {
			return err
		}
		rates, err := q.BasePricingRates(r.Context())
		if err != nil {
			return err
		}
		quote, err := baseprice.Calculate(plan, &price, "JP", rates, false)
		if err != nil {
			return err
		}
		a, err := q.UpsertPendingCoachPrice(r.Context(), db.UpsertPendingCoachPriceParams{ID: uuid.New(), CoachID: p.ID, Plan: plan, PriceYen: int32(quote.Amount), Source: "price"})
		if err != nil {
			return err
		}
		return q.SetCoachBasePriceApplication(r.Context(), a.ID, price)
	})
	if errors.Is(err, baseprice.ErrPrice) {
		FieldError(w, map[string]string{"base_amount": "金額が大きすぎます", "price_yen": "金額が大きすぎます"})
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}

	s.writeMyCoachPrices(w, r, p.ID)
}

// withdrawCoachPrice は、承認待ちの申請を取り下げる。承認済みのものは取り下げられない。
func (s *Server) withdrawCoachPrice(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireApprovedCoach(w, r)
	if !ok {
		return
	}
	plan := chi.URLParam(r, "plan")
	if !validCoachPlan(plan) {
		Error(w, http.StatusNotFound, "not_found", "プランが見つかりません")
		return
	}
	_, err := s.q.WithdrawPendingCoachPrice(r.Context(), db.WithdrawPendingCoachPriceParams{CoachID: p.ID, Plan: plan})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusConflict, "conflict", "取り下げられる申請がありません（承認済みの申請は取り下げられません）")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	s.writeMyCoachPrices(w, r, p.ID)
}

// recordCoachApplicationPrices は、コーチ応募フォームの希望価格を承認待ちの申請として残す。
// 未入力のプランは何もしない（応募そのものは希望価格なしでもできる）。
func recordCoachApplicationPrices(ctx context.Context, q *db.Queries, coachID uuid.UUID, wanted map[string]*int64, basePrices ...map[string]baseprice.Price) error {
	for _, plan := range []string{coachPlanStandard, coachPlanPremium} {
		v := wanted[plan]
		if v == nil {
			continue
		}
		a, err := q.UpsertPendingCoachPrice(ctx, db.UpsertPendingCoachPriceParams{
			ID: uuid.New(), CoachID: coachID, Plan: plan, PriceYen: int32(*v), Source: "coach_apply",
		})
		if err != nil {
			return err
		}
		if len(basePrices) > 0 {
			if bp, ok := basePrices[0][plan]; ok {
				if err := q.SetCoachBasePriceApplication(ctx, a.ID, bp); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// adminCoachPrices は、運営の価格申請の一覧（承認待ちを先に。却下したものも含む）。
func (s *Server) adminCoachPrices(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	// 切り替え待ちのうち条件を満たしたものを先に有効にしてから並べる。
	if _, err := s.applyDueCoachPrices(r.Context()); err != nil {
		slog.Warn("apply due coach prices", "err", err)
	}
	rows, err := s.q.ListAdminCoachPriceApplications(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	ids := make([]uuid.UUID, 0, len(rows))
	seen := map[uuid.UUID]bool{}
	for _, row := range rows {
		if !seen[row.CoachID] {
			seen[row.CoachID] = true
			ids = append(ids, row.CoachID)
		}
	}
	current, err := s.effectiveCoachPrices(r.Context(), s.q, ids)
	if err != nil {
		MapDBError(w, err)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		set := current[row.CoachID]
		var currentPrice any
		if set.StandardSet {
			currentPrice = set.Standard
		}
		if row.Plan == coachPlanPremium {
			currentPrice = set.Premium
		}
		bp, err := s.q.CoachBasePriceApplication(r.Context(), row.ID)
		if err != nil {
			MapDBError(w, err)
			return
		}
		out = append(out, map[string]any{
			"base_price": bp,
			"id":         row.ID, "coach_id": row.CoachID, "coach_name": row.CoachName, "coach_status": row.CoachStatus,
			"coach_country_code": row.CoachCountryCode, "plan": row.Plan, "price_yen": row.PriceYen,
			"current_price_yen": currentPrice, "source": row.Source, "status": row.Status,
			"created_at": row.CreatedAt, "updated_at": row.UpdatedAt,
			"approved_at": row.ApprovedAt, "approved_by_id": row.ApprovedBy, "applied_at": row.AppliedAt,
			"rejected_at": row.RejectedAt, "rejected_by_id": row.RejectedBy, "rejection_reason": row.RejectionReason,
		})
	}
	JSON(w, http.StatusOK, map[string]any{"applications": out})
}

// adminApproveCoachPrice は、申請を承認する（承認した人・日時を残す）。即時には切り替えず、
// 承認の時点で対応中の依頼がなければ、このあとすぐに有効になる。
func (s *Server) adminApproveCoachPrice(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()
	var approved db.CoachPriceApplication
	err := s.tx(ctx, func(q *db.Queries) error {
		a, err := q.GetCoachPriceApplication(ctx, id)
		if err != nil {
			return err
		}
		if err := q.LockCoachPrices(ctx, a.CoachID); err != nil {
			return err
		}
		// 切り替え前の古い承認は、新しい承認で置き換える。
		if a.Status == "pending" {
			if err := q.SupersedeApprovedCoachPrice(ctx, db.SupersedeApprovedCoachPriceParams{CoachID: a.CoachID, Plan: a.Plan}); err != nil {
				return err
			}
		}
		approved, err = q.ApproveCoachPrice(ctx, db.ApproveCoachPriceParams{ID: id, ApprovedBy: &admin.ID})
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		if _, getErr := s.q.GetCoachPriceApplication(ctx, id); errors.Is(getErr, pgx.ErrNoRows) {
			Error(w, http.StatusNotFound, "not_found", "申請が見つかりません")
			return
		}
		Error(w, http.StatusConflict, "conflict", "この申請は承認待ちではありません（取り下げ済みか、承認済みか、却下済みです）")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	s.notifyCoachPriceApproved(ctx, approved.CoachID)
	if _, err := s.applyDueCoachPrices(ctx, approved.CoachID); err != nil {
		slog.Warn("apply due coach prices", "err", err)
	}
	if latest, err := s.q.GetCoachPriceApplication(ctx, approved.ID); err == nil {
		approved = latest
	}
	JSON(w, http.StatusOK, map[string]any{"application": s.basePriceApplicationJSON(ctx, approved)})
}

type coachPriceRejectReq struct {
	Reason *string `json:"reason"`
}

// coachPriceAuditState は、価格申請の履歴（admin_actions）に残す状態。理由の文面は複製しない。
func coachPriceAuditState(a db.CoachPriceApplication) map[string]any {
	return map[string]any{"status": a.Status, "plan": a.Plan, "price_yen": a.PriceYen}
}

// adminRejectCoachPrice は、承認待ちの申請を却下する（本体 #1551）。理由は必須（本体 #1650。空・空白のみは 400）。
// 承認と同じく、コーチ単位のロックを取ってから pending の行だけを rejected にする。
// 有効価格・受付状態・切り替え待ちの承認済み申請には触れない。
func (s *Server) adminRejectCoachPrice(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var req coachPriceRejectReq
	if err := DecodeJSON(r, &req); err != nil && !errors.Is(err, io.EOF) {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	var reason *string
	if req.Reason != nil {
		if v := strings.TrimSpace(*req.Reason); v != "" {
			reason = &v
		}
	}
	if reason == nil {
		Error(w, http.StatusBadRequest, "validation_error", "却下理由を入力してください")
		return
	}
	if reason != nil && utf8.RuneCountInString(*reason) > coachPriceRejectionReasonMax {
		Error(w, http.StatusBadRequest, "validation_error", "却下理由は500文字以内で入力してください")
		return
	}
	ctx := r.Context()
	var rejected db.CoachPriceApplication
	err := s.tx(ctx, func(q *db.Queries) error {
		a, err := q.GetCoachPriceApplication(ctx, id)
		if err != nil {
			return err
		}
		if err := q.LockCoachPrices(ctx, a.CoachID); err != nil {
			return err
		}
		rejected, err = q.RejectCoachPrice(ctx, db.RejectCoachPriceParams{ID: id, RejectedBy: &admin.ID, RejectionReason: reason})
		if err != nil {
			return err
		}
		return recordAdminAction(ctx, q, r, admin.ID, "coach_price.reject", "coach_price_application", id,
			coachPriceAuditState(a), coachPriceAuditState(rejected))
	})
	if errors.Is(err, pgx.ErrNoRows) {
		if _, getErr := s.q.GetCoachPriceApplication(ctx, id); errors.Is(getErr, pgx.ErrNoRows) {
			Error(w, http.StatusNotFound, "not_found", "申請が見つかりません")
			return
		}
		Error(w, http.StatusConflict, "conflict", "この申請は承認待ちではありません（取り下げ済みか、承認済みか、却下済みです）")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	// まだ承認されていないコーチ（応募フォームの希望価格など）は価格画面を開けないので、知らせない。
	if c, err := s.q.GetCoachProfile(ctx, rejected.CoachID); err == nil && c.Status == "approved" {
		s.notifyCoachPriceRejected(ctx, rejected.CoachID, rejected.RejectionReason)
	} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		slog.Warn("coach price reject notify", "err", err)
	}
	JSON(w, http.StatusOK, map[string]any{"application": coachPriceApplicationJSON(rejected)})
}

// coachPriceRejectedBody は、却下の push 本文。理由が長ければ切り詰める（全文は価格画面で読める）。
func coachPriceRejectedBody(reason *string) string {
	const retry = "新しい価格で申請し直すことができます"
	if reason == nil || *reason == "" {
		return retry
	}
	// 理由が「。」で終わっていても、本文で「。」を重ねない。
	text := strings.TrimRight(*reason, "。")
	if text == "" {
		return retry
	}
	if utf8.RuneCountInString(text) > coachPriceRejectionPushReasonMax {
		text = string([]rune(text)[:coachPriceRejectionPushReasonMax]) + "…"
	}
	return "理由：" + text + "。" + retry
}

func (s *Server) notifyCoachPriceRejected(ctx context.Context, coachID uuid.UUID, reason *string) {
	s.notify(ctx, coachID, notifyCoaching, push.Message{
		Title: "価格の申請が却下されました",
		Body:  coachPriceRejectedBody(reason),
		URL:   "/coach/price",
		Tag:   "coach-price",
	}, 24*time.Hour)
}

func (s *Server) notifyCoachPriceApproved(ctx context.Context, coachID uuid.UUID) {
	s.notify(ctx, coachID, notifyCoaching, push.Message{
		Title: "価格の申請が承認されました",
		Body:  "対応中の依頼がすべて終わると、新しい価格に切り替わります",
		URL:   "/coach/price",
		Tag:   "coach-price",
	}, 24*time.Hour)
}

func (s *Server) notifyCoachPriceApplied(ctx context.Context, coachID uuid.UUID) {
	s.notify(ctx, coachID, notifyCoaching, push.Message{
		Title: "新しい価格に切り替わりました",
		Body:  "これからの申込みは新しい価格で受け付けます",
		URL:   "/coach/price",
		Tag:   "coach-price",
	}, 24*time.Hour)
}

// parseCoachApplicationPrice は、応募フォームの希望価格（任意）を確かめる。空欄（null）は未入力。
func parseCoachApplicationPrice(fields map[string]string, key string, v *int64) *int64 {
	if v == nil {
		return nil
	}
	if e := coachPriceError(v); e != "" {
		fields[key] = strings.Replace(e, "価格は", "希望価格は", 1)
		return nil
	}
	return v
}

func (s *Server) basePriceApplicationJSON(ctx context.Context, a db.CoachPriceApplication) map[string]any {
	out := coachPriceApplicationJSON(a)
	if p, err := s.q.CoachBasePriceApplication(ctx, a.ID); err == nil {
		out["base_price"] = p
	}
	return out
}
