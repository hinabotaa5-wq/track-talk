package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
)

type PasswordAPI struct {
	BaseURL string
	AnonKey string
	HTTP    *http.Client
}

type SignupParams struct {
	Email               string         `json:"email"`
	Password            string         `json:"password"`
	Data                map[string]any `json:"data"`
	Captcha             *SignupCaptcha `json:"gotrue_meta_security,omitempty"`
	CodeChallenge       string         `json:"code_challenge,omitempty"`
	CodeChallengeMethod string         `json:"code_challenge_method,omitempty"`
}

type SignupCaptcha struct {
	Token string `json:"captcha_token"`
}

type PasswordUpdate struct {
	Password        string `json:"password"`
	CurrentPassword string `json:"current_password,omitempty"`
	// Data は user_metadata への追加。パスワード設定済みの印に使う（#2267）。
	Data map[string]any `json:"data,omitempty"`
}

func (a PasswordAPI) Signup(ctx context.Context, redirect string, params SignupParams, proof string) ([]byte, int, error) {
	res, err := a.request(ctx, http.MethodPost, "/signup?"+url.Values{"redirect_to": {redirect}}.Encode(), "", params)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusCreated {
		return nil, res.StatusCode, nil
	}
	const maxResponse = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxResponse+1))
	if err != nil || len(raw) > maxResponse {
		return nil, 0, errors.New("signup response unavailable")
	}
	clean, err := RemoveSignupProof(raw, proof)
	return clean, res.StatusCode, err
}

func (a PasswordAPI) Update(ctx context.Context, token string, params PasswordUpdate) (int, string, error) {
	res, err := a.request(ctx, http.MethodPut, "/user", token, params)
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusBadRequest && res.StatusCode != http.StatusUnprocessableEntity {
		return res.StatusCode, "", nil
	}
	var upstream struct {
		Code string `json:"error_code"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 4<<10)).Decode(&upstream) != nil {
		return res.StatusCode, "", nil
	}
	return res.StatusCode, upstream.Code, nil
}

func (a PasswordAPI) request(ctx context.Context, method, path, token string, params any) (*http.Response, error) {
	body, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, trimSlash(a.BaseURL)+"/auth/v1"+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("apikey", a.AnonKey)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return (Admin{HTTP: a.HTTP}).httpClient().Do(req)
}

func stripProofJSON(raw []byte) ([]byte, error) {
	var response map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&response); err != nil || response == nil || !json.Valid(raw) {
		return nil, errors.New("invalid signup response")
	}
	stripSignupProof(response)
	return json.Marshal(response)
}

func stripSignupProof(value any) {
	switch node := value.(type) {
	case map[string]any:
		delete(node, SignupProofMetadataKey)
		for _, child := range node {
			stripSignupProof(child)
		}
	case []any:
		for _, child := range node {
			stripSignupProof(child)
		}
	}
}
