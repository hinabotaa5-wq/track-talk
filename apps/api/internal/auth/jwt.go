package auth

import (
	"fmt"
	"time"

	"github.com/MicahParks/keyfunc/v3"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

type Verifier struct {
	secret []byte
	aud    string
	issuer string
	jwks   keyfunc.Keyfunc
}

type Identity struct {
	UserID uuid.UUID
	// Email はログインに使うメールアドレス（Supabase の JWT の email）。ないこともある。
	Email string
	// AAL は Supabase の JWT の aal。二段階認証を済ませたログインなら "aal2"。
	AAL string
	// SessionID は Supabase の JWT の session_id。このトークンを発行したログインのセッション。
	SessionID string
	Provider  string
	// Providers は app_metadata.providers（連携済みのログイン方法）。
	// 空のときは不明として扱い、パスワード有無の判定には使わない。
	Providers []string
	// SignupLocale は登録時に user_metadata へ入れた表示言語（ja / en、R-23）。
	SignupLocale string
	// PasswordSet は user_metadata.tt_password_set（パスワード設定・変更の成功時に付ける印）。
	// Google起点の人はパスワードを設定しても providers に email が増えないため、この印で補う（#2267）。
	// user_metadata は本人が書き換え可能なので、セキュリティ境界にはしない。
	PasswordSet bool
	recoveryAt  time.Time
}

func NewVerifier(secret, supabaseURL, aud string) (*Verifier, error) {
	v := &Verifier{secret: []byte(secret), aud: aud}
	if supabaseURL != "" {
		base := trimSlash(supabaseURL)
		v.issuer = base + "/auth/v1"
		jwksURL := v.issuer + "/.well-known/jwks.json"
		kf, err := keyfunc.NewDefault([]string{jwksURL})
		if err != nil {
			if len(secret) == 0 {
				return nil, fmt.Errorf("jwks: %w", err)
			}
		} else {
			v.jwks = kf
		}
	}
	return v, nil
}

func (v *Verifier) ParseIdentity(tokenString string) (Identity, error) {
	claims, err := v.parseClaims(tokenString)
	if err != nil {
		return Identity{}, err
	}
	sub, _ := claims["sub"].(string)
	id, err := uuid.Parse(sub)
	if err != nil {
		return Identity{}, fmt.Errorf("invalid sub")
	}
	identity := Identity{UserID: id}
	identity.Email, _ = claims["email"].(string)
	identity.AAL, _ = claims["aal"].(string)
	identity.SessionID, _ = claims["session_id"].(string)
	if metadata, ok := claims["app_metadata"].(map[string]any); ok {
		identity.Provider, _ = metadata["provider"].(string)
		if providers, ok := metadata["providers"].([]any); ok {
			for _, provider := range providers {
				if name, ok := provider.(string); ok && name != "" {
					identity.Providers = append(identity.Providers, name)
				}
			}
		}
	}
	if metadata, ok := claims["user_metadata"].(map[string]any); ok {
		if locale, _ := metadata["locale"].(string); locale == "ja" || locale == "en" {
			identity.SignupLocale = locale
		}
		identity.PasswordSet, _ = metadata["tt_password_set"].(bool)
	}
	if entries, ok := claims["amr"].([]any); ok {
		for _, entry := range entries {
			method, ok := entry.(map[string]any)
			if !ok || method["method"] != "recovery" {
				continue
			}
			if timestamp, ok := method["timestamp"].(float64); ok {
				at := time.Unix(int64(timestamp), 0)
				if at.After(identity.recoveryAt) {
					identity.recoveryAt = at
				}
			}
		}
	}
	return identity, nil
}

// HasNoPasswordProvider は、連携済みログイン方法が分かっていて、その中に
// メール＋パスワード（email）が無く、パスワード設定済みの印も無いときだけ true。
// Google のみでログインしている人が初めてパスワードを設定する場面の判定に使う。
// 設定しても providers に email は増えないため、印がある人は設定済みとして扱う（#2267）。
// 不明（空）は false。
func (i Identity) HasNoPasswordProvider() bool {
	if i.PasswordSet || len(i.Providers) == 0 {
		return false
	}
	for _, provider := range i.Providers {
		if provider == "email" {
			return false
		}
	}
	return true
}

func (i Identity) IsRecentRecovery(now time.Time) bool {
	return !i.recoveryAt.After(now) && now.Sub(i.recoveryAt) <= time.Hour
}

func (v *Verifier) parseClaims(tokenString string) (jwt.MapClaims, error) {
	opts := []jwt.ParserOption{
		jwt.WithValidMethods([]string{"HS256", "RS256", "ES256", "EdDSA"}),
		jwt.WithExpirationRequired(),
	}
	if v.issuer != "" {
		opts = append(opts, jwt.WithIssuer(v.issuer))
	}
	parser := jwt.NewParser(opts...)
	token, err := parser.Parse(tokenString, func(t *jwt.Token) (any, error) {
		if t.Method.Alg() == jwt.SigningMethodHS256.Alg() {
			if len(v.secret) == 0 {
				return nil, fmt.Errorf("hs256 secret not configured")
			}
			return v.secret, nil
		}
		if v.jwks == nil {
			return nil, fmt.Errorf("jwks not configured")
		}
		return v.jwks.Keyfunc(t)
	})
	if err != nil {
		return nil, err
	}
	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok || !token.Valid {
		return nil, fmt.Errorf("invalid token")
	}
	if v.aud != "" && !audienceOK(claims, v.aud) {
		return nil, fmt.Errorf("invalid audience")
	}
	return claims, nil
}

func audienceOK(claims jwt.MapClaims, want string) bool {
	switch aud := claims["aud"].(type) {
	case string:
		return aud == want
	case []any:
		for _, a := range aud {
			if s, ok := a.(string); ok && s == want {
				return true
			}
		}
	}
	return false
}

func trimSlash(s string) string {
	for len(s) > 0 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	return s
}
