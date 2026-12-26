package migrate_test

import (
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/migrations"
	"github.com/jackc/pgx/v5"
)

// 本番と同じ migration で既存行を処理する。専用スキーマごとロールバックする。
func TestPrivacyAnonymizationMigration(t *testing.T) {
	ctx := t.Context()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://tracktalk:tracktalk@127.0.0.1:55432/tracktalk?sslmode=disable"
	}
	if err := config.RequireLocalDatabase(dsn); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	apply := func(name string) {
		t.Helper()
		sql, err := migrations.FS.ReadFile(name + ".sql")
		if err != nil {
			t.Fatal(err)
		}
		exec(string(sql))
	}
	schema := pgx.Identifier{"s5_" + uuid.NewString()}.Sanitize()
	exec("CREATE SCHEMA " + schema)
	exec("SET LOCAL search_path = " + schema)
	apply("000255_privacy_ops.up")
	apply("000329_privacy_deadline_notices.up")
	id, user := uuid.New(), uuid.New()
	exec(`INSERT INTO privacy_rights_requests(id,user_id,kind,status,detail,received_at,denied_at,appeal_received_at)
 VALUES ($1,$2,'access','denied','fixture',now()-interval '3 years',now()-interval '2 years',NULL),
 (gen_random_uuid(),$2,'access','appealed','fixture',now()-interval '3 years',now()-interval '3 years',now()-interval '30 months')`, id, user)
	exec(`INSERT INTO privacy_propagation_records(request_id,target,executor,method,completed_at)
 VALUES ($1,'backup','fixture','fixture',now()-interval '2 years')`, id)
	checkConstraints := func(valid bool) {
		t.Helper()
		var count int
		err := tx.QueryRow(ctx, `SELECT count(*) FROM pg_constraint
			WHERE convalidated = $1 AND (
				(conrelid = 'privacy_rights_requests'::regclass AND conname = 'privacy_anonymous')
				OR (conrelid = 'privacy_propagation_records'::regclass AND conname = 'privacy_propagation_records_request_id_fkey'))`, valid).Scan(&count)
		if err != nil || count != 2 {
			t.Fatalf("validated=%t constraints=%d err=%v", valid, count, err)
		}
	}
	apply("000330_privacy_anonymization.up")
	checkConstraints(false)
	apply("000331_validate_privacy_anonymization.up")
	checkConstraints(true)
	var clean, active bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM privacy_rights_requests r JOIN privacy_propagation_records p ON p.request_id=r.id
 WHERE r.id<>$1 AND r.user_id IS NULL AND r.anonymized_at IS NOT NULL AND r.detail='' AND p.method='' AND p.executor=''),
 EXISTS(SELECT FROM privacy_rights_requests WHERE status='appealed' AND user_id=$2 AND detail='fixture' AND anonymized_at IS NULL)`, id, user).Scan(&clean, &active)
	if err != nil || !clean || !active {
		t.Fatalf("backfill=%t appeal=%t err=%v", clean, active, err)
	}
	apply("000331_validate_privacy_anonymization.down")
	checkConstraints(false)
	apply("000330_privacy_anonymization.down")
	var restored bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM privacy_rights_requests WHERE status='denied' AND (id=$1 OR user_id=$2 OR detail<>''))`, id, user).Scan(&restored); err != nil || restored {
		t.Fatalf("down restored data=%t err=%v", restored, err)
	}
	apply("000330_privacy_anonymization.up")
	checkConstraints(false)
	apply("000331_validate_privacy_anonymization.up")
	checkConstraints(true)
}
