package db

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// WithWorkOrderSnapshot isolates optional fee reads from the assignment transaction.
// Even a failed SQL statement must leave the outer transaction usable.
func (q *Queries) WithWorkOrderSnapshot(ctx context.Context, read func(*Queries)) error {
	tx, ok := q.db.(pgx.Tx)
	if !ok {
		read(q)
		return nil
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		return err
	}
	read(q.WithTx(sp))
	return sp.Rollback(ctx)
}

// Keep the original review kind and link while bypassing bell preferences.
func (q *Queries) InsertResubmissionNotice(ctx context.Context, coach, review uuid.UUID, title, body, url string) error {
	_, err := q.db.Exec(ctx, `INSERT INTO notifications (id,recipient_id,kind,review_request_id,title,body,url,coaching_role)
 VALUES ($1,$2,'review_resubmitted_after_accept',$3,$4,$5,$6,'coach')`, uuid.New(), coach, review, title, body, url)
	return err
}
