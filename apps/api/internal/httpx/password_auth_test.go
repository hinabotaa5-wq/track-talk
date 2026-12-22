package httpx

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/auth"
	"github.com/hinata/track-talk/apps/api/internal/config"
	"github.com/hinata/track-talk/apps/api/internal/pwned"
)

const (
	testProofSecret = "test-signup-proof"
	testHookKey     = "test-webhook-key"
	testJWTKey      = "test-password-route-jwt"
)

type passwordTestTransport func(*http.Request) (*http.Response, error)

func (f passwordTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func passwordTestHTTP(f passwordTestTransport) *http.Client {
	return &http.Client{Transport: f}
}

func passwordTestResponse(status int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func passwordTestServer() *Server {
	return &Server{
		cfg: config.Config{
			WebBaseURL:                  "https://web.example.test",
			SignupProofSecret:           testProofSecret,
			BeforeUserCreatedHookSecret: "v1,whsec_" + base64.StdEncoding.EncodeToString([]byte(testHookKey)),
		},
		passwordAPI: auth.PasswordAPI{BaseURL: "https://auth.example.test", AnonKey: "test-anon"},
	}
}

func passwordTestRequest(handler http.Handler, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
	return rec
}

func testPasswordCheck(s *Server, response int, count *int) {
	s.pwnedPasswords = pwned.Checker{HTTP: passwordTestHTTP(func(*http.Request) (*http.Response, error) {
		*count++
		return passwordTestResponse(http.StatusOK, "1E4C9B93F3F0682250B6CF8331B7EE68FD8:"+strconv.Itoa(response))
	})}
	if response < 0 {
		s.pwnedPasswords.HTTP = passwordTestHTTP(func(*http.Request) (*http.Response, error) {
			*count++
			return passwordTestResponse(http.StatusServiceUnavailable, "")
		})
	}
}

func TestSignupPasswordGate(t *testing.T) {
	for _, tc := range []struct {
		name, body, code string
		check, status    int
		lookup           bool
	}{
		{"pwned", `{"country":"JP","email":"runner@example.test","password":"password"}`, "password_pwned", 1, 422, true},
		{"unavailable", `{"country":"JP","email":"runner@example.test","password":"password"}`, "pwned_check_unavailable", -1, 503, true},
		{"short", `{"country":"JP","email":"runner@example.test","password":"1234567"}`, "validation_error", 0, 422, false},
		{"email", `{"country":"JP","email":"broken","password":"password"}`, "validation_error", 0, 422, false},
		{"metadata", `{"country":"JP","email":"runner@example.test","password":"password","data":{"other":"value"}}`, "validation_error", 0, 422, false},
		{"outdated", `{"country":"JP","email":"runner@example.test","password":"password","data":{"document_consent_versions":{"terms":"old"}}}`, "validation_error", 0, 422, false},
		{"redirect", `{"country":"JP","email":"runner@example.test","password":"password","email_redirect_to":"https://elsewhere.example.test"}`, "validation_error", 0, 422, false},
		{"other country", `{"country":"CA","email":"runner@example.test","password":"password"}`, "residence_not_supported", 0, 422, false},
		{"US territory", `{"country":"US","state":"PR","email":"runner@example.test","password":"password"}`, "residence_not_supported", 0, 422, false},
		{"US missing state", `{"country":"US","email":"runner@example.test","password":"password"}`, "residence_not_supported", 0, 422, false},
		{"US missing age proof", `{"country":"US","state":"CA","email":"runner@example.test","password":"password"}`, "age_assessment_required", 0, 422, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := passwordTestServer()
			checks := 0
			testPasswordCheck(s, tc.check, &checks)
			s.passwordAPI.HTTP = passwordTestHTTP(func(*http.Request) (*http.Response, error) {
				t.Fatal("GoTrue called after failed signup validation")
				return nil, nil
			})
			rec := passwordTestRequest(http.HandlerFunc(s.signup), signupPath, tc.body)
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.code) || (checks == 1) != tc.lookup {
				t.Fatalf("signup = %d %s, HIBP calls = %d", rec.Code, rec.Body.String(), checks)
			}
		})
	}
}

func TestSignupRelayAndSanitization(t *testing.T) {
	for _, name := range []string{"user", "duplicate", "session"} {
		t.Run(name, func(t *testing.T) {
			s := passwordTestServer()
			checks := 0
			testPasswordCheck(s, 0, &checks)
			var proof string
			challenge := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
			request := map[string]any{
				"country":        "JP",
				"email":          " Runner@Example.Test ",
				"password":       "password",
				"code_challenge": challenge,
				"data": map[string]any{
					"overseas_consent_version":  "overseas-2026-12-10",
					"document_consent_versions": currentDocumentVersions(),
				},
			}
			if name != "duplicate" {
				request["captcha_token"] = "test-captcha"
			}
			s.passwordAPI.HTTP = passwordTestHTTP(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodPost || r.URL.Path != "/auth/v1/signup" || r.URL.Query().Get("redirect_to") != "https://web.example.test/auth/callback?flow=signup&next=%2Fme%2Fprofile%3Fonboarding%3D1" ||
					r.Header.Get("Authorization") != "" || r.Header.Get("apikey") != "test-anon" {
					t.Fatal("unexpected signup relay")
				}
				var params auth.SignupParams
				if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
					t.Fatal(err)
				}
				proof, _ = params.Data[auth.SignupProofMetadataKey].(string)
				const scope = "v2.JP..0"
				signature, declared := strings.CutPrefix(proof, scope+".")
				_, _, valid := auth.VerifySignupProof(testProofSecret, "runner@example.test\x00"+scope, signature, time.Now())
				if params.Email != "runner@example.test" || params.Password != "password" || len(params.Data) != 3 || !declared || !valid ||
					params.CodeChallenge != challenge || params.CodeChallengeMethod != "s256" {
					t.Fatal("incorrect signup params")
				}
				if name == "duplicate" {
					if params.Captcha != nil {
						t.Fatal("unexpected captcha")
					}
					return passwordTestResponse(200, `{"user_metadata":{"tt_signup_proof":"`+proof+`"},"identities":[]}`)
				}
				if params.Captcha == nil || params.Captcha.Token != "test-captcha" {
					t.Fatal("captcha was not forwarded")
				}
				user := `{"user_metadata":{"tt_signup_proof":"` + proof + `","consent":"retain"},"identities":[{"identity_data":{"tt_signup_proof":"` + proof + `","email":"runner@example.test"}}]}`
				if name == "session" {
					user = `{"access_token":"test-access","refresh_token":"test-refresh","user":` + user + `}`
				}
				return passwordTestResponse(200, user)
			})
			body, err := json.Marshal(request)
			if err != nil {
				t.Fatal(err)
			}
			rec := passwordTestRequest(http.HandlerFunc(s.signup), signupPath, string(body))
			got := rec.Body.String()
			if rec.Code != 200 || checks != 1 || proof == "" || strings.Contains(got, proof) || strings.Contains(got, auth.SignupProofMetadataKey) {
				t.Fatalf("unexpected sanitized signup reply, status = %d", rec.Code)
			}
			// 新規（user）でも既存（duplicate）でも、応答は同じ固定形で、認証基盤の本文は漏れない。
			if name != "session" && strings.TrimSpace(got) != `{"status":"accepted"}` {
				t.Fatalf("signup reply must be the fixed shape, got %s", got)
			}
			if strings.Contains(got, "identities") || strings.Contains(got, "consent") || strings.Contains(got, "runner@example.test") {
				t.Fatalf("upstream signup body leaked: %s", got)
			}
			// セッションが返る設定では、トークンだけを渡してログインを続けられるようにする。
			if name == "session" && (!strings.Contains(got, `"access_token":"test-access"`) ||
				!strings.Contains(got, `"refresh_token":"test-refresh"`) || !strings.Contains(got, `"status":"accepted"`)) {
				t.Fatalf("session reply %s", got)
			}
		})
	}
}

func signPasswordTestHook(r *http.Request, body string) {
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(testHookKey))
	mac.Write([]byte("msg-test." + stamp + "." + body))
	r.Header.Set("webhook-id", "msg-test")
	r.Header.Set("webhook-timestamp", stamp)
	r.Header.Set("webhook-signature", "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
}

func passwordTestHook(handler http.Handler, provider, proof string, signed bool) int {
	return passwordTestHookForUser(handler, uuid.New(), provider, proof, signed)
}

func passwordTestHookForUser(handler http.Handler, userID uuid.UUID, provider, proof string, signed bool) int {
	body, _ := json.Marshal(map[string]any{"user": map[string]any{
		"id":            userID,
		"email":         " Runner@Example.TEST ",
		"app_metadata":  map[string]string{"provider": provider},
		"user_metadata": map[string]string{auth.SignupProofMetadataKey: proof},
	}})
	r := httptest.NewRequest(http.MethodPost, signupHookPath, strings.NewReader(string(body)))
	if signed {
		signPasswordTestHook(r, string(body))
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, r)
	return rec.Code
}

func TestSignupHookGate(t *testing.T) {
	s := passwordTestServer()
	var mu sync.Mutex
	consumed := map[[32]byte]bool{}
	s.consumeSignupProof = func(_ context.Context, digest [32]byte, _ time.Time) (bool, error) {
		mu.Lock()
		defer mu.Unlock()
		previous := consumed[digest]
		consumed[digest] = true
		return !previous, nil
	}
	h := NewRateLimiter(nil).Middleware(http.HandlerFunc(s.beforeUserCreated))
	makeProof := func(now time.Time) string {
		t.Helper()
		token, err := auth.NewSignupProof(testProofSecret, "runner@example.test", now)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	valid := makeProof(time.Now())
	statuses := make(chan int, 2)
	for range 2 {
		go func() { statuses <- passwordTestHook(h, "email", valid, true) }()
	}
	first, second := <-statuses, <-statuses
	if !((first == 200 && second == 400) || (first == 400 && second == 200)) {
		t.Fatalf("one-time gate: %d %d", first, second)
	}
	for _, proof := range []string{"", valid + "x", makeProof(time.Now().Add(-11 * time.Minute))} {
		if status := passwordTestHook(h, "email", proof, true); status != 400 {
			t.Fatalf("invalid proof status = %d", status)
		}
	}
	for range 35 {
		if status := passwordTestHook(h, "google", "", true); status != 200 {
			t.Fatalf("signed Google hook status = %d", status)
		}
	}
	if status := passwordTestHook(h, "google", "", false); status != 401 {
		t.Fatalf("unsigned hook status = %d", status)
	}
	s.consumeSignupProof = func(context.Context, [32]byte, time.Time) (bool, error) {
		return false, errors.New("test DB outage")
	}
	if status := passwordTestHook(h, "email", makeProof(time.Now()), true); status != 503 {
		t.Fatalf("store outage status = %d", status)
	}
	s.cfg.BeforeUserCreatedHookSecret = ""
	if status := passwordTestHook(h, "google", "", true); status != 404 {
		t.Fatalf("disabled hook status = %d", status)
	}
}

func TestSignupRateLimit(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })
	h := NewRateLimiter(nil).Middleware(ok)
	for i := 1; i <= 21; i++ {
		want := 200
		if i == 21 {
			want = 429
		}
		if got := passwordTestRequest(h, signupPath, "").Code; got != want {
			t.Fatalf("request %d: %d != %d", i, got, want)
		}
	}
}

func TestPasswordUpdateGate(t *testing.T) {
	for _, tt := range []struct {
		name         string
		current      string
		recoveryAge  time.Duration
		pwnedCount   int
		sessionState int
		upstream     int
		status       int
		lookup       bool
		relay        bool
		providers    []string
		passwordSet  bool
	}{
		{"success", "old-password", 0, 0, 200, 200, 204, true, true, nil, false},
		{"pwned", "old-password", 0, 2, 200, 200, 422, true, false, nil, false},
		{"unknown", "old-password", 0, -1, 200, 200, 503, true, false, nil, false},
		{"upstream error", "old-password", 0, 0, 200, 400, 422, true, true, nil, false},
		{"needs current", "", 0, 0, 200, 200, 422, false, false, nil, false},
		{"recent recovery", "", time.Minute, 0, 200, 200, 204, true, true, nil, false},
		{"old recovery", "", 2 * time.Hour, 0, 200, 200, 422, false, false, nil, false},
		{"revoked session", "old-password", 0, 0, 403, 200, 401, false, false, nil, false},
		// M-14: Google のみ（email 連携なし）の初めての設定は現在パスワード不要だが、
		// 漏洩照合は API で fail-closed に行う。
		{"google first password", "", 0, 0, 200, 200, 204, true, true, []string{"google"}, false},
		{"google first password pwned", "", 0, 2, 200, 200, 422, true, false, []string{"google"}, false},
		{"google first password unknown", "", 0, -1, 200, 200, 503, true, false, []string{"google"}, false},
		// email 連携済みなら現在パスワードが要る。不明（providers なし）も要る。
		{"google plus email needs current", "", 0, 0, 200, 200, 422, false, false, []string{"google", "email"}, false},
		// #2267: 設定しても providers に email は増えない。印があれば設定済みとして現在パスワードが要る。
		{"google password set needs current", "", 0, 0, 200, 200, 422, false, false, []string{"google"}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := passwordTestServer()
			checks, updates := 0, 0
			testPasswordCheck(s, tt.pwnedCount, &checks)
			verifier, err := auth.NewVerifier(testJWTKey, "", "authenticated")
			if err != nil {
				t.Fatal(err)
			}
			claims := jwt.MapClaims{
				"sub": uuid.NewString(), "session_id": uuid.NewString(), "aud": "authenticated",
				"exp": time.Now().Add(time.Hour).Unix(),
			}
			if tt.providers != nil {
				claims["app_metadata"] = map[string]any{"provider": tt.providers[0], "providers": tt.providers}
			}
			if tt.passwordSet {
				claims["user_metadata"] = map[string]any{"tt_password_set": true}
			}
			if tt.recoveryAge > 0 {
				claims["amr"] = []map[string]any{{"method": "recovery", "timestamp": time.Now().Add(-tt.recoveryAge).Unix()}}
			}
			token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(testJWTKey))
			if err != nil {
				t.Fatal(err)
			}
			s.authAdmin = auth.Admin{BaseURL: "https://auth.example.test", APIKey: "test-service-role",
				HTTP: passwordTestHTTP(func(r *http.Request) (*http.Response, error) {
					if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer "+token {
						t.Fatal("invalid session check")
					}
					return passwordTestResponse(tt.sessionState, "{}")
				}),
			}
			s.passwordAPI.HTTP = passwordTestHTTP(func(r *http.Request) (*http.Response, error) {
				updates++
				if r.Method != http.MethodPut || r.URL.Path != "/auth/v1/user" ||
					r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("apikey") != "test-anon" {
					t.Fatal("invalid password relay")
				}
				var payload auth.PasswordUpdate
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.Password != "password" || payload.CurrentPassword != tt.current || payload.Data["tt_password_set"] != true {
					t.Fatal("invalid password update payload")
				}
				return passwordTestResponse(tt.upstream, `{"message":"upstream private body"}`)
			})

			raw, err := json.Marshal(auth.PasswordUpdate{Password: "password", CurrentPassword: tt.current})
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest(http.MethodPost, "/v1/me/password", strings.NewReader(string(raw)))
			r.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			RequireAuth(verifier, nil, s.authAdmin)(http.HandlerFunc(s.updatePassword)).ServeHTTP(rec, r)
			if rec.Code != tt.status || (checks == 1) != tt.lookup || (updates == 1) != tt.relay ||
				strings.Contains(rec.Body.String(), "upstream private body") {
				t.Fatalf("status=%d body=%s checks=%d updates=%d", rec.Code, rec.Body.String(), checks, updates)
			}
		})
	}
}
