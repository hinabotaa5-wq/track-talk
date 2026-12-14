package httpx

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

// US配線 A24: 同意ログ識別子ハッシュ削除の定期実行組み込み。
// 期限到来分（24時間経過）だけ消え、未到来分と判定記録自体は残る。
// 再実行は冪等で、税務証拠・取引記録（7年保持）は削除・改変されない。
func TestPurgeExpiredAgeIdentifierHashes(t *testing.T) {
	s := commerceTestServer(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	marker := "a24-" + uuid.NewString()

	insert := func(hash string, assessedAt time.Time) {
		t.Helper()
		if _, err := s.pool.Exec(ctx, `INSERT INTO age_assessments
			(declared_country, declared_state, threshold_age, result, method, terms_version, identifier_hash, assessed_at)
			VALUES ('US','CA',18,'underage','self_declared_dob',$3,$1,$2)`, hash, assessedAt, marker); err != nil {
			t.Fatal(err)
		}
	}
	expired := marker + "-expired"
	boundary := marker + "-boundary"
	fresh := marker + "-fresh"
	insert(expired, now.Add(-25*time.Hour))
	insert(boundary, now.Add(-24*time.Hour)) // ちょうど24時間で期限到来
	insert(fresh, now.Add(-23*time.Hour-time.Minute))

	// 税務証拠・取引記録の代表として order_records + イベントを置く。
	orderID := marker + "-order"
	if _, err := s.pool.Exec(ctx, `INSERT INTO order_records
		(order_id, user_id, coach_id, product, contracted_at, declared_country, declared_state,
		 currency, price_minor, charged_minor, payment_id, retain_until)
		VALUES ($1,$2,$3,'standard',$4,'US','CA','USD',5000,5000,$5,'2033-12-13')`,
		orderID, uuid.New(), uuid.New(), now.Add(-time.Hour), marker+"-payment"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO order_record_events
		(order_id, kind, occurred_at, currency, amount_minor, ttm_rate_micros, rate_source, jpy_amount, stripe_object_id)
		VALUES ($1,'payment',$2,'USD',5000,150000000,'ttm',7500,$3)`,
		orderID, now.Add(-time.Hour), marker+"-stripe"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// 保持ガード（#1754）の明示迂回でテスト行だけを後始末する。
		if tx, err := s.pool.Begin(context.Background()); err == nil {
			_, _ = tx.Exec(context.Background(),
				`SELECT set_config('tracktalk.retention_delete', 'on', true)`)
			_, _ = tx.Exec(context.Background(),
				`DELETE FROM order_records WHERE order_id=$1`, orderID)
			_ = tx.Commit(context.Background())
		}
		_, _ = s.pool.Exec(context.Background(), `DELETE FROM age_assessments
			WHERE identifier_hash LIKE $1 OR terms_version=$5
			   OR assessed_at IN ($2,$3,$4)`,
			marker+"%", now.Add(-25*time.Hour), now.Add(-24*time.Hour), now.Add(-23*time.Hour-time.Minute), marker)
	})

	purged, err := s.purgeExpiredAgeIdentifierHashes(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if purged < 2 {
		t.Fatalf("purged %d, want at least the expired and boundary rows", purged)
	}

	hashOf := func(hash string) *string {
		t.Helper()
		var got *string
		// ハッシュが消えた行は marker では引けないので、判定記録の残存は
		// assessed_at の窓で数える。ここでは残っているハッシュだけを引く。
		err := s.pool.QueryRow(ctx, `SELECT identifier_hash FROM age_assessments WHERE identifier_hash=$1`, hash).Scan(&got)
		if err != nil {
			return nil
		}
		return got
	}
	if hashOf(expired) != nil || hashOf(boundary) != nil {
		t.Fatal("expired identifier hashes remain")
	}
	if hashOf(fresh) == nil {
		t.Fatal("fresh identifier hash was purged before its deadline")
	}

	// 判定記録自体（申告州・結果・日時）は残る。
	var records int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM age_assessments
		WHERE declared_country='US' AND declared_state='CA' AND result='underage'
		  AND terms_version=$4 AND assessed_at IN ($1,$2,$3)`,
		now.Add(-25*time.Hour), now.Add(-24*time.Hour), now.Add(-23*time.Hour-time.Minute), marker).Scan(&records); err != nil {
		t.Fatal(err)
	}
	if records != 3 {
		t.Fatalf("assessment records kept: %d, want 3", records)
	}

	// 再実行しても安全（冪等）で、未到来分は消えない。
	again, err := s.purgeExpiredAgeIdentifierHashes(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if again != 0 {
		t.Fatalf("second purge deleted %d rows, want 0", again)
	}
	if hashOf(fresh) == nil {
		t.Fatal("fresh identifier hash purged on rerun")
	}

	// 税務証拠・取引記録は保持される（7年保持・削除対象外）。
	var orders, events int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM order_records WHERE order_id=$1`, orderID).Scan(&orders); err != nil {
		t.Fatal(err)
	}
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM order_record_events WHERE order_id=$1`, orderID).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if orders != 1 || events != 1 {
		t.Fatalf("tax evidence records after purge: orders=%d events=%d, want 1/1", orders, events)
	}
	var retainUntil time.Time
	if err := s.pool.QueryRow(ctx, `SELECT retain_until FROM order_records WHERE order_id=$1`, orderID).Scan(&retainUntil); err != nil {
		t.Fatal(err)
	}
	if retainUntil.Year() != 2033 {
		t.Fatalf("retain_until changed: %v", retainUntil)
	}
}
