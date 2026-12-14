// Package ttm は会計円換算に使う三菱UFJ銀行公表の仲値（TTM）の
// 保存と参照を担う（Issue #1754 §5-2）。
//
// 取得方式は運営者判断（2026-12-14、推奨案）で手動取込に固定する:
// 運営者が公表値を CSV で取り込む。自動取得（スクレイピング）と
// 課金 API は使わない（無料前提、利用条件未確認の自動取得をしない）。
// 表示用月次レート（pricingrates、日銀）とは出典・用途を分離し、
// ここで扱う値は会計換算専用である。
package ttm

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SourceMUFG は ttm_rates.source の固定値。出典は三菱UFJ銀行公表の仲値のみ。
const SourceMUFG = "mufg"

// MaxFallbackDays は休日・公表なし日に直近公表日値を使ってよい上限日数。
// 年末年始・大型連休でも公表間隔はこれを超えない想定で、超えたら
// 古い値を黙って使わず未取得として扱う（イベントは記録せず漏れ検出に残す）。
const MaxFallbackDays = 14

var (
	// ErrUnavailable は適用できる TTM が無い（未取込・古すぎる）ことを表す。
	ErrUnavailable = errors.New("ttm: no applicable rate")
	// ErrConflict は既存の公表日値と異なる値の取込を表す。訂正は黙って
	// 上書きせず、取込全体を止めて運営者が確認する。
	ErrConflict = errors.New("ttm: conflicting rate for published date")
)

// Rate は公表日1件分の仲値。RateMicros は1通貨単位あたりマイクロ円。
type Rate struct {
	Currency    string
	PublishedOn time.Time // 日付のみ（UTC 00:00）
	RateMicros  int64
	Source      string
	ImportedAt  time.Time
}

// JST は公表日判定の基準タイムゾーン。計上日は JST の暦日で決める。
var JST = time.FixedZone("JST", 9*60*60)

// BookingDate は計上時刻の JST 暦日（UTC 00:00 に正規化）を返す。
func BookingDate(at time.Time) time.Time {
	j := at.In(JST)
	return time.Date(j.Year(), j.Month(), j.Day(), 0, 0, 0, 0, time.UTC)
}

// ParseCSV は手動取込 CSV を読む。形式は
// currency,published_on,rate の3列で、rate は円建て仲値の十進表記
// （例: USD,2026-12-11,155.50）。浮動小数点を使わずマイクロ円へ
// 正確に変換する。個人情報は含めない（この3列以外は受け付けない）。
func ParseCSV(r io.Reader) ([]Rate, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = 3
	cr.TrimLeadingSpace = true
	rows, err := cr.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("ttm: read csv: %w", err)
	}
	var out []Rate
	seen := map[string]int64{}
	for i, row := range rows {
		line := i + 1
		if i == 0 && strings.EqualFold(strings.TrimSpace(row[0]), "currency") {
			continue // header
		}
		currency := strings.ToUpper(strings.TrimSpace(row[0]))
		if currency != "USD" && currency != "GBP" {
			return nil, fmt.Errorf("ttm: line %d: currency must be USD or GBP", line)
		}
		published, err := time.Parse("2006-01-02", strings.TrimSpace(row[1]))
		if err != nil {
			return nil, fmt.Errorf("ttm: line %d: published_on must be YYYY-MM-DD", line)
		}
		micros, err := ParseRateMicros(strings.TrimSpace(row[2]))
		if err != nil {
			return nil, fmt.Errorf("ttm: line %d: %w", line, err)
		}
		key := currency + "/" + published.Format("2006-01-02")
		if prev, ok := seen[key]; ok {
			if prev != micros {
				return nil, fmt.Errorf("ttm: line %d: %w", line, ErrConflict)
			}
			continue
		}
		seen[key] = micros
		out = append(out, Rate{
			Currency: currency, PublishedOn: published,
			RateMicros: micros, Source: SourceMUFG,
		})
	}
	if len(out) == 0 {
		return nil, errors.New("ttm: csv has no rate rows")
	}
	return out, nil
}

// ParseRateMicros は "155.50" のような円建て十進表記をマイクロ円へ
// 変換する。小数部は6桁まで、範囲は 1円超 1000円未満に限る
// （桁取り違え・通貨取り違えの検出）。
func ParseRateMicros(s string) (int64, error) {
	whole, frac, hasFrac := strings.Cut(s, ".")
	if whole == "" || len(frac) > 6 || (hasFrac && frac == "") {
		return 0, fmt.Errorf("rate %q is not a decimal yen value", s)
	}
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || w < 0 {
		return 0, fmt.Errorf("rate %q is not a decimal yen value", s)
	}
	var f int64
	if frac != "" {
		f, err = strconv.ParseInt(frac+strings.Repeat("0", 6-len(frac)), 10, 64)
		if err != nil {
			return 0, fmt.Errorf("rate %q is not a decimal yen value", s)
		}
	}
	micros := w*1_000_000 + f
	if micros <= 1_000_000 || micros >= 1_000_000_000 {
		return 0, fmt.Errorf("rate %q out of range", s)
	}
	return micros, nil
}

// FormatRate はマイクロ円を CSV 取込と同じ十進表記へ戻す（出力用）。
func FormatRate(micros int64) string {
	whole := micros / 1_000_000
	frac := strings.TrimRight(fmt.Sprintf("%06d", micros%1_000_000), "0")
	if frac == "" {
		return strconv.FormatInt(whole, 10)
	}
	return fmt.Sprintf("%d.%s", whole, frac)
}

// Lookup は計上日（JST）に適用する TTM を返す。公表日が計上日以前で
// 最も新しい値を選び、休日・公表なし日は直近公表日値を使う。
// MaxFallbackDays より古い値しか無い場合は ErrUnavailable。
func Lookup(ctx context.Context, pool *pgxpool.Pool, currency string, at time.Time) (Rate, error) {
	if currency == "JPY" {
		return Rate{Currency: "JPY", RateMicros: 1_000_000, Source: SourceMUFG}, nil
	}
	booking := BookingDate(at)
	var rate Rate
	err := pool.QueryRow(ctx, `
		SELECT currency, published_on, rate_micros, source, imported_at
		FROM ttm_rates
		WHERE currency = $1 AND published_on <= $2::date
		  AND published_on >= $2::date - $3::integer
		ORDER BY published_on DESC
		LIMIT 1`, currency, booking, MaxFallbackDays).
		Scan(&rate.Currency, &rate.PublishedOn, &rate.RateMicros, &rate.Source, &rate.ImportedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Rate{}, ErrUnavailable
	}
	if err != nil {
		return Rate{}, err
	}
	return rate, nil
}

// Import は取込行を1トランザクションで保存する。同一公表日の同値は
// 冪等に数え、異なる値は ErrConflict で全体を止める（上書きしない）。
// 未来日（JST の今日より後）の公表日は受け付けない。
func Import(ctx context.Context, pool *pgxpool.Pool, rates []Rate, now time.Time) (inserted, duplicates int, err error) {
	today := BookingDate(now)
	for _, rate := range rates {
		if rate.PublishedOn.After(today) {
			return 0, 0, fmt.Errorf("ttm: published_on %s is in the future",
				rate.PublishedOn.Format("2006-01-02"))
		}
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, rate := range rates {
		tag, err := tx.Exec(ctx, `
			INSERT INTO ttm_rates (currency, published_on, rate_micros, source)
			VALUES ($1, $2::date, $3, $4)
			ON CONFLICT (currency, published_on) DO NOTHING`,
			rate.Currency, rate.PublishedOn, rate.RateMicros, SourceMUFG)
		if err != nil {
			return 0, 0, err
		}
		if tag.RowsAffected() == 1 {
			inserted++
			continue
		}
		var existing int64
		if err := tx.QueryRow(ctx, `
			SELECT rate_micros FROM ttm_rates
			WHERE currency = $1 AND published_on = $2::date`,
			rate.Currency, rate.PublishedOn).Scan(&existing); err != nil {
			return 0, 0, err
		}
		if existing != rate.RateMicros {
			return 0, 0, fmt.Errorf("ttm: %s %s: %w",
				rate.Currency, rate.PublishedOn.Format("2006-01-02"), ErrConflict)
		}
		duplicates++
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, 0, err
	}
	return inserted, duplicates, nil
}

// List は保存済み TTM を公表日の新しい順に返す（管理出力用）。
func List(ctx context.Context, pool *pgxpool.Pool, limit int) ([]Rate, error) {
	if limit <= 0 || limit > 1000 {
		limit = 1000
	}
	rows, err := pool.Query(ctx, `
		SELECT currency, published_on, rate_micros, source, imported_at
		FROM ttm_rates
		ORDER BY published_on DESC, currency
		LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Rate
	for rows.Next() {
		var rate Rate
		if err := rows.Scan(&rate.Currency, &rate.PublishedOn, &rate.RateMicros,
			&rate.Source, &rate.ImportedAt); err != nil {
			return nil, err
		}
		out = append(out, rate)
	}
	return out, rows.Err()
}

// MissingEvent は TTM 未取得で記録されなかった台帳イベントの再記録候補。
// 個人情報は持たない（注文ID・種別・金額・日時だけ）。
type MissingEvent struct {
	OrderID        string
	Kind           string // payment / delivery / expiry
	UnitIndex      int    // payment は -1
	OccurredAt     time.Time
	Currency       string
	AmountMinor    int64
	StripeObjectID string
}

// ListMissingEvents は order_records / units から再構成できる未記録
// イベントを返す。返金系（refund / coupon_return / tax_adjustment）は
// Stripe オブジェクトIDと配分を台帳外から一意に再構成できないため
// 対象に含めず、漏れとして残す（取込後の新規返金は通常記録される）。
func ListMissingEvents(ctx context.Context, pool *pgxpool.Pool, limit int) ([]MissingEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	rows, err := pool.Query(ctx, `
		SELECT order_id, 'payment', -1, contracted_at, currency,
		       charged_minor, payment_id
		FROM order_records r
		WHERE r.currency <> 'JPY' AND r.payment_id IS NOT NULL
		  AND NOT EXISTS (
		    SELECT 1 FROM order_record_events e
		    WHERE e.order_id = r.order_id AND e.kind = 'payment')
		UNION ALL
		SELECT u.order_id,
		       CASE u.status WHEN 'delivered' THEN 'delivery' ELSE 'expiry' END,
		       u.unit_index, u.recognized_at, r.currency,
		       u.allocation_minor, ''
		FROM order_record_units u
		JOIN order_records r ON r.order_id = u.order_id
		WHERE r.currency <> 'JPY' AND u.recognized_at IS NOT NULL
		  AND u.status IN ('delivered', 'expired')
		  AND NOT EXISTS (
		    SELECT 1 FROM order_record_events e
		    WHERE e.order_id = u.order_id AND e.unit_index = u.unit_index
		      AND e.kind = CASE u.status WHEN 'delivered' THEN 'delivery' ELSE 'expiry' END)
		ORDER BY 4, 1, 3
		LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MissingEvent
	for rows.Next() {
		var m MissingEvent
		if err := rows.Scan(&m.OrderID, &m.Kind, &m.UnitIndex, &m.OccurredAt,
			&m.Currency, &m.AmountMinor, &m.StripeObjectID); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
