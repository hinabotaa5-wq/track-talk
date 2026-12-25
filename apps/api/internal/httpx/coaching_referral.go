package httpx

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
	"golang.org/x/text/width"
)

func normalizeReferralCode(code string) string {
	return strings.ToUpper(strings.TrimSpace(width.Narrow.String(code)))
}

func usableReferralCode(ctx context.Context, q *db.Queries, buyer uuid.UUID, input string) (*string, error) {
	code := normalizeReferralCode(input)
	if len(code) != 6 {
		return nil, nil
	}
	valid, err := q.GetUsableCoachingReferral(ctx, db.GetUsableCoachingReferralParams{Code: code, Buyer: buyer})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &valid, err
}

// recordCoachingReferral は referral_both.go（#2088 新制度）。

func (s *Server) myCoachingReferral(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	_ = s.activateReferralGrants(r.Context(), p.ID)
	progress, err := s.q.GetCoachingReferralProgress(r.Context(), p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		JSON(w, http.StatusOK, map[string]any{"referral": nil})
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	pending, available, offsetJPY, offsetUSD, err := s.q.ReferralGrantCounts(r.Context(), p.ID)
	if err != nil {
		MapDBError(w, err)
		return
	}
	// 特典の種類（本体 #1031）：coupon＝紹介特典のクーポン。まだ付与していなければ null。
	var kind, expires any
	if progress.CouponExpiresAt != nil {
		kind, expires = "coupon", progress.CouponExpiresAt
	}
	if pending > 0 || available > 0 {
		kind = "coupon"
	}
	JSON(w, http.StatusOK, map[string]any{"referral": map[string]any{
		"code": progress.Code, "active": progress.Active, "friend_count": progress.FriendCount,
		"granted_at": progress.GrantedAt, "expires_at": expires, "reward_kind": kind,
		"discount_percent": progress.CouponDiscountPercent, "amount_yen": progress.CouponAmountYen, "two_coupons": progress.TwoCoupons,
		"pending_count": pending, "available_count": available,
		"offset_yen": offsetJPY, "offset_usd_cents": offsetUSD,
	}})
}

func (s *Server) checkCoachingReferral(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if err := DecodeJSON(r, &req); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "紹介コードを確認してください")
		return
	}
	code := normalizeReferralCode(req.Code)
	if len(code) != 6 {
		JSON(w, http.StatusOK, map[string]any{"valid": false, "already_counted": false,
			"discount_available": false, "reason": "invalid"})
		return
	}
	_, reason, err := s.q.ReferralDiscountEligibility(r.Context(), p.ID, code)
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{
		"valid": reason == "", "already_counted": reason == "already_counted",
		"discount_available": reason == "", "discount_percent": 20, "reason": reason,
	})
}

func (s *Server) adminCoachingReferrals(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	rows, err := s.q.AdminCoachingReferralOverview(r.Context(), normalizeReferralCode(r.URL.Query().Get("code")))
	if err != nil {
		MapDBError(w, err)
		return
	}
	grants, err := s.q.AdminReferralGrants(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"referrals": rows, "grants": grants})
}
