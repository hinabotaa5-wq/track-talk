package httpx

import (
	"context"
	"fmt"
	"log/slog"
	"math/big"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/coachmatrix"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/mail"
)

// JPY は円、GBP はペンス。各支払いごとに1セント単位で切り上げる。
func nyPaymentCents(row db.ListNYPaymentsRow) (int64, bool) {
	if row.Amount < 0 {
		return 0, false
	}
	if row.Currency == "USD" {
		return row.Amount, true
	}
	factor := int64(100 * 1000000)
	if row.Currency == "GBP" {
		factor = row.Gbp
	} else if row.Currency != "JPY" {
		return 0, false
	}
	if factor <= 0 || row.Usd <= 0 {
		return 0, false
	}
	n := new(big.Int).Mul(big.NewInt(row.Amount), big.NewInt(factor))
	n.Add(n, big.NewInt(row.Usd-1)).Quo(n, big.NewInt(row.Usd))
	return n.Int64(), n.IsInt64()
}

func nyRecord(ctx context.Context, q *db.Queries, row db.CoachMatrixRecord, name string, now time.Time) (coachmatrix.CoachRecord, error) {
	rec := coachMatrixDomain(row, name)
	if !rec.WorksInNY() {
		return rec, nil
	}
	payments, err := q.ListNYPayments(ctx, db.ListNYPaymentsParams{CoachID: row.CoachID, AsOf: now})
	if err != nil {
		return rec, err
	}
	for _, payment := range payments {
		amount, ok := nyPaymentCents(payment)
		if !ok || rec.NYAutomaticCents+amount < rec.NYAutomaticCents {
			rec.NYAggregateUnverifiable = true
			break
		}
		rec.NYAutomaticCents += amount
	}
	rec.NYEffectiveCents = max(rec.NYAutomaticCents, rec.NYPaymentAggregateCents)
	return rec, nil
}

func nyNoticeKind(rec coachmatrix.CoachRecord) string {
	if !rec.WorksInNY() || rec.NYWrittenContractDone {
		return ""
	}
	if rec.NYAggregateUnverifiable {
		return "unverifiable"
	}
	if rec.NYEffectiveCents > 60000 {
		return "over_600"
	}
	return ""
}

func (s *Server) monitorNY(ctx context.Context) error {
	rows, err := s.q.ListCoachMatrixRecords(ctx)
	if err != nil {
		slog.Warn("NY matrix read failed")
		return nil
	}
	for _, row := range rows {
		if ctx.Err() != nil {
			break
		}
		err = s.tx(ctx, func(q *db.Queries) error {
			now := s.now()
			rec, err := nyRecord(ctx, q, row, "", now)
			if err != nil {
				return err
			}
			kind := nyNoticeKind(rec)
			if kind == "" {
				return q.ClearNYNotice(ctx, row.CoachID)
			}
			return s.sendNYNotice(ctx, q, row.CoachID, kind, rec, now)
		})
		if err != nil {
			slog.Warn("NY monitoring failed", "coach_id", row.CoachID)
		}
	}
	return nil
}

func (s *Server) sendNYNotice(ctx context.Context, q *db.Queries, id uuid.UUID, kind string, rec coachmatrix.CoachRecord, now time.Time) error {
	n, err := q.ClaimNYNotice(ctx, db.ClaimNYNoticeParams{CoachID: id, Kind: kind, NotifiedAt: now, EffectiveCents: rec.NYEffectiveCents})
	if err != nil || n == 0 {
		return err
	}
	profile, err := q.GetCoachProfile(ctx, id)
	if err != nil {
		return err
	}
	values := fmt.Sprintf("有効合算 %d セント、実支払い %d セント、手入力下限 %d セント", rec.NYEffectiveCents, rec.NYAutomaticCents, rec.NYPaymentAggregateCents)
	subject := "NY就労コーチへの120日間の支払いが600ドルを超えました"
	if kind == "unverifiable" {
		subject = "NY就労コーチへの支払いを換算できません"
		values = fmt.Sprintf("有効合算・実支払いは換算不可。手入力下限 %d セント。支払日のTTMを確認してください。", rec.NYPaymentAggregateCents)
	}
	msg := mail.Message{To: operatorNoticeTo, Subject: subject, Text: strings.Join([]string{profile.Name, values, s.operatorAdminLink() + "/coaching/coach-matrix"}, "\n")}
	return s.notifyOperatorNotice(ctx, msg, fmt.Sprintf("ny-%s-%s-%d", id, kind, now.UnixNano()), "coach_id", id.String())
}
