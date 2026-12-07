package httpx_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/auth"
	"github.com/hinata/track-talk/apps/api/internal/config"
)

func TestSignupHookConsumesProofAcrossServers(t *testing.T) {
	const secret = "test-shared-signup-proof"
	hookKey := []byte("test-shared-hook-key")
	configure := func(cfg *config.Config) {
		cfg.SignupProofSecret = secret
		cfg.BeforeUserCreatedHookSecret = "v1,whsec_" + base64.StdEncoding.EncodeToString(hookKey)
	}
	first := setupConfig(t, configure)
	second := setupConfig(t, configure)
	proof, err := auth.NewSignupProof(secret, "runner@example.test", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(map[string]any{"user": map[string]any{
		"email":         "Runner@Example.Test",
		"app_metadata":  map[string]string{"provider": "email"},
		"user_metadata": map[string]string{auth.SignupProofMetadataKey: proof},
	}})
	if err != nil {
		t.Fatal(err)
	}
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, hookKey)
	mac.Write([]byte("msg-db-test." + stamp + "."))
	mac.Write(body)
	signature := "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
	start := make(chan struct{})
	statuses := make(chan int, 2)
	for _, h := range []http.Handler{first, second} {
		go func(h http.Handler) {
			r := httptest.NewRequest(http.MethodPost, "/internal/auth/before-user-created", strings.NewReader(string(body)))
			r.Header.Set("webhook-id", "msg-db-test")
			r.Header.Set("webhook-timestamp", stamp)
			r.Header.Set("webhook-signature", signature)
			<-start
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			statuses <- rec.Code
		}(h)
	}
	close(start)
	a, b := <-statuses, <-statuses
	if !((a == 200 && b == 400) || (a == 400 && b == 200)) {
		t.Fatalf("only one API instance should consume the proof: %d %d", a, b)
	}
}
