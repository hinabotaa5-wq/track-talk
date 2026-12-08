package httpx

import (
	"context"
	"crypto/sha256"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/migrate"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestStoreSignupProofConsumptionInPostgres(t *testing.T) {
	ctx := context.Background()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://tracktalk:tracktalk@127.0.0.1:55432/tracktalk?sslmode=disable"
	}
	if err := config.RequireLocalDatabase(dsn); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := migrate.Up(dsn); err != nil {
		t.Fatal(err)
	}

	s := &Server{pool: pool}
	fresh := sha256.Sum256([]byte(uuid.NewString()))
	expired := sha256.Sum256([]byte(uuid.NewString()))
	defer pool.Exec(ctx, `DELETE FROM signup_proof_consumptions WHERE jti_sha256 IN ($1, $2)`, fresh[:], expired[:])
	if _, err := pool.Exec(ctx, `INSERT INTO signup_proof_consumptions (jti_sha256, expires_at)
		VALUES ($1, statement_timestamp() - interval '1 minute')`, expired[:]); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Hour)
	for _, test := range []struct {
		name   string
		digest [32]byte
		expiry time.Time
		want   bool
	}{
		{"first consumption", fresh, future, true},
		{"second consumption", fresh, future, false},
		{"expired proof", expired, time.Now().Add(-time.Minute), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got, err := s.storeSignupProofConsumption(ctx, test.digest, test.expiry); got != test.want || err != nil {
				t.Fatalf("consumed = %t, want %t, error = %v", got, test.want, err)
			}
		})
	}
	var expiredExists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM signup_proof_consumptions WHERE jti_sha256=$1)`, expired[:]).Scan(&expiredExists); err != nil || expiredExists {
		t.Fatalf("expired proof remains = %t: %v", expiredExists, err)
	}
}
