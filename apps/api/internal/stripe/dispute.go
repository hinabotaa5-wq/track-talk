package stripe

import (
	"context"
	"net/url"
	"sort"
)

// Dispute は Stripe の dispute オブジェクトのうち証拠提出の応答で使う部分。
type Dispute struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Amount int64  `json:"amount"`
}

// SubmitDisputeEvidence は dispute へ証拠を提出する（POST /v1/disputes/{id}、
// evidence[...] フォーム）。evidence のキーは Stripe の証拠フィールド名
// （uncategorized_text 等）、値は提出文。submit=true を付けると提出が確定する
// ため、呼び出し側はテストモード確認などの提出可否を先に判定すること
// （US配線 A17 では本番キーでの提出を呼び出し側で禁止している）。
func (c Client) SubmitDisputeEvidence(ctx context.Context, disputeID string, evidence map[string]string, idempotencyKey string) (Dispute, error) {
	form := url.Values{}
	keys := make([]string, 0, len(evidence))
	for k := range evidence {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		form.Set("evidence["+k+"]", evidence[k])
	}
	form.Set("submit", "true")
	var d Dispute
	err := c.post(ctx, "/v1/disputes/"+url.PathEscape(disputeID), form, idempotencyKey, &d)
	return d, err
}
