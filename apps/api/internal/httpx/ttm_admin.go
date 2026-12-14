package httpx

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/ttm"
)

// Issue #1754 §5-2: TTM 接続。運営者判断（2026-12-14、推奨案）:
//   - 取得方式: 三菱UFJ銀行公表の仲値を運営者が CSV で手動取込する。
//     自動取得と課金 API は使わない（無料前提）。
//   - 出力形態: 管理 API（JSON）と CSV の両方。
//   - CSV 範囲: 個人情報を含めない（通貨・公表日・仲値・出典のみ）。
// 取込・出力・再記録の操作は admin_actions に記録する（中身は残さない）。

// dbTTMProvider は保存済み TTM を供給する実供給口。未取込・古すぎる
// 場合はエラーを返し、呼び出し側はイベントを記録せず漏れとして残す。
type dbTTMProvider struct{ s *Server }

func (p dbTTMProvider) RateMicros(ctx context.Context, currency string, at time.Time) (int64, time.Time, error) {
	rate, err := ttm.Lookup(ctx, p.s.pool, currency, at)
	if err != nil {
		return 0, time.Time{}, err
	}
	return rate.RateMicros, rate.PublishedOn, nil
}

func ttmRateJSON(rate ttm.Rate) map[string]any {
	return map[string]any{
		"currency":     rate.Currency,
		"published_on": rate.PublishedOn.Format("2006-01-02"),
		"rate":         ttm.FormatRate(rate.RateMicros),
		"rate_micros":  rate.RateMicros,
		"source":       rate.Source,
		"imported_at":  rate.ImportedAt,
	}
}

func (s *Server) adminListTTMRates(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	rates, err := ttm.List(r.Context(), s.pool, 1000)
	if err != nil {
		MapDBError(w, err)
		return
	}
	out := make([]map[string]any, 0, len(rates))
	for _, rate := range rates {
		out = append(out, ttmRateJSON(rate))
	}
	missing, err := ttm.ListMissingEvents(r.Context(), s.pool, 500)
	if err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{
		"rates":          out,
		"missing_events": len(missing),
	})
}

// adminImportTTMRates は CSV 本文（currency,published_on,rate）を取り込む。
func (s *Server) adminImportTTMRates(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		Error(w, http.StatusBadRequest, "bad_request", "CSV を読み取れませんでした")
		return
	}
	rates, err := ttm.ParseCSV(bytes.NewReader(body))
	if err != nil {
		FieldError(w, map[string]string{"csv": err.Error()})
		return
	}
	inserted, duplicates, err := ttm.Import(r.Context(), s.pool, rates, time.Now())
	if errors.Is(err, ttm.ErrConflict) {
		Error(w, http.StatusConflict, "ttm_conflict",
			"既存の公表日値と異なる値が含まれています。上書きせず取込を止めました")
		return
	}
	if err != nil {
		FieldError(w, map[string]string{"csv": err.Error()})
		return
	}
	if err := s.tx(r.Context(), func(q *db.Queries) error {
		return recordAdminActionKey(r.Context(), q, r, admin.ID, "ttm.import",
			"ttm_rates", "all", nil,
			map[string]any{"inserted": inserted, "duplicates": duplicates})
	}); err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{
		"inserted": inserted, "duplicates": duplicates,
	})
}

func (s *Server) adminExportTTMRates(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	rates, err := ttm.List(r.Context(), s.pool, 1000)
	if err != nil {
		MapDBError(w, err)
		return
	}
	if err := s.tx(r.Context(), func(q *db.Queries) error {
		return recordAdminActionKey(r.Context(), q, r, admin.ID, "ttm.export",
			"ttm_rates", "all", nil, map[string]any{"rows": len(rates)})
	}); err != nil {
		MapDBError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="ttm-rates.csv"`)
	w.WriteHeader(http.StatusOK)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"currency", "published_on", "rate", "source"})
	for _, rate := range rates {
		_ = cw.Write([]string{rate.Currency, rate.PublishedOn.Format("2006-01-02"),
			ttm.FormatRate(rate.RateMicros), rate.Source})
	}
	cw.Flush()
}

// adminBackfillTTMEvents は TTM 未取得で記録されなかった payment /
// delivery / expiry イベントを、取込済み TTM で再記録する。冪等で、
// 適用できる TTM がまだ無い分は未記録のまま数えて返す。
func (s *Server) adminBackfillTTMEvents(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	missing, err := ttm.ListMissingEvents(r.Context(), s.pool, 500)
	if err != nil {
		MapDBError(w, err)
		return
	}
	recorded, stillMissing := 0, 0
	for _, m := range missing {
		var done bool
		err := s.tx(r.Context(), func(q *db.Queries) error {
			var err error
			done, err = s.recordOrderRecordEventQ(r.Context(), q, m.OrderID, m.Kind,
				m.UnitIndex, m.OccurredAt, m.Currency, m.AmountMinor, m.StripeObjectID)
			return err
		})
		if err != nil {
			MapDBError(w, err)
			return
		}
		if done {
			recorded++
		} else {
			stillMissing++
		}
	}
	if err := s.tx(r.Context(), func(q *db.Queries) error {
		return recordAdminActionKey(r.Context(), q, r, admin.ID, "ttm.backfill",
			"order_record_events", "all", nil,
			map[string]any{"recorded": recorded, "still_missing": stillMissing,
				"candidates": len(missing)})
	}); err != nil {
		MapDBError(w, err)
		return
	}
	JSON(w, http.StatusOK, map[string]any{
		"recorded": recorded, "still_missing": stillMissing,
	})
}
