package auth

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const SignupProofMetadataKey = "tt_signup_proof"

func NormalizeSignupEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

func NewSignupProof(secret, email string, now time.Time) (string, error) {
	if secret == "" || NormalizeSignupEmail(email) == "" {
		return "", errors.New("signup proof is unavailable")
	}
	var jti [16]byte
	if _, err := rand.Read(jti[:]); err != nil {
		return "", err
	}
	prefix := "v1." + strconv.FormatInt(now.Add(10*time.Minute).Unix(), 10) + "." + base64.RawURLEncoding.EncodeToString(jti[:])
	return prefix + "." + base64.RawURLEncoding.EncodeToString(signupProofSignature(secret, email, prefix)), nil
}

func VerifySignupProof(secret, email, proof string, now time.Time) ([32]byte, time.Time, bool) {
	var zero [32]byte
	if secret == "" || NormalizeSignupEmail(email) == "" || len(proof) > 128 {
		return zero, time.Time{}, false
	}
	prefix, signatureText, _ := strings.CutLast(proof, ".")
	fields := strings.Split(prefix, ".")
	if len(fields) != 3 || fields[0] != "v1" {
		return zero, time.Time{}, false
	}
	encoding := base64.RawURLEncoding.Strict()
	signature, err := encoding.DecodeString(signatureText)
	if err != nil || !hmac.Equal(signature, signupProofSignature(secret, email, prefix)) {
		return zero, time.Time{}, false
	}
	expiry, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || expiry <= now.Unix() {
		return zero, time.Time{}, false
	}
	jti, err := encoding.DecodeString(fields[2])
	if err != nil || len(jti) != 16 {
		return zero, time.Time{}, false
	}
	return sha256.Sum256(jti), time.Unix(expiry, 0), true
}

func signupProofSignature(secret, email, prefix string) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(NormalizeSignupEmail(email) + "\x00" + prefix))
	return mac.Sum(nil)
}

// VerifyAuthHook checks the Standard Webhooks signature over the original request bytes.
func VerifyAuthHook(secret string, headers http.Header, payload []byte, now time.Time) bool {
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(strings.TrimPrefix(secret, "v1,"), "whsec_"))
	id := headers.Get("webhook-id")
	rawTimestamp := headers.Get("webhook-timestamp")
	timestamp, tsErr := strconv.ParseInt(rawTimestamp, 10, 64)
	if err != nil || len(key) == 0 || id == "" || strings.Contains(id, ".") || tsErr != nil ||
		timestamp < now.Unix()-300 || timestamp > now.Unix()+300 {
		return false
	}

	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + rawTimestamp + "."))
	mac.Write(payload)
	expected := mac.Sum(nil)
	for _, value := range headers.Values("webhook-signature") {
		for _, entry := range strings.Fields(value) {
			version, text, _ := strings.Cut(entry, ",")
			signature, err := base64.StdEncoding.DecodeString(text)
			if version == "v1" && err == nil && hmac.Equal(signature, expected) {
				return true
			}
		}
	}
	return false
}

// RemoveSignupProof preserves GoTrue's JSON shape while omitting the proof wherever
// GoTrue copies signup metadata, including nested users and identities.
func RemoveSignupProof(raw []byte, proof string) ([]byte, error) {
	clean, err := stripProofJSON(raw)
	if err != nil || bytes.Contains(clean, []byte(SignupProofMetadataKey)) ||
		(proof != "" && bytes.Contains(clean, []byte(proof))) {
		return nil, errors.New("invalid signup response")
	}
	return clean, nil
}
