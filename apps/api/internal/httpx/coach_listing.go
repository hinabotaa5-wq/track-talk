package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/baseprice"
	"github.com/hinata/track-talk/apps/api/internal/coachonboarding"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5"
)

// A15 (CM-10): coachonboarding 配線。
//   - 価格申請画面の他通貨プレビュー (POST /v1/coach/me/prices/preview)。
//     換算は coachonboarding.Preview = CM-02 の計算そのもので、申請価格は
//     コーチ本人が決める前提を変えない。保存はしない。
//   - 特集の国別掲載順と容量満杯表示。JP は従来の featured_order 順、
//     US は JST 0:00 スナップショットの日次回転順 (coachonboarding.RotateUSOrder)。
//   - スナップショットは tick がその日の初回に永続化する (冪等)。
//     日次ジョブ定義は deploy/cloud-run/coach-listing-snapshot.sh (実登録はしない)。
// 表示順・容量表示専用で、購入可否は A02 (購入資格) と A18 (coachmatrix) が正本。
// スナップショットに載ることが購入可能を意味しない。

// coachListingRotationEpoch は US 掲載順の日次回転の基準日。
// 開放日そのものではなく、開放前から決定的に回すための固定基準。
var coachListingRotationEpoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.FixedZone("JST", 9*60*60))

func jstSnapshotDate(now time.Time) time.Time {
	local := now.In(time.FixedZone("JST", 9*60*60))
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
}

// listingCoach は候補行を coachonboarding.Coach へ写す。
// Consent / TaxDetermined / PayoutReady は表示資格の判定材料にしない
// (本人確認・税務は A18 の販売ゲートが正本で、ここで充足扱いにしない)。
// 表示上の sellable は「承認済み・受付中・単発価格あり」に限る。
func listingCoach(row db.ListCoachListingCandidatesRow) coachonboarding.Coach {
	limit := 0
	if row.CapacityLimit != nil {
		limit = int(*row.CapacityLimit)
	}
	return coachonboarding.Coach{
		ID:               row.ProfileID.String(),
		ApprovedAt:       row.ReviewedAt,
		Registered:       true,
		StandardPriceSet: row.StandardPriceSet,
		Consent:          true,
		ReceptionOn:      row.OnDuty,
		PayoutReady:      true,
		TaxDetermined:    true,
		PremiumPriceSet:  row.PremiumPriceSet,
		// 報酬率は A13 の保存が正本。未接続の間はプレミアム掲載判定に使わない。
		PremiumRewardRateSet: row.PremiumPriceSet,
		CapacityLimit:        limit,
		ActiveSingles:        int(row.ActiveSingles),
	}
}

type coachListingEntry struct {
	CoachID      uuid.UUID
	Entry        coachonboarding.Entry
	ActiveSingle int
	CapacityLim  *int32
}

// orderCoachListing は国別の掲載順を返す純粋関数。
// JP: featured_order 順のまま (候補行の順序)。US: 資格あるコーチを承認順に
// JST 日次で回転し、資格を失ったコーチは末尾に残す (BuildUSListing の
// 「日中の資格喪失は位置を保ち購入不可」と同じ扱いを表示側でも守る)。
func orderCoachListing(rows []db.ListCoachListingCandidatesRow, country string, on time.Time) []coachListingEntry {
	byID := make(map[string]db.ListCoachListingCandidatesRow, len(rows))
	coaches := make([]coachonboarding.Coach, 0, len(rows))
	for _, row := range rows {
		byID[row.ProfileID.String()] = row
		coaches = append(coaches, listingCoach(row))
	}
	var ordered []coachonboarding.Coach
	if country == "US" {
		ordered = coachonboarding.RotateUSOrder(coaches, coachListingRotationEpoch, on)
		seen := make(map[string]bool, len(ordered))
		for _, c := range ordered {
			seen[c.ID] = true
		}
		for _, c := range coaches {
			if !seen[c.ID] {
				ordered = append(ordered, c)
			}
		}
	} else {
		ordered = coaches
	}
	out := make([]coachListingEntry, 0, len(ordered))
	for _, c := range ordered {
		row := byID[c.ID]
		out = append(out, coachListingEntry{
			CoachID:      row.ProfileID,
			Entry:        coachonboarding.Display(c),
			ActiveSingle: int(row.ActiveSingles),
			CapacityLim:  row.CapacityLimit,
		})
	}
	return out
}

// ensureCoachListingSnapshots は当日 (JST) の JP/US スナップショットを
// 無ければ書く。既にあれば何もしない (tick の再実行で上書きしない)。
func (s *Server) ensureCoachListingSnapshots(ctx context.Context, now time.Time) (int, error) {
	date := jstSnapshotDate(now)
	rows, err := s.q.ListCoachListingCandidates(ctx)
	if err != nil {
		return 0, err
	}
	written := 0
	for _, country := range []string{"JP", "US"} {
		existing, err := s.q.ListCoachListingSnapshot(ctx, db.ListCoachListingSnapshotParams{
			SnapshotDate: date, Country: country,
		})
		if err != nil {
			return written, err
		}
		if len(existing) > 0 {
			continue
		}
		for i, e := range orderCoachListing(rows, country, now) {
			if err := s.q.InsertCoachListingSnapshot(ctx, db.InsertCoachListingSnapshotParams{
				SnapshotDate: date, Country: country, CoachID: e.CoachID,
				Position: int32(i + 1), Sellable: e.Entry.Sellable,
				CapacityFull: e.Entry.CapacityFull, ActiveSingles: int32(e.ActiveSingle),
				CapacityLimit: e.CapacityLim,
			}); err != nil {
				return written, err
			}
			written++
		}
	}
	return written, nil
}

// featuredListing は特集の国別順序と容量満杯を返す。
// US は当日スナップショットの順序を維持し、未掲載の候補だけを日次順で末尾に足す。
// (GET で書かない。永続化は tick の仕事)。
func (s *Server) featuredListing(ctx context.Context, country string) ([]uuid.UUID, map[string]bool, error) {
	rows, err := s.q.ListCoachListingCandidates(ctx)
	if err != nil {
		return nil, nil, err
	}
	public := make(map[uuid.UUID]bool, len(rows))
	for _, row := range rows {
		public[row.ProfileID] = true
	}
	capacityFull := map[string]bool{}
	var ids []uuid.UUID
	if country == "US" {
		snap, err := s.q.ListCoachListingSnapshot(ctx, db.ListCoachListingSnapshotParams{
			SnapshotDate: jstSnapshotDate(time.Now()), Country: "US",
		})
		if err != nil {
			return nil, nil, err
		}
		for _, row := range snap {
			if !public[row.CoachID] {
				continue
			}
			ids = append(ids, row.CoachID)
			delete(public, row.CoachID)
			if row.CapacityFull {
				capacityFull[row.CoachID.String()] = true
			}
		}
	}
	for _, e := range orderCoachListing(rows, country, time.Now()) {
		if !public[e.CoachID] {
			continue
		}
		ids = append(ids, e.CoachID)
		if e.Entry.CapacityFull {
			capacityFull[e.CoachID.String()] = true
		}
	}
	return ids, capacityFull, nil
}

type coachPricePreviewReq struct {
	Plan         string `json:"plan"`
	BaseCurrency string `json:"base_currency"`
	BaseAmount   string `json:"base_amount"`
}

// previewCoachPrice は申請候補価格の他通貨プレビューを返す。保存しない。
func (s *Server) previewCoachPrice(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireApprovedCoach(w, r); !ok {
		return
	}
	var req coachPricePreviewReq
	if err := DecodeJSON(r, &req); err != nil || !validCoachPlan(req.Plan) {
		FieldError(w, map[string]string{"plan": "プランを選び直してください"})
		return
	}
	price, err := baseprice.Parse(req.BaseCurrency, req.BaseAmount)
	if err != nil {
		FieldError(w, map[string]string{"base_amount": "基準通貨と最低価格を確認してください"})
		return
	}
	rates, err := s.q.BasePricingRates(r.Context())
	if err != nil {
		MapDBError(w, err)
		return
	}
	quotes, err := coachonboarding.Preview(coachonboarding.Plan(req.Plan), price, rates, false)
	if err != nil {
		FieldError(w, map[string]string{"base_amount": "基準通貨と最低価格を確認してください"})
		return
	}
	JSON(w, http.StatusOK, map[string]any{"base_price": price, "quotes": quotes})
}

// setCoachCapacityLimit は運営が単発の同時対応上限を設定する。
// null は未設定 (満杯にならない)。操作は admin_actions に記録する。
func (s *Server) setCoachCapacityLimit(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := parseUUIDParam(w, r, "id")
	if !ok {
		return
	}
	var raw map[string]json.RawMessage
	if err := DecodeJSON(r, &raw); err != nil {
		Error(w, http.StatusBadRequest, "validation_error", "JSONが不正です")
		return
	}
	var limit *int32
	if v, present := raw["capacity_limit"]; present && string(v) != "null" {
		var parsed int32
		if json.Unmarshal(v, &parsed) != nil || parsed <= 0 || parsed > 1000 {
			FieldError(w, map[string]string{"capacity_limit": "同時対応上限は1以上の整数か未設定で指定してください"})
			return
		}
		limit = &parsed
	}
	c, err := s.withAdminCoachTx(r, admin.ID, "coach.capacity_limit", id, func(q *db.Queries) (db.CoachProfile, error) {
		return q.SetCoachCapacityLimit(r.Context(), db.SetCoachCapacityLimitParams{
			CapacityLimit: limit, ProfileID: id,
		})
	})
	if errors.Is(err, pgx.ErrNoRows) {
		Error(w, http.StatusNotFound, "not_found", "コーチが見つかりません")
		return
	}
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{"application": s.coachProfileJSON(c)})
}
