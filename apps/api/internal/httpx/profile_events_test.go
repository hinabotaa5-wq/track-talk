package httpx_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type profileEventsResponse struct {
	Event     *string  `json:"event"`
	Events    []string `json:"events"`
	Nickname  string   `json:"nickname"`
	BirthYear int      `json:"birth_year"`
}

func decodeProfileEvents(t *testing.T, rec *httptest.ResponseRecorder, want ...string) profileEventsResponse {
	t.Helper()
	var body profileEventsResponse
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
		t.Fatalf("profile response: %d %s", rec.Code, rec.Body.String())
	}
	if len(want) == 0 {
		// Check that both keys are sent even when their value is null.
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &fields); err != nil ||
			string(fields["event"]) != "null" || string(fields["events"]) != "null" {
			t.Fatalf("expected null event and events: %s", rec.Body.String())
		}
	} else if !reflect.DeepEqual(body.Events, want) || body.Event == nil || *body.Event != want[0] {
		t.Fatalf("expected events=%v and event=%s: %s", want, want[0], rec.Body.String())
	}
	return body
}

func requireProfileEventError(t *testing.T, rec *httptest.ResponseRecorder, field, message string) {
	t.Helper()
	var body struct {
		Error struct {
			Fields map[string]string `json:"fields"`
		} `json:"error"`
	}
	if rec.Code != http.StatusUnprocessableEntity || json.Unmarshal(rec.Body.Bytes(), &body) != nil ||
		body.Error.Fields[field] != message {
		t.Fatalf("expected 422 %s=%q: %d %s", field, message, rec.Code, rec.Body.String())
	}
}

func TestProfileEvents(t *testing.T) {
	h := setup(t)
	id := uuid.New()
	tok := token(t, id)
	patch := func(body map[string]any) *httptest.ResponseRecorder {
		return doJSON(t, h, http.MethodPatch, "/v1/me", tok, body)
	}
	read := func() *httptest.ResponseRecorder {
		return doJSON(t, h, http.MethodGet, "/v1/me", tok, nil)
	}
	requireStored := func(want ...string) {
		t.Helper()
		var events []string
		var event string
		queryRowArgs(t, `SELECT events, event FROM profiles WHERE id = $1`, []any{id}, &events, &event)
		if !reflect.DeepEqual(events, want) || event != want[0] {
			t.Fatalf("stored events=%v, event=%q; want %v, %q", events, event, want, want[0])
		}
	}

	const required = "種目を1つ以上選んでください"
	const invalid = "種目を選んでください"

	decodeProfileEvents(t, read())
	requireProfileEventError(t, patch(map[string]any{"nickname": "走者"}), "events", required)
	decodeProfileEvents(t, read())

	registered := decodeProfileEvents(t, patch(map[string]any{
		"nickname": "走者", "events": []string{"200m", "100m", "100m"}, "birth_year": 2000,
	}), "100m", "200m")
	if registered.Nickname != "走者" || registered.BirthYear != 2000 {
		t.Fatalf("incomplete registration: %+v", registered)
	}
	requireStored("100m", "200m")
	decodeProfileEvents(t, read(), "100m", "200m")

	for _, tc := range []struct {
		name    string
		field   string
		value   any
		message string
	}{
		{"empty", "events", []string{}, required},
		{"null", "events", nil, required},
		{"invalid", "events", []string{"100m", "marathon"}, invalid},
		{"invalid legacy", "event", "marathon", invalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireProfileEventError(t, patch(map[string]any{"nickname": "更新テスト", tc.field: tc.value}), tc.field, tc.message)
			requireStored("100m", "200m")
			if body := decodeProfileEvents(t, read(), "100m", "200m"); body.Nickname != "走者" {
				t.Fatalf("nickname changed after validation error: %q", body.Nickname)
			}
		})
	}
	preserved := decodeProfileEvents(t, patch(map[string]any{"nickname": "変更後"}), "100m", "200m")
	if preserved.Nickname != "変更後" {
		t.Fatalf("nickname not updated: %+v", preserved)
	}
	requireStored("100m", "200m")
	decodeProfileEvents(t, patch(map[string]any{"nickname": "走者", "event": "200m"}), "200m")
	requireStored("200m")
	decodeProfileEvents(t, patch(map[string]any{
		"nickname": "走者", "event": "marathon", "events": []string{"400m", "200m"},
	}), "200m", "400m")
	requireStored("200m", "400m")
}

func TestProfileEventsCopiedToInjuryGroup(t *testing.T) {
	h := setup(t)
	id := uuid.New()
	tok := token(t, id)
	decodeProfileEvents(t, doJSON(t, h, http.MethodPatch, "/v1/me", tok, map[string]any{
		"nickname": "走者", "events": []string{"200m", "100m"}, "birth_year": 2000,
	}), "100m", "200m")

	body := joinBody("rehab")
	body["injured_on"] = time.Now().AddDate(0, 0, -1).Format(time.DateOnly)
	if rec := doJSON(t, h, http.MethodPost, "/v1/injury/groups/jumpers-knee/join", tok, body); rec.Code != http.StatusOK {
		t.Fatalf("join: %d %s", rec.Code, rec.Body.String())
	}
	requireMemberEvent := func() {
		t.Helper()
		var event string
		queryRowArgs(t, `SELECT event FROM injury_group_members WHERE user_id = $1 AND body_part = 'jumpers-knee'`, []any{id}, &event)
		if event != "100m" {
			t.Fatalf("member event=%q; want 100m", event)
		}
	}
	requireMemberEvent()

	decodeProfileEvents(t, doJSON(t, h, http.MethodPatch, "/v1/me", tok, map[string]any{
		"nickname": "走者", "events": []string{"200m", "400m"},
	}), "200m", "400m")
	requireMemberEvent()
}

func TestProfileEventsMigration214(t *testing.T) {
	setup(t)
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	readMigration := func(direction string) string {
		t.Helper()
		path := filepath.Join("..", "..", "migrations", "000214_profiles_events_multi."+direction+".sql")
		sql, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(sql)
	}
	up, down := readMigration("up"), readMigration("down")
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	withEvent, withoutEvent := uuid.New(), uuid.New()
	exec(down)
	exec(`INSERT INTO profiles (id, event) VALUES ($1, '100m'), ($2, NULL)`, withEvent, withoutEvent)
	exec(up)
	var backfillOK bool
	if err := tx.QueryRow(ctx, `SELECT
		(SELECT events IS NOT DISTINCT FROM ARRAY['100m'] FROM profiles WHERE id = $1)
		AND (SELECT events IS NULL FROM profiles WHERE id = $2)`, withEvent, withoutEvent).Scan(&backfillOK); err != nil || !backfillOK {
		t.Fatalf("backfill valid=%t: %v", backfillOK, err)
	}

	for _, events := range [][]string{{"marathon"}, {}} {
		savepoint, err := tx.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, updateErr := savepoint.Exec(ctx, `UPDATE profiles SET events = $1 WHERE id = $2`, events, withEvent)
		if err := savepoint.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
		var pgErr *pgconn.PgError
		if !errors.As(updateErr, &pgErr) || pgErr.ConstraintName != "profiles_events_check" {
			t.Fatalf("expected profiles_events_check for %v: %v", events, updateErr)
		}
	}

	// Diverge the columns to prove down restores the array head rather than keeping the old value.
	exec(`UPDATE profiles SET events = ARRAY['200m', '400m'] WHERE id = $1`, withEvent)
	exec(down)
	var columnExists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM pg_attribute WHERE attrelid = 'profiles'::regclass AND attname = 'events' AND NOT attisdropped
	)`).Scan(&columnExists); err != nil || columnExists {
		t.Fatalf("events column exists after down=%t: %v", columnExists, err)
	}
	var event string
	if err := tx.QueryRow(ctx, `SELECT event FROM profiles WHERE id = $1`, withEvent).Scan(&event); err != nil || event != "200m" {
		t.Fatalf("event after down=%q: %v", event, err)
	}
}
