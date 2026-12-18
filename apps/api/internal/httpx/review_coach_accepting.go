package httpx

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/db"
)

// errReviewCoachNotAccepting は、指名したコーチが今は有料の申込みを受け付けていないこと（本体 #2000）。
// 支払い画面は作らず、409 で別のコーチを選ぶよう伝える。
var errReviewCoachNotAccepting = errors.New("nominated coach is not accepting paid requests")

// requireReviewCoachAccepting は、指名コーチ（あれば）が承認済み・受付中・（国内コーチは）報酬口座が有効かを確かめる。
// 指名の無い依頼（おまかせ）は割り当て時に受付中のコーチから選ぶので、ここでは確かめない。
func requireReviewCoachAccepting(ctx context.Context, q *db.Queries, coach *uuid.UUID) error {
	if coach == nil {
		return nil
	}
	ok, err := q.ReviewCoachAcceptingPayments(ctx, *coach)
	if err != nil {
		return err
	}
	if !ok {
		return errReviewCoachNotAccepting
	}
	return nil
}
