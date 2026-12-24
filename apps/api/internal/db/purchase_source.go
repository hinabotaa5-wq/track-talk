package db

import (
	"context"

	"github.com/google/uuid"
)

func (q *Queries) RecordReviewSource(ctx context.Context, request uuid.UUID, source string) error {
	if source == "" {
		return nil
	}
	_, err := q.db.Exec(ctx, "INSERT INTO purchase_sources(request_id,source) VALUES ($1,$2)", request, source)
	return err
}

func (q *Queries) RecordPaymentSource(ctx context.Context, request, payment uuid.UUID) error {
	_, err := q.db.Exec(ctx, `INSERT INTO purchase_sources(payment_id,source)
 SELECT $2,source FROM purchase_sources WHERE request_id=$1`, request, payment)
	return err
}

func (q *Queries) RecordUSDCheckoutSource(ctx context.Context, order, source string) error {
	if source == "" {
		return nil
	}
	_, err := q.db.Exec(ctx, "INSERT INTO purchase_sources(checkout_order_id,source) VALUES ($1,$2)", order, source)
	return err
}

func (q *Queries) RecordUSDOrderSource(ctx context.Context, order string) error {
	_, err := q.db.Exec(ctx, `INSERT INTO purchase_sources(order_id,source)
 SELECT checkout_order_id,source FROM purchase_sources WHERE checkout_order_id=$1`, order)
	return err
}
