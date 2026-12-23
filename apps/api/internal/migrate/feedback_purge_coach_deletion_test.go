package migrate_test

import (
	"context"
	"net/url"
	"os"
	"testing"

	gomigrate "github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/migrations"
	"github.com/jackc/pgx/v5"
)

// 実行プロンプト C：版313で、宛先のコーチが退会済み（profiles 行がない）の感想だけ本文が NULL になり、
// 行（メタデータ）は残ること。存続中のコーチ宛ての感想は変わらないこと。
// 退会の実行ロール（track_talk_api）が感想を UPDATE できること。本文の長さ制約は NULL 以外に引き続き効くこと。
// down は本文 NULL の行だけを消して NOT NULL に戻し、up・down・up が往復できること。
func TestFeedbackPurgeCoachDeletionMigration(t *testing.T) {
	ctx := context.Background()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://tracktalk:tracktalk@127.0.0.1:55432/tracktalk?sslmode=disable"
	}
	if err := config.RequireLocalDatabase(dsn); err != nil {
		t.Fatal(err)
	}
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	defer admin.Close(ctx)
	const role = "track_talk_api"
	var roleExisted bool
	if err := admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname=$1)`, role).Scan(&roleExisted); err != nil {
		t.Fatal(err)
	}
	createdRole := false
	if !roleExisted {
		if _, err := admin.Exec(ctx, "CREATE ROLE "+role+" NOLOGIN"); err != nil {
			t.Fatal(err)
		}
		createdRole = true
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	name := "feedback_purge_" + uuid.New().String()[:8]
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+ident+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
		if createdRole {
			if _, err := admin.Exec(ctx, "DROP ROLE "+role); err != nil {
				t.Error(err)
			}
		}
	}()
	u.Path = "/" + name
	conn, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	src, err := iofs.New(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	m, err := gomigrate.NewWithSourceInstance("iofs", src, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	migrateTo := func(version uint) {
		t.Helper()
		if err := m.Migrate(version); err != nil && err != gomigrate.ErrNoChange {
			t.Fatalf("migrate to %d: %v", version, err)
		}
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	type fb struct {
		present bool
		body    *string
	}
	get := func(request uuid.UUID) fb {
		t.Helper()
		var f fb
		if err := conn.QueryRow(ctx, `SELECT count(*) > 0, max(body) FROM review_feedbacks WHERE request_id=$1`, request).Scan(&f.present, &f.body); err != nil {
			t.Fatal(err)
		}
		return f
	}

	migrateTo(310)
	athlete, liveCoach, goneCoach := uuid.New(), uuid.New(), uuid.New()
	exec(`INSERT INTO profiles (id) VALUES ($1), ($2), ($3)`, athlete, liveCoach, goneCoach)
	review := func(coach uuid.UUID) uuid.UUID {
		t.Helper()
		id := uuid.New()
		exec(`INSERT INTO review_requests (id, requester_id, coach_id, tier, event, focus, question, due_at, status, returned_at)
			VALUES ($1, $2, $3, 'coach', '100m', '{}', 'スタートを見てください', now() + interval '1 day', 'returned', now())`, id, athlete, coach)
		return id
	}
	liveReq, goneReq, goneAnonReq := review(liveCoach), review(goneCoach), review(goneCoach)
	exec(`INSERT INTO review_feedbacks (id, request_id, coach_id, body, visible_at, anonymous, notified_at)
		VALUES (gen_random_uuid(), $1, $2, '残るコーチへ', now(), false, now()),
		       (gen_random_uuid(), $3, $4, '退会したコーチへ', now(), false, now()),
		       (gen_random_uuid(), $5, $4, '退会したコーチへ（匿名）', now() + interval '7 days', true, NULL)`,
		liveReq, liveCoach, goneReq, goneCoach, goneAnonReq)
	// コーチの退会：profiles 行が消え、依頼は残って coach_id が NULL になる。感想の coach_id の控えは残る（000310 時点の状態）。
	exec(`DELETE FROM profiles WHERE id=$1`, goneCoach)
	if f := get(goneReq); !f.present || f.body == nil {
		t.Fatalf("310: precondition: withdrawn coach feedback body must remain before 313: %+v", f)
	}

	migrateTo(313)
	if f := get(liveReq); !f.present || f.body == nil || *f.body != "残るコーチへ" {
		t.Fatalf("313: live coach feedback changed: %+v", f)
	}
	for _, r := range []uuid.UUID{goneReq, goneAnonReq} {
		if f := get(r); !f.present || f.body != nil {
			t.Fatalf("313: withdrawn coach feedback %s: present=%t body=%v (want row kept, body NULL)", r, f.present, f.body)
		}
	}
	var kept int
	if err := conn.QueryRow(ctx, `SELECT count(*) FROM review_feedbacks WHERE coach_id=$1 AND body IS NULL`, goneCoach).Scan(&kept); err != nil || kept != 2 {
		t.Fatalf("313: withdrawn coach metadata rows=%d %v", kept, err)
	}
	var canUpdate bool
	if err := conn.QueryRow(ctx, `SELECT has_table_privilege($1, 'review_feedbacks', 'UPDATE')`, role).Scan(&canUpdate); err != nil || !canUpdate {
		t.Fatalf("313: %s cannot UPDATE review_feedbacks: %v", role, err)
	}
	// 長さの制約は本文がある行に引き続き効く。
	if _, err := conn.Exec(ctx, `UPDATE review_feedbacks SET body='' WHERE request_id=$1`, liveReq); err == nil {
		t.Fatal("313: empty body accepted")
	}

	// down：本文 NULL の行だけ消して NOT NULL に戻す。存続中のコーチ宛ては残る。
	migrateTo(310)
	if f := get(liveReq); !f.present || f.body == nil {
		t.Fatalf("310 (down): live coach feedback removed: %+v", f)
	}
	if f := get(goneReq); f.present {
		t.Fatalf("310 (down): body-NULL row must be removed: %+v", f)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO review_feedbacks (id, request_id, coach_id, body, visible_at) VALUES (gen_random_uuid(), $1, $2, NULL, now())`, goneReq, goneCoach); err == nil {
		t.Fatal("310 (down): NULL body accepted")
	}
	migrateTo(313)
	if f := get(liveReq); !f.present || f.body == nil {
		t.Fatalf("313 (re-up): live coach feedback changed: %+v", f)
	}
}
