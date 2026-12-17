package httpx_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
)

// 13歳未満の生年登録拒否と、生年と矛盾するbirth_month登録拒否（本体 #1959）。
func TestAgeGateRegistrationAndBirthMonthOverwrite(t *testing.T) {
	h := setup(t)
	thisYear := time.Now().In(time.FixedZone("JST", 9*60*60)).Year()

	// 確実に13歳未満（今年−12）の生年は登録できない。今年−13は登録できる。
	under := token(t, uuid.New())
	if rec := doJSON(t, h, http.MethodPatch, "/v1/me", under, map[string]any{"event": "100m", "birth_year": thisYear - 12}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("under-13 birth_year: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPatch, "/v1/me", under, map[string]any{"event": "100m", "birth_year": thisYear - 13}); rec.Code != http.StatusOK {
		t.Fatalf("age-13 birth_year: %d %s", rec.Code, rec.Body.String())
	}

	// 未成年と申告した生年がある人は、成人のbirth_monthで成人化できない。
	minor := token(t, uuid.New())
	minorYear := thisYear - 15
	if rec := doJSON(t, h, http.MethodPatch, "/v1/me", minor, map[string]any{"event": "100m", "birth_year": minorYear}); rec.Code != http.StatusOK {
		t.Fatalf("minor birth_year: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPut, "/v1/me/birth-month", minor, map[string]any{"birth_month": "1990-01"}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("adult birth_month overwrite: %d %s", rec.Code, rec.Body.String())
	}
	// 生年と一致するbirth_monthは登録できる。
	if rec := doJSON(t, h, http.MethodPut, "/v1/me/birth-month", minor, map[string]any{"birth_month": fmt.Sprintf("%d-04", minorYear)}); rec.Code != http.StatusOK {
		t.Fatalf("matching birth_month: %d %s", rec.Code, rec.Body.String())
	}

	// 成人と申告した生年がある人も、未成年のbirth_monthへは書き換えられない。
	adult := token(t, uuid.New())
	if rec := doJSON(t, h, http.MethodPatch, "/v1/me", adult, map[string]any{"event": "100m", "birth_year": 1990}); rec.Code != http.StatusOK {
		t.Fatalf("adult birth_year: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPut, "/v1/me/birth-month", adult, map[string]any{"birth_month": fmt.Sprintf("%d-04", minorYear)}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("minor birth_month overwrite: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, h, http.MethodPut, "/v1/me/birth-month", adult, map[string]any{"birth_month": "1990-04"}); rec.Code != http.StatusOK {
		t.Fatalf("adult matching birth_month: %d %s", rec.Code, rec.Body.String())
	}
}
