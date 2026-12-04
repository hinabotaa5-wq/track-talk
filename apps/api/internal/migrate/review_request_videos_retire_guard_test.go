package migrate_test

import (
	"context"
	"errors"
	"net/url"
	"os"
	"testing"

	gomigrate "github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// 本体 #1159（防御監査 API-4031-04）：版205で review_request_videos に退役ガード（000100 の guard_retired_cloudinary_media()）が付き、
// 退役済み（cloudinary_retirements にある）動画を紐づける INSERT・UPDATE が 23514／cloudinary_media_retired で拒まれること。
// 版204では同じ INSERT が通ること（欠落の再現）、down で204に戻すと再び通ることも確かめる（T1）。UPDATE の意味論は T2。
func TestReviewRequestVideosRetireGuardMigration(t *testing.T) {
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
	name := "retire_guard_" + uuid.New().String()[:8]
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		t.Fatalf("create isolated test database: %v", err)
	}
	defer func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+ident+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
	}()
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Database = name
	parsedURL, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	parsedURL.Path = "/" + name
	migrationURL := parsedURL.String()
	migrateTo := func(version uint) {
		t.Helper()
		src, err := iofs.New(migrations.FS, ".")
		if err != nil {
			t.Fatal(err)
		}
		m, err := gomigrate.NewWithSourceInstance("iofs", src, migrationURL)
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close()
		if err := m.Migrate(version); err != nil && !errors.Is(err, gomigrate.ErrNoChange) {
			t.Fatalf("migrate to %d: %v", version, err)
		}
	}
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := c.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%v\n%s", err, sql)
		}
	}
	retired := func(err error) bool {
		var pgErr *pgconn.PgError
		return errors.As(err, &pgErr) && pgErr.Code == "23514" && pgErr.ConstraintName == "cloudinary_media_retired"
	}
	videoID := func() string { return "track-talk-coaching/" + uuid.NewString() }
	retire := func() string {
		t.Helper()
		id := videoID()
		exec(`INSERT INTO cloudinary_retirements(public_id) VALUES($1)`, id)
		return id
	}

	migrateTo(204)
	// プレミアムの依頼と、その1つ目のグループ（動画行の親）。
	requester, coach, request := uuid.New(), uuid.New(), uuid.New()
	exec(`INSERT INTO profiles(id,nickname) VALUES($1,'p'),($2,'c')`, requester, coach)
	exec(`INSERT INTO review_requests (id, requester_id, tier, event, focus, video_public_id, status, due_at, coach_id, plan)
		VALUES ($1, $2, 'coach', '100m', '{}', NULL, 'awaiting_payment', now(), $3, 'premium')`, request, requester, coach)
	exec(`INSERT INTO review_request_video_groups (request_id, position, kind, title) VALUES ($1, 1, 'race', 'レース全体')`, request)
	position := 0
	insertVideo := func(id string) error {
		position++
		_, err := c.Exec(ctx, `INSERT INTO review_request_videos (request_id, position, group_position, video_public_id) VALUES ($1, $2, 1, $3)`, request, position, id)
		if err != nil {
			position--
		}
		return err
	}
	clear := func() { exec(`DELETE FROM review_request_videos WHERE request_id=$1`, request); position = 0 }

	// T1：版204（現行の本番と同じ）では、退役済みの動画を紐づけられてしまう。
	if err := insertVideo(retire()); err != nil {
		t.Fatalf("204: retired video insert failed (欠落が再現しない): %v", err)
	}
	clear()

	// 版205：同じ挿入が 23514／cloudinary_media_retired で拒まれ、行は残らない。
	migrateTo(205)
	if err := insertVideo(retire()); !retired(err) {
		t.Fatalf("205: retired video insert not rejected: %v", err)
	}
	var n int
	if err := c.QueryRow(ctx, `SELECT count(*) FROM review_request_videos WHERE request_id=$1`, request).Scan(&n); err != nil || n != 0 {
		t.Fatalf("205: rows left %d %v", n, err)
	}
	// トリガーは既存表と同じ名前・関数・列の形で付いている。
	var tgName, def string
	if err := c.QueryRow(ctx, `SELECT t.tgname, pg_get_triggerdef(t.oid) FROM pg_trigger t
		WHERE t.tgrelid='review_request_videos'::regclass AND NOT t.tgisinternal AND t.tgname='guard_retired_media'`).Scan(&tgName, &def); err != nil {
		t.Fatalf("205: trigger missing: %v", err)
	}
	var ref string
	if err := c.QueryRow(ctx, `SELECT pg_get_triggerdef(t.oid) FROM pg_trigger t
		WHERE t.tgrelid='review_requests'::regclass AND t.tgname='guard_retired_media'`).Scan(&ref); err != nil {
		t.Fatal(err)
	}
	if want := "CREATE TRIGGER guard_retired_media BEFORE INSERT OR UPDATE OF video_public_id ON public.review_request_videos FOR EACH ROW EXECUTE FUNCTION guard_retired_cloudinary_media('video_public_id')"; def != want {
		t.Fatalf("205: trigger def\n got %s\nwant %s\n ref %s", def, want, ref)
	}

	// T2：UPDATE の意味論（既存関数どおり）。
	live := videoID()
	if err := insertVideo(live); err != nil {
		t.Fatalf("205: live video insert: %v", err)
	}
	// (a) video_public_id を変えない UPDATE は通る。
	exec(`UPDATE review_request_videos SET race_time='11秒00' WHERE video_public_id=$1`, live)
	// (b) 同じ値への更新も通る。
	exec(`UPDATE review_request_videos SET video_public_id=$1 WHERE video_public_id=$1`, live)
	// (c) 退役済みの ID への変更は拒まれる。
	if _, err := c.Exec(ctx, `UPDATE review_request_videos SET video_public_id=$1 WHERE video_public_id=$2`, retire(), live); !retired(err) {
		t.Fatalf("205: update to retired id not rejected: %v", err)
	}
	// (d) 退役していない ID への変更は通る。
	other := videoID()
	exec(`UPDATE review_request_videos SET video_public_id=$1 WHERE video_public_id=$2`, other, live)
	// 既存の行の後から、その ID が退役されても（通常は使用中なので起きないが）他の列の更新は止めない。
	exec(`INSERT INTO cloudinary_retirements(public_id) VALUES($1)`, other)
	exec(`UPDATE review_request_videos SET race_time='11秒01' WHERE video_public_id=$1`, other)
	clear()

	// down で204に戻すとトリガーが外れて再び通り、関数と退役表は残る。
	migrateTo(204)
	if err := insertVideo(retire()); err != nil {
		t.Fatalf("204 after down: retired video insert failed: %v", err)
	}
	var fn, tbl bool
	if err := c.QueryRow(ctx, `SELECT to_regprocedure('guard_retired_cloudinary_media()') IS NOT NULL, to_regclass('cloudinary_retirements') IS NOT NULL`).Scan(&fn, &tbl); err != nil || !fn || !tbl {
		t.Fatalf("204 after down: function=%v table=%v %v", fn, tbl, err)
	}
	clear()

	// 再度 up で拒否に戻る（往復）。
	migrateTo(205)
	if err := insertVideo(retire()); !retired(err) {
		t.Fatalf("205 again: retired video insert not rejected: %v", err)
	}
}
