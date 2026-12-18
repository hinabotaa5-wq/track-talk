package migrate_test

import (
	"context"
	"net/url"
	"os"
	"testing"
	"time"

	gomigrate "github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/migrations"
	"github.com/jackc/pgx/v5"
)

// 翻訳同意を申込単位に移す migration 000291（本体 #2023、T9）。
// 直前の版まで適用した DB に、全体同意の最新行が consented / withdrawn / declined / 記録なしの
// 利用者と既存の申込み（review・consultation・contract）を置いて up を当てると、consented の
// 利用者の申込みだけに申込単位の記録が写り、版・言語・同意日時が元の行と一致すること、
// down で写した記録だけが消えて元の全体同意記録は残ることを確かめる。
func TestTranslationConsentPerApplicationMigration(t *testing.T) {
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

	name := "translation_consent_" + uuid.New().String()[:8]
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+ident); err != nil {
		t.Fatalf("create isolated test database: %v", err)
	}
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
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		conn.Close(ctx)
		drop, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Errorf("drop test database connect: %v", err)
			return
		}
		defer drop.Close(ctx)
		if _, err := drop.Exec(ctx, "DROP DATABASE IF EXISTS "+ident+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
	})
	newMigrate := func() *gomigrate.Migrate {
		t.Helper()
		src, err := iofs.New(migrations.FS, ".")
		if err != nil {
			t.Fatal(err)
		}
		m, err := gomigrate.NewWithSourceInstance("iofs", src, migrationURL)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	const target = 291
	// 直前の版（並行 PR の 000289・000290 があってもなくても動くよう、000288 まで当ててから 291 の手前まで進める）。
	m := newMigrate()
	if err := m.Migrate(288); err != nil {
		t.Fatalf("migrate to 288: %v", err)
	}
	for {
		v, _, _ := m.Version()
		src, _ := iofs.New(migrations.FS, ".")
		next, err := src.Next(v)
		if err != nil || next >= target {
			break
		}
		if err := m.Steps(1); err != nil {
			t.Fatalf("step to %d: %v", next, err)
		}
	}
	m.Close()

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%v: %s", err, sql)
		}
	}
	granted, withdrawn, declined, none, coach := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{granted, withdrawn, declined, none, coach} {
		exec(`INSERT INTO profiles (id) VALUES ($1)`, id)
	}
	consentedAt := time.Date(2026, 12, 17, 9, 30, 0, 0, time.UTC)
	globalRow := func(user uuid.UUID, version, language, result string, at time.Time) {
		exec(`INSERT INTO consent_logs (user_id, kind, version, language, judgment_result, consented_at)
			VALUES ($1, 'translation', $2, $3, $4, $5)`, user, version, language, result, at)
	}
	globalRow(granted, "translation-2026-12-17", "en", "consented", consentedAt)
	globalRow(withdrawn, "translation-2026-12-17", "ja", "consented", consentedAt.Add(-time.Hour))
	globalRow(withdrawn, "translation-2026-12-17", "ja", "withdrawn", consentedAt)
	globalRow(declined, "translation-2026-12-17", "ja", "declined", consentedAt)

	review := func(user uuid.UUID, coachID *uuid.UUID) uuid.UUID {
		id := uuid.New()
		exec(`INSERT INTO review_requests (id, requester_id, tier, event, focus, due_at, coach_id, status)
			VALUES ($1, $2, 'coach', '100m', '{start}', now(), $3, 'returned')`, id, user, coachID)
		return id
	}
	grantedReview := review(granted, &coach)
	unassignedReview := review(granted, nil)
	review(withdrawn, &coach)
	review(declined, &coach)
	review(none, &coach)
	consultation := uuid.New()
	exec(`INSERT INTO coaching_consultations (id, request_key, requester_id, coach_id, review_request_id, minor, funding, price_yen, share_percent, status)
		VALUES ($1, $2, $3, $4, $5, false, 'cash', 1000, 70, 'expired')`, consultation, uuid.New(), granted, coach, grantedReview)
	exec(`INSERT INTO coach_profiles (profile_id, tier, events, best_record, achievements, years)
		VALUES ($1, 'coach', '{100m}', '10.50', 'a', 5)`, coach)
	plan := uuid.New()
	exec(`INSERT INTO coaching_plans (id, coach_id, kind, title, description, duration_days, price_yen, capacity)
		VALUES ($1, $2, 'period', 'plan', 'desc', 30, 10000, 1)`, plan, coach)
	contract := uuid.New()
	exec(`INSERT INTO coaching_contracts (id, plan_id, coach_id, requester_id, plan_kind, plan_title, duration_days, price_yen, event, goal, current_record, message, minor, respond_by, status)
		VALUES ($1, $2, $3, $4, 'period', 'plan', 30, 10000, '100m', 'g', 'r', 'm', false, now(), 'expired')`, contract, plan, coach, granted)

	if err := newMigrate().Migrate(target); err != nil {
		t.Fatalf("migrate to %d: %v", target, err)
	}
	type copied struct {
		version, language string
		at                time.Time
	}
	copiedFor := func(user uuid.UUID, refType string, refID uuid.UUID, wantCoach string) *copied {
		t.Helper()
		var c copied
		var coachValue *string
		err := conn.QueryRow(ctx, `SELECT version, language, consented_at, declared_value->>'coach_id' FROM consent_logs
			WHERE user_id = $1 AND kind = 'translation' AND judgment_result = 'consented'
			  AND declared_value->>'ref_type' = $2 AND declared_value->>'ref_id' = $3
			  AND declared_value @> '{"migrated_from_global": true}'`, user, refType, refID.String()).Scan(&c.version, &c.language, &c.at, &coachValue)
		if err == pgx.ErrNoRows {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if coachValue != nil {
			got = *coachValue
		}
		if got != wantCoach {
			t.Fatalf("%s %s coach_id = %q, want %q", refType, refID, got, wantCoach)
		}
		return &c
	}
	for _, ref := range []struct {
		refType string
		id      uuid.UUID
		coach   string
	}{
		{"review", grantedReview, coach.String()},
		{"review", unassignedReview, ""},
		{"consultation", consultation, coach.String()},
		{"contract", contract, coach.String()},
	} {
		c := copiedFor(granted, ref.refType, ref.id, ref.coach)
		if c == nil {
			t.Fatalf("%s %s: no copied record for consented user", ref.refType, ref.id)
		}
		if c.version != "translation-2026-12-17" || c.language != "en" || !c.at.Equal(consentedAt) {
			t.Fatalf("%s copied = %+v, want original version/language/time", ref.refType, c)
		}
	}
	count := func(sql string, args ...any) int {
		t.Helper()
		var n int
		if err := conn.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, user := range []uuid.UUID{withdrawn, declined, none} {
		if n := count(`SELECT count(*)::int FROM consent_logs WHERE user_id = $1 AND declared_value ? 'ref_id'`, user); n != 0 {
			t.Fatalf("user without current consent got %d copied records", n)
		}
	}
	if n := count(`SELECT count(*)::int FROM pg_indexes WHERE indexname = 'consent_logs_translation_ref_idx'`); n != 1 {
		t.Fatalf("index missing")
	}

	// down: 写した記録とインデックスだけを消し、元の全体同意記録は残す。
	m = newMigrate()
	if err := m.Steps(-1); err != nil {
		t.Fatalf("down: %v", err)
	}
	m.Close()
	if n := count(`SELECT count(*)::int FROM consent_logs WHERE declared_value ? 'ref_id'`); n != 0 {
		t.Fatalf("copied records left after down: %d", n)
	}
	if n := count(`SELECT count(*)::int FROM consent_logs WHERE kind = 'translation'`); n != 4 {
		t.Fatalf("global records after down = %d, want 4", n)
	}
	if n := count(`SELECT count(*)::int FROM pg_indexes WHERE indexname = 'consent_logs_translation_ref_idx'`); n != 0 {
		t.Fatalf("index left after down")
	}
	if err := newMigrate().Migrate(target); err != nil {
		t.Fatalf("re-up: %v", err)
	}
	if copiedFor(granted, "review", grantedReview, coach.String()) == nil {
		t.Fatal("re-up did not copy again")
	}
}
