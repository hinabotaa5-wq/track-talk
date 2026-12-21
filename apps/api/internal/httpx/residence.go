package httpx

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/consentlog"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// 居住国・州収集と年齢ゲート（US-01 #1695）。
// 対象は日本と米国50州＋ワシントンDC。準州・対象外は登録・購入を止める。
// 米国購入スイッチ（US_PURCHASE_ENABLED）は既定OFFで、進行中注文の
// 履行・返金は止めない。生年月日の実値は保持しない。

// purchaseDecision は申告居住地と成年判定記録から新規購入資格を判定する。
// existingOrder が true の進行中注文の履行は、スイッチOFFでも止めない。
func (s *Server) purchaseDecision(ctx context.Context, userID uuid.UUID, existingOrder bool) (consentlog.PurchaseDecision, error) {
	return s.purchaseDecisionQ(ctx, s.q, userID, existingOrder)
}

// purchaseDecisionQ は、購入入口が既に持つトランザクションの接続で判定する形。
func (s *Server) purchaseDecisionQ(ctx context.Context, q *db.Queries, userID uuid.UUID, existingOrder bool) (consentlog.PurchaseDecision, error) {
	gate := consentlog.PurchaseGate{
		USPurchaseEnabled: s.cfg.USPurchaseEnabled,
		ExistingOrder:     existingOrder,
	}
	row, err := q.GetProfileResidence(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return consentlog.DecidePurchase(gate), nil
	}
	if err != nil {
		return consentlog.PurchaseDecision{}, err
	}
	gate.Residence = consentlog.Residence{Country: row.Country}
	if row.State != nil {
		gate.Residence.State = *row.State
	}
	gate.ReassessmentPending = row.ReassessmentPending
	if row.Country == "US" {
		count, err := q.LatestAdultAgeAssessment(ctx, db.LatestAdultAgeAssessmentParams{
			UserID: userID, Country: row.Country, State: row.State,
		})
		if err != nil {
			return consentlog.PurchaseDecision{}, err
		}
		gate.AdultAssessed = count > 0
		state := ""
		if row.State != nil {
			state = *row.State
		}
		under, err := usBirthDataUnderage(ctx, q, userID, state, time.Now())
		if err != nil {
			return consentlog.PurchaseDecision{}, err
		}
		gate.BirthDataUnderage = under
	}
	return consentlog.DecidePurchase(gate), nil
}

// myResidence は申告居住地と新規購入資格を返す。未申告は country 空。
func (s *Server) myResidence(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	out := map[string]any{
		"country":              "",
		"state":                "",
		"reassessment_pending": false,
		"us_purchase_enabled":  s.cfg.USPurchaseEnabled,
	}
	row, err := s.q.GetProfileResidence(r.Context(), p.ID)
	if err == nil {
		out["country"] = row.Country
		if row.State != nil {
			out["state"] = *row.State
		}
		out["reassessment_pending"] = row.ReassessmentPending
	} else if !errors.Is(err, pgx.ErrNoRows) {
		MapDBError(w, err)
		return
	}
	decision, err := s.purchaseDecision(r.Context(), p.ID, false)
	if err != nil {
		MapDBError(w, err)
		return
	}
	out["purchase_allowed"] = decision.Allowed
	out["purchase_reason"] = decision.Reason
	// 州別の停止理由はスイッチOFFでも参照できる。主理由は購入入口の
	// 判定順に合わせ、居住地・成年判定・スイッチの理由を優先する。
	if out["country"] == "US" {
		if _, err := purchaseState(r.Context(), s.q, out["state"].(string)); err != nil {
			block, ok := err.(*stateSaleBlock)
			if !ok {
				MapDBError(w, err)
				return
			}
			out["purchase_state_block_reasons"] = block.Reasons
			if decision.Allowed {
				out["purchase_allowed"] = false
				out["purchase_reason"] = block.Code
			}
		}
	}
	JSON(w, http.StatusOK, out)
}

type residenceChangeStartRequest struct {
	Country string `json:"country"`
	State   string `json:"state"`
}

// residenceChangeStart は居住国・州の変更開始を記録し、再判定完了まで
// 購入資格を停止する。変更先が準州・対象外なら開始自体を受け付けない。
func (s *Server) residenceChangeStart(w http.ResponseWriter, r *http.Request) {
	p, ok := s.requireProfile(w, r)
	if !ok {
		return
	}
	var in residenceChangeStartRequest
	if DecodeJSON(r, &in) != nil {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "入力内容を確認してください")
		return
	}
	if _, ok := consentlog.NormalizeResidence(in.Country, in.State); !ok {
		Error(w, http.StatusUnprocessableEntity, "residence_not_supported", "ご利用いただけません")
		return
	}
	if _, err := s.q.MarkResidenceReassessmentPending(r.Context(), p.ID); err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"reassessment_pending": true})
}
