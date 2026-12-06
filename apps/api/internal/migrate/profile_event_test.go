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
	"github.com/jackc/pgx/v5/pgconn"
)

func TestDropProfileEventMigrationRoundTrip(t *testing.T) {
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

	name := "profile_event_" + uuid.New().String()[:8]
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := admin.Exec(ctx, "DROP DATABASE "+ident+" WITH (FORCE)"); err != nil {
			t.Errorf("drop isolated test database: %v", err)
		}
	}()
	target, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	target.Path = "/" + name
	src, err := iofs.New(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	m, err := gomigrate.NewWithSourceInstance("iofs", src, target.String())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	if err := m.Migrate(213); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(ctx, target.String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)

	id := uuid.New()
	if _, err := conn.Exec(ctx, "INSERT INTO profiles (id, event) VALUES ($1, '100m')", id); err != nil {
		t.Fatal(err)
	}
	assertSchema := func(want bool) {
		t.Helper()
		var column, constraint bool
		err := conn.QueryRow(ctx, `
			SELECT EXISTS (
			    SELECT 1 FROM pg_attribute WHERE attrelid = 'profiles'::regclass
			    AND attname = 'event' AND NOT attisdropped AND NOT attnotnull
			), EXISTS (
			    SELECT 1 FROM pg_constraint WHERE conrelid = 'profiles'::regclass
			    AND conname = 'profiles_event_check'
			)`).Scan(&column, &constraint)
		if err != nil || column != want || constraint != want {
			t.Fatalf("event column=%v constraint=%v, want both %v: %v", column, constraint, want, err)
		}
	}
	if err := m.Migrate(214); err != nil {
		t.Fatal(err)
	}
	assertSchema(false)
	if err := m.Migrate(213); err != nil {
		t.Fatal(err)
	}
	assertSchema(true)

	var event *string
	if err := conn.QueryRow(ctx, "SELECT event FROM profiles WHERE id = $1", id).Scan(&event); err != nil || event != nil {
		t.Fatalf("expected old value to be lost, got %v: %v", event, err)
	}
	if _, err := conn.Exec(ctx, "UPDATE profiles SET event = 'decathlon' WHERE id = $1", id); err != nil {
		t.Fatalf("update with supported event: %v", err)
	}
	if _, err := conn.Exec(ctx, "UPDATE profiles SET event = '' WHERE id = $1", id); err == nil {
		t.Fatal("restored check accepted an empty event")
	} else if pgErr, ok := err.(*pgconn.PgError); !ok || pgErr.ConstraintName != "profiles_event_check" {
		t.Fatalf("expected profiles_event_check, got %v", err)
	}
}
