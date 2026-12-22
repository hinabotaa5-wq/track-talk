// Package openai は、OpenAI の Responses API に文だけのプロンプトを送り、決めた形（JSON スキーマ）の
// JSON を受け取る。翻訳（海外コーチとのやり取り・コーチプロフィール）に使う（感覚メモのまとめは internal/claude のまま）。
//
// 標準ライブラリの net/http だけで呼ぶ。使うのは POST /responses の1本だけで、SDK を足すほどの
// 機能（ストリーミング・ツール・ファイル）は要らないため。
//
// 送る設定は次で固定する。
//   - reasoning.effort = "none"：翻訳は深く考えなくてよい。既定（medium）に任せず明示する。"minimal" は存在しないので使わない。
//   - store = false：Responses API は既定で応答オブジェクトを保持するため、保持させない。
//     これは Zero Data Retention（事前承認制）ではない。不正利用監視のログは OpenAI 側の方針で保持され得る。
//   - text.format = json_schema（strict）：スキーマに合う JSON だけを返させる。
//   - temperature・top_p・top_logprobs は渡さない（推論設定と衝突するため）。
//
// エラーには応答本文を含めない（本文に原文の一部が入り得るため、ログに残さない）。
package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// DefaultModel は翻訳の既定モデル（2026-12-23 運営者決定）。TRANSLATION_MODEL で上書きできる。
const DefaultModel = "gpt-6.1-terra"

// DefaultEndpoint は本物の API。
const DefaultEndpoint = "https://api.openai.com/v1"

// ReasoningEffort は翻訳で送る推論の強さ。Terra は "none" を受け付ける。
const ReasoningEffort = "none"

// SchemaName は text.format に付ける名前（英数字・_・- のみ）。
const SchemaName = "translation"

// maxResponseBytes は応答本文を読む上限。訳は最大でも数万字なので十分に大きい。
const maxResponseBytes = 4 << 20

var (
	// ErrRateLimited は、回数の上限（429）や混雑（503）で断られたとき。時間をおけば作れる。
	ErrRateLimited = errors.New("openai rate limit")
	// ErrRefusal は、モデルが生成を拒否したとき（refusal の内容、または content_filter で打ち切り）。
	ErrRefusal = errors.New("openai refusal")
	// ErrTruncated は、出力上限で途中で切れたとき（incomplete: max_output_tokens）。
	ErrTruncated = errors.New("openai truncated")
	// ErrNoKey は API キーが無いとき。呼び出し側はキーが無ければ呼ばないが、念のため送らずに止める。
	ErrNoKey = errors.New("openai api key is not set")
)

// Usage は1回の呼び出しで使ったトークン数。OutputTokens は推論の分を含む（推論は出力として課金される）。
type Usage struct {
	Model             string
	InputTokens       int64
	CachedInputTokens int64
	OutputTokens      int64
	ReasoningTokens   int64
}

type Client struct {
	Key   string
	Model string
	// MaxOutputTokens は返事（推論の分を含む）の上限。
	MaxOutputTokens int64
	// Endpoint はテストで OpenAI の代わりのサーバーに向けるためのもの。空なら本物の API。
	Endpoint string
	// HTTP は差し替え用。nil なら http.DefaultClient（タイムアウトは呼び出し側の context で切る）。
	HTTP *http.Client
	// OnUsage は、API が応答を返した呼び出しごとに、応答のモデルと使ったトークン数を渡す。
	// 拒否・出力上限で切れた・本文なしの応答も課金されるので渡す。nil なら何もしない。
	OnUsage func(ctx context.Context, usage Usage)
}

type inputContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type inputMessage struct {
	Role    string         `json:"role"`
	Content []inputContent `json:"content"`
}

type textFormat struct {
	Type   string         `json:"type"`
	Name   string         `json:"name"`
	Schema map[string]any `json:"schema"`
	Strict bool           `json:"strict"`
}

// Request は POST /responses の本文。テストが組み立て結果を確かめられるよう公開する。
type Request struct {
	Model           string         `json:"model"`
	Input           []inputMessage `json:"input"`
	Reasoning       reasoning      `json:"reasoning"`
	Store           bool           `json:"store"`
	MaxOutputTokens int64          `json:"max_output_tokens,omitempty"`
	Text            struct {
		Format textFormat `json:"format"`
	} `json:"text"`
}

type reasoning struct {
	Effort string `json:"effort"`
}

type response struct {
	Model             string `json:"model"`
	Status            string `json:"status"`
	IncompleteDetails *struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details"`
	Output []struct {
		Type    string `json:"type"`
		Content []struct {
			Type    string `json:"type"`
			Text    string `json:"text"`
			Refusal string `json:"refusal"`
		} `json:"content"`
	} `json:"output"`
	Usage *struct {
		InputTokens        int64 `json:"input_tokens"`
		InputTokensDetails struct {
			CachedTokens int64 `json:"cached_tokens"`
		} `json:"input_tokens_details"`
		OutputTokens        int64 `json:"output_tokens"`
		OutputTokensDetails struct {
			ReasoningTokens int64 `json:"reasoning_tokens"`
		} `json:"output_tokens_details"`
	} `json:"usage"`
}

// BuildRequest は送る本文を組み立てる。model が空なら DefaultModel。
func (c Client) BuildRequest(prompt string, schema map[string]any) Request {
	model := strings.TrimSpace(c.Model)
	if model == "" {
		model = DefaultModel
	}
	req := Request{
		Model:           model,
		Input:           []inputMessage{{Role: "user", Content: []inputContent{{Type: "input_text", Text: prompt}}}},
		Reasoning:       reasoning{Effort: ReasoningEffort},
		Store:           false,
		MaxOutputTokens: c.MaxOutputTokens,
	}
	req.Text.Format = textFormat{Type: "json_schema", Name: SchemaName, Schema: schema, Strict: true}
	return req
}

// GenerateJSON は、prompt を送り、schema の形の JSON の文字列を返す。
// 失敗は呼び出し側が回数に数えて、自動ではやり直さない。
func (c Client) GenerateJSON(ctx context.Context, prompt string, schema map[string]any) (string, error) {
	if strings.TrimSpace(c.Key) == "" {
		return "", ErrNoKey
	}
	req := c.BuildRequest(prompt, schema)
	body, err := json.Marshal(req)
	if err != nil {
		return "", fmt.Errorf("openai: encode request: %w", err)
	}
	endpoint := strings.TrimRight(c.Endpoint, "/")
	if endpoint == "" {
		endpoint = DefaultEndpoint
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/responses", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("openai: new request: %w", err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+c.Key)
	httpReq.Header.Set("Content-Type", "application/json")
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(httpReq)
	if err != nil {
		// context の時間切れ・取り消しは errors.Is で判別できるよう包む。URL 以外の本文は含まれない。
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", fmt.Errorf("openai: request: %w", ctxErr)
		}
		return "", errors.New("openai: request failed")
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes))
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", fmt.Errorf("openai: read response: %w", ctxErr)
		}
		return "", errors.New("openai: read response failed")
	}
	if res.StatusCode == http.StatusTooManyRequests || res.StatusCode == http.StatusServiceUnavailable {
		return "", fmt.Errorf("%w: %d", ErrRateLimited, res.StatusCode)
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		// 本文（エラーの説明）は記録しない。入力の一部が引用されることがあるため。
		return "", fmt.Errorf("openai: status %d", res.StatusCode)
	}
	var out response
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", errors.New("openai: response is not json")
	}
	if c.OnUsage != nil && out.Usage != nil {
		used := out.Model
		if used == "" {
			used = req.Model
		}
		c.OnUsage(ctx, Usage{
			Model:             used,
			InputTokens:       out.Usage.InputTokens,
			CachedInputTokens: out.Usage.InputTokensDetails.CachedTokens,
			OutputTokens:      out.Usage.OutputTokens,
			ReasoningTokens:   out.Usage.OutputTokensDetails.ReasoningTokens,
		})
	}
	var text strings.Builder
	for _, item := range out.Output {
		if item.Type != "message" {
			continue
		}
		for _, part := range item.Content {
			switch part.Type {
			case "refusal":
				return "", ErrRefusal
			case "output_text":
				text.WriteString(part.Text)
			}
		}
	}
	switch out.Status {
	case "completed":
	case "incomplete":
		reason := ""
		if out.IncompleteDetails != nil {
			reason = out.IncompleteDetails.Reason
		}
		switch reason {
		case "max_output_tokens":
			return "", ErrTruncated
		case "content_filter":
			return "", ErrRefusal
		default:
			return "", fmt.Errorf("openai: incomplete response (%s)", sanitizeToken(reason))
		}
	default:
		return "", fmt.Errorf("openai: response status %s", sanitizeToken(out.Status))
	}
	if strings.TrimSpace(text.String()) == "" {
		return "", errors.New("openai response に本文がありません")
	}
	return text.String(), nil
}

// sanitizeToken は状態名などの短い識別子だけを残す（本文が混ざってもログに出さない）。
func sanitizeToken(s string) string {
	if len(s) > 40 {
		s = s[:40]
	}
	for _, r := range s {
		if !(r == '_' || r == '-' || ('a' <= r && r <= 'z') || ('A' <= r && r <= 'Z') || ('0' <= r && r <= '9')) {
			return "unknown"
		}
	}
	if s == "" {
		return "unknown"
	}
	return s
}
