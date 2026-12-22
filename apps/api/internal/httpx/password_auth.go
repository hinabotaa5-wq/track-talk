package httpx

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/auth"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/hinata/track-talk/apps/api/internal/pwned"
)

const (
	signupRoute     = "/auth/signup"
	signupPath      = "/v1" + signupRoute
	signupHookPath  = "/internal/auth/before-user-created"
	passwordPwned   = "このパスワードは漏洩情報に含まれているため使えません。別のパスワードを設定してください。"
	authUnavailable = "いまは確認できません。しばらくしてからもう一度試してください"
)

type signupRequest struct {
	Email         string                     `json:"email"`
	Password      string                     `json:"password"`
	CaptchaToken  string                     `json:"captcha_token"`
	Data          map[string]json.RawMessage `json:"data"`
	CodeChallenge string                     `json:"code_challenge"`
	Country       string                     `json:"country"`
	State         string                     `json:"state"`
	AgeProof      string                     `json:"age_proof"`
}

func (s *Server) signup(w http.ResponseWriter, r *http.Request) {
	var in signupRequest
	if DecodeJSON(r, &in) != nil {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "入力内容を確認してください")
		return
	}
	now := time.Now()
	declaration, ok := s.validateSignupResidence(w, in, now)
	if !ok {
		return
	}
	email := auth.NormalizeSignupEmail(in.Email)
	if msg := ContactEmail(email); msg != "" {
		FieldError(w, map[string]string{"email": msg})
		return
	}
	if !validPasswordLength(w, in.Password) {
		return
	}
	if in.CodeChallenge != "" {
		digest, err := base64.RawURLEncoding.Strict().DecodeString(in.CodeChallenge)
		if err != nil || len(in.CodeChallenge) != 43 || len(digest) != 32 {
			Error(w, http.StatusUnprocessableEntity, "validation_error", "入力内容を確認してください")
			return
		}
	}
	data, valid := signupConsentData(in.Data, declaration.Country)
	if !valid {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "入力内容を確認してください")
		return
	}
	if !s.requireCleanPassword(w, r, in.Password) {
		return
	}
	if !s.passwordAuthConfigured() || s.cfg.WebBaseURL == "" || s.cfg.SignupProofSecret == "" {
		Error(w, http.StatusServiceUnavailable, "unavailable", authUnavailable)
		return
	}
	proof, err := declaration.newSignupProof(s.cfg.SignupProofSecret, email, now)
	if err != nil {
		Error(w, http.StatusServiceUnavailable, "unavailable", authUnavailable)
		return
	}
	data[auth.SignupProofMetadataKey] = proof
	params := auth.SignupParams{Email: email, Password: in.Password, Data: data}
	if in.CaptchaToken != "" {
		params.Captcha = &auth.SignupCaptcha{Token: in.CaptchaToken}
	}
	if in.CodeChallenge != "" {
		params.CodeChallenge = in.CodeChallenge
		params.CodeChallengeMethod = "s256"
	}
	// 確認リンクの戻り先はクッキーだけに頼らず、URL 自体に載せる。
	// 別ブラウザで開いても、期限切れ・失敗でも、戻り先と導線（登録）が分かるようにするため。
	redirect := strings.TrimRight(s.cfg.WebBaseURL, "/") + "/auth/callback?flow=signup&next=" + url.QueryEscape("/me/profile?onboarding=1")
	body, status, err := s.passwordAPI.Signup(r.Context(), redirect, params, proof)
	if err != nil || (status != http.StatusOK && status != http.StatusCreated) {
		writePasswordAuthError(w, status)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	// 新規でも既存のアドレスでも、応答は同じ形の固定文にする。認証基盤の本文をそのまま返すと、
	// 中身（identities など）で登録済みかどうかが分かってしまうため。
	// 確認メールなしでセッションが返る設定のときだけ、ログインを続けられるようトークンを渡す。
	var upstream struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	_ = json.Unmarshal(body, &upstream)
	if upstream.AccessToken != "" && upstream.RefreshToken != "" {
		JSON(w, http.StatusOK, map[string]any{
			"status":        "accepted",
			"access_token":  upstream.AccessToken,
			"refresh_token": upstream.RefreshToken,
		})
		return
	}
	JSON(w, http.StatusOK, map[string]any{"status": "accepted"})
}

const signupUSConsentMetadataKey = "us_document_consent_versions"

func signupConsentData(input map[string]json.RawMessage, country string) (map[string]any, bool) {
	out := make(map[string]any, len(input)+1)
	for name, raw := range input {
		switch name {
		case "overseas_consent_version":
			var version string
			if json.Unmarshal(raw, &version) != nil || version == "" {
				return nil, false
			}
			out[name] = version
		case "document_consent_versions":
			var versions map[string]string
			if json.Unmarshal(raw, &versions) != nil || !maps.Equal(versions, currentDocumentVersions()) {
				return nil, false
			}
			// 米国居住者は日本語文書への同意を取らない（英語化 R-01）。
			// 旧クライアントが送ってきても記録元として残さない。
			if country != "US" {
				out[name] = versions
			}
		case "locale":
			// 登録時の表示言語。プロフィール作成時の初期値と認証メールの言語に使う（R-23）。
			var locale string
			if json.Unmarshal(raw, &locale) != nil || (locale != "ja" && locale != "en") {
				return nil, false
			}
			out[name] = locale
		case signupUSConsentMetadataKey:
			var versions map[string]string
			if country != "US" || json.Unmarshal(raw, &versions) != nil || !maps.Equal(versions, usConsentVersions()) {
				return nil, false
			}
			out[name] = versions
		default:
			return nil, false
		}
	}
	if country == "US" && out[signupUSConsentMetadataKey] == nil {
		return nil, false
	}
	return out, true
}

func (s *Server) updatePassword(w http.ResponseWriter, r *http.Request) {
	var in auth.PasswordUpdate
	if DecodeJSON(r, &in) != nil {
		Error(w, http.StatusUnprocessableEntity, "validation_error", "入力内容を確認してください")
		return
	}
	if !validPasswordLength(w, in.Password) {
		return
	}
	identity, _ := userIdentity(r.Context())
	// Google のみでログインしている人の初めてのパスワード設定は、いまの
	// パスワードが存在しないので要求しない。その代わり漏洩照合はこの API で
	// fail-closed に行う（requireCleanPassword）。直接 updateUser する経路の
	// クライアント側 fail-open 照合に頼らない（M-14、PR #2228 はこの API を使う）。
	if in.CurrentPassword == "" && !identity.IsRecentRecovery(time.Now()) && !identity.HasNoPasswordProvider() {
		FieldError(w, map[string]string{"current_password": "いまのパスワードを入力してください"})
		return
	}
	if !s.requireCleanPassword(w, r, in.Password) {
		return
	}
	if !s.passwordAuthConfigured() {
		Error(w, http.StatusServiceUnavailable, "unavailable", authUnavailable)
		return
	}
	// 設定・変更の成功で印が付くよう、クライアント送信分は使わず固定値で上書きする（#2267）。
	in.Data = map[string]any{"tt_password_set": true}
	status, code, err := s.passwordAPI.Update(r.Context(), bearer(r), in)
	if err != nil || (status != http.StatusOK && status != http.StatusNoContent) {
		switch code {
		case "current_password_invalid", "current_password_mismatch":
			FieldError(w, map[string]string{"current_password": "いまのパスワードが違います。"})
		case "same_password":
			FieldError(w, map[string]string{"password": "いまのパスワードとは別のパスワードにしてください。"})
		default:
			writePasswordAuthError(w, status)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func validPasswordLength(w http.ResponseWriter, password string) bool {
	// Zod measures JavaScript string length in UTF-16 code units.
	if len(utf16.Encode([]rune(password))) >= 8 {
		return true
	}
	FieldError(w, map[string]string{"password": "パスワードは8文字以上で入力してください"})
	return false
}

func (s *Server) passwordAuthConfigured() bool {
	return strings.TrimSpace(s.passwordAPI.BaseURL) != "" &&
		strings.TrimSpace(s.passwordAPI.AnonKey) != "" && !s.authAdmin.Misconfigured()
}

func (s *Server) requireCleanPassword(w http.ResponseWriter, r *http.Request, password string) bool {
	switch s.pwnedPasswords.Check(r.Context(), password) {
	case pwned.Clean:
		return true
	case pwned.Pwned:
		Error(w, http.StatusUnprocessableEntity, "password_pwned", passwordPwned)
	default:
		Error(w, http.StatusServiceUnavailable, "pwned_check_unavailable", authUnavailable)
	}
	return false
}

func writePasswordAuthError(w http.ResponseWriter, status int) {
	switch status {
	case http.StatusTooManyRequests:
		Error(w, status, "rate_limited", rateLimitedMessage)
	case http.StatusUnauthorized, http.StatusForbidden:
		Error(w, status, "auth_rejected", "認証を確認できませんでした")
	case http.StatusBadRequest, http.StatusConflict, http.StatusUnprocessableEntity:
		Error(w, http.StatusUnprocessableEntity, "auth_rejected", "入力内容を確認してください")
	default:
		Error(w, http.StatusServiceUnavailable, "unavailable", authUnavailable)
	}
}

func (s *Server) beforeUserCreated(w http.ResponseWriter, r *http.Request) {
	if s.cfg.BeforeUserCreatedHookSecret == "" {
		http.NotFound(w, r)
		return
	}
	payload, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	now := time.Now()
	if err != nil || !auth.VerifyAuthHook(s.cfg.BeforeUserCreatedHookSecret, r.Header, payload, now) {
		Error(w, http.StatusUnauthorized, "unauthorized", "Invalid webhook signature.")
		return
	}
	var event struct {
		User struct {
			ID          uuid.UUID `json:"id"`
			Email       string    `json:"email"`
			AppMetadata struct {
				Provider string `json:"provider"`
			} `json:"app_metadata"`
			UserMetadata json.RawMessage `json:"user_metadata"`
		} `json:"user"`
	}
	if json.Unmarshal(payload, &event) != nil || event.User.AppMetadata.Provider == "" {
		rejectSignupHook(w, http.StatusBadRequest)
		return
	}
	if event.User.AppMetadata.Provider == "email" {
		var metadata struct {
			Proof string `json:"tt_signup_proof"`
		}
		if json.Unmarshal(event.User.UserMetadata, &metadata) != nil {
			rejectSignupHook(w, http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		consumed, err := s.consumeEmailSignup(ctx, event.User.ID, event.User.Email, metadata.Proof, now)
		if err != nil {
			slog.Warn("signup proof store unavailable")
			rejectSignupHook(w, http.StatusServiceUnavailable)
			return
		}
		if !consumed {
			rejectSignupHook(w, http.StatusBadRequest)
			return
		}
	}
	JSON(w, http.StatusOK, struct{}{})
}

func rejectSignupHook(w http.ResponseWriter, status int) {
	JSON(w, status, map[string]any{"error": map[string]any{
		"http_code": status,
		"message":   "This signup request could not be verified.",
	}})
}

func (s *Server) storeSignupProofConsumption(ctx context.Context, digest [32]byte, expiry time.Time) (bool, error) {
	return insertSignupProofConsumption(ctx, s.pool, digest, expiry)
}

func insertSignupProofConsumption(ctx context.Context, q db.DBTX, digest [32]byte, expiry time.Time) (bool, error) {
	result, err := q.Exec(ctx, `
		WITH expired AS (
			DELETE FROM public.signup_proof_consumptions WHERE expires_at <= statement_timestamp()
		)
		INSERT INTO public.signup_proof_consumptions (jti_sha256, expires_at)
		SELECT $1, $2::timestamptz WHERE $2::timestamptz > statement_timestamp()
		ON CONFLICT (jti_sha256) DO NOTHING`, digest[:], expiry)
	return err == nil && result.RowsAffected() == 1, err
}
