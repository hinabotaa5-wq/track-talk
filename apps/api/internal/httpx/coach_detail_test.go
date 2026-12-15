package httpx_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

func TestPublicCoachDetailMatchesList(t *testing.T) {
	h := setup(t)
	first, _ := consultCoach(t, h)
	second, _, _ := planCoach(t, h, 3)
	// 公開表示には有効価格が要る（本体 #1895）。
	for _, id := range []uuid.UUID{first, second} {
		execSQLArgs(t, `INSERT INTO coach_prices(coach_id,plan,price_yen) VALUES($1,'standard',1000)`, id)
	}
	list := doJSON(t, h, http.MethodGet, "/v1/coaches", "", nil)
	var out struct {
		Coaches []json.RawMessage `json:"coaches"`
	}
	if list.Code != http.StatusOK || json.Unmarshal(list.Body.Bytes(), &out) != nil || len(out.Coaches) != 2 {
		t.Fatalf("coaches %d %s", list.Code, list.Body.String())
	}
	for _, entry := range out.Coaches {
		var row struct {
			ID             uuid.UUID         `json:"id"`
			Plans          []json.RawMessage `json:"plans"`
			SupportConsult json.RawMessage   `json:"support_consult"`
		}
		if err := json.Unmarshal(entry, &row); err != nil {
			t.Fatal(err)
		}
		if (row.ID != first && row.ID != second) || len(row.Plans) != 1 {
			t.Fatalf("unexpected coach or plans: %s", entry)
		}
		if row.ID == first && (len(row.SupportConsult) == 0 || bytes.Equal(row.SupportConsult, []byte("null"))) {
			t.Fatalf("support consultation missing: %s", entry)
		}
		detail := doJSON(t, h, http.MethodGet, "/v1/coaches/"+row.ID.String(), "", nil)
		// 「得られるもの」の追加項目と見本動画（本体 #1086）は詳細だけに出す。それ以外は一覧の1行と同じ。
		if detail.Code != http.StatusOK || !bytes.Equal(withoutDetailOnlyKeys(t, detail.Body.Bytes()), withoutDetailOnlyKeys(t, entry)) {
			t.Fatalf("detail %d %s, want %s", detail.Code, detail.Body.String(), entry)
		}
		if !bytes.Contains(detail.Body.Bytes(), []byte(`"offer_items":[]`)) || !bytes.Contains(detail.Body.Bytes(), []byte(`"demo_videos":[]`)) {
			t.Fatalf("detail-only keys missing: %s", detail.Body.String())
		}
		if bytes.Contains(entry, []byte(`"offer_items"`)) || bytes.Contains(entry, []byte(`"demo_videos"`)) {
			t.Fatalf("list must not carry detail-only keys: %s", entry)
		}
		assertPublicCoachShape(t, entry)
		assertPublicCoachShape(t, detail.Body.Bytes())
		t.Logf("JSON response bytes: two coaches %d, single coach %d (support consultation: %t)", list.Body.Len(), detail.Body.Len(), row.ID == first)
	}

	execSQLArgs(t, `UPDATE coach_profiles SET status='suspended', on_duty=false WHERE profile_id=$1`, first)
	hidden := doJSON(t, h, http.MethodGet, "/v1/coaches/"+first.String(), "", nil)
	missing := doJSON(t, h, http.MethodGet, "/v1/coaches/"+uuid.NewString(), "", nil)
	if hidden.Code != http.StatusNotFound || missing.Code != hidden.Code || missing.Body.String() != hidden.Body.String() {
		t.Fatalf("unpublished %d %s, missing %d %s", hidden.Code, hidden.Body.String(), missing.Code, missing.Body.String())
	}
}

// withoutDetailOnlyKeys は、詳細だけに出すキー（本体 #1086）を除いた JSON（キー順は encoding/json の並び）。
func withoutDetailOnlyKeys(t *testing.T, raw []byte) []byte {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	delete(m, "offer_items")
	delete(m, "demo_videos")
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// 公開コーチの応答に評価の件数・平均は出さない（本体 #821）。それ以外のキーは従来どおり返す。
func assertPublicCoachShape(t *testing.T, raw []byte) {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"rating_count", "rating_average"} {
		if _, ok := m[k]; ok {
			t.Fatalf("%s must not be exposed: %s", k, raw)
		}
	}
	for _, k := range []string{"id", "name", "name_en", "photo_url", "tier", "events", "service_types", "best_record", "achievements", "years", "sns_urls", "hitokoto", "plans", "support_consult"} {
		if _, ok := m[k]; !ok {
			t.Fatalf("%s missing: %s", k, raw)
		}
	}
}

func TestPublicCoachDetailUsesListGate(t *testing.T) {
	h := setupConfig(t, func(cfg *config.Config) { cfg.CoachingCoachList = false })
	list := doJSON(t, h, http.MethodGet, "/v1/coaches", "", nil)
	detail := doJSON(t, h, http.MethodGet, "/v1/coaches/"+uuid.NewString(), "", nil)
	if list.Code != http.StatusNotFound || detail.Code != list.Code || detail.Body.String() != list.Body.String() {
		t.Fatalf("list %d %s, detail %d %s", list.Code, list.Body.String(), detail.Code, detail.Body.String())
	}
}

func TestPublicCoachDetailListClosedAllowsFeaturedOnly(t *testing.T) {
	fakeCoachingCloudinary(t)
	open := setup(t)
	closed := setupConfig(t, func(cfg *config.Config) { cfg.CoachingCoachList = false })
	admin := adminToken(t, open)
	featured, _ := approvedReviewCoach(t, open, admin)
	other, _ := approvedReviewCoach(t, open, admin)
	setFeaturedForTest(t, featured, 1)
	unsetFeaturedForTest(t, other)

	path := "/v1/coaches/" + featured.String()
	want := doJSON(t, open, http.MethodGet, path, "", nil)
	got := doJSON(t, closed, http.MethodGet, path, "", nil)
	if want.Code != http.StatusOK || got.Code != want.Code || !bytes.Equal(got.Body.Bytes(), want.Body.Bytes()) {
		t.Fatalf("list closed detail %d %s, list open detail %d %s", got.Code, got.Body.String(), want.Code, want.Body.String())
	}
	if got.Header().Get("Cache-Control") != "no-store" || !bytes.Contains(got.Body.Bytes(), []byte(featured.String())) ||
		!bytes.Contains(got.Body.Bytes(), []byte(`"offer_items":`)) || !bytes.Contains(got.Body.Bytes(), []byte(`"demo_videos":`)) {
		t.Fatalf("unexpected detail headers or response: %v %s", got.Header(), got.Body.String())
	}

	list := doJSON(t, closed, http.MethodGet, "/v1/coaches", "", nil)
	if list.Code != http.StatusNotFound {
		t.Fatalf("list closed %d %s", list.Code, list.Body.String())
	}
	for _, closedPath := range []string{
		"/v1/coaches/" + other.String(),
		"/v1/coaches/not-a-uuid",
		"/v1/coaches/support-plan",
	} {
		rec := doJSON(t, closed, http.MethodGet, closedPath, "", nil)
		if rec.Code != list.Code || !bytes.Equal(rec.Body.Bytes(), list.Body.Bytes()) || bytes.Contains(rec.Body.Bytes(), []byte(other.String())) {
			t.Errorf("%s returned %d %s, want %d %s", closedPath, rec.Code, rec.Body.String(), list.Code, list.Body.String())
		}
	}

	execSQLArgs(t, `UPDATE coach_profiles SET status='suspended', on_duty=false WHERE profile_id=$1`, featured)
	suspended := doJSON(t, closed, http.MethodGet, path, "", nil)
	if suspended.Code != http.StatusNotFound || !bytes.Contains(suspended.Body.Bytes(), []byte(`"coach_not_public"`)) {
		t.Fatalf("suspended featured detail %d %s", suspended.Code, suspended.Body.String())
	}
	unsetFeaturedForTest(t, featured)
	unfeatured := doJSON(t, closed, http.MethodGet, path, "", nil)
	if unfeatured.Code != list.Code || !bytes.Equal(unfeatured.Body.Bytes(), list.Body.Bytes()) {
		t.Fatalf("unfeatured detail %d %s, want %d %s", unfeatured.Code, unfeatured.Body.String(), list.Code, list.Body.String())
	}
}

func TestPublicCoachDetailCoachingClosedBlocksFeatured(t *testing.T) {
	fakeCoachingCloudinary(t)
	open := setup(t)
	closed := make(map[bool]http.Handler)
	for _, list := range []bool{false, true} {
		closed[list] = setupConfig(t, func(cfg *config.Config) {
			cfg.CoachingEnabled = false
			cfg.CoachingCoachList = list
		})
	}
	coach, _ := approvedReviewCoach(t, open, adminToken(t, open))
	setFeaturedForTest(t, coach, 1)

	path := "/v1/coaches/" + coach.String()
	if rec := doJSON(t, open, http.MethodGet, path, "", nil); rec.Code != http.StatusOK {
		t.Fatalf("open detail %d %s", rec.Code, rec.Body.String())
	}
	for list, handler := range closed {
		if rec := doJSON(t, handler, http.MethodGet, path, "", nil); rec.Code != http.StatusNotFound {
			t.Errorf("coaching closed, list=%t: %d %s", list, rec.Code, rec.Body.String())
		}
	}
}
