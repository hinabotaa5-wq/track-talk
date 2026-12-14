package privacyops

import (
	"context"
	"errors"
)

// VideoScanner は動画ウイルス検査アダプタの境界です（A22）。
// 実スキャナの選定・契約は B9 で、差し替え可能な形にします。
type VideoScanner interface {
	Scan(ctx context.Context, publicID string) (ScanStatus, error)
}

// ErrScannerNotConfigured はスキャナ未契約・未設定を示します。
var ErrScannerNotConfigured = errors.New("video scanner not configured")

// UnconfiguredScanner は本番の既定スタブです。検査済み・安全
// （ScanClean）を決して返さず、未検査（ScanPending）のままにします。
type UnconfiguredScanner struct{}

func (UnconfiguredScanner) Scan(context.Context, string) (ScanStatus, error) {
	return ScanPending, ErrScannerNotConfigured
}

// DeliverableForScanState は検査状態から配信可否を返します。
// 状態行がない動画（既存動画・JPアップロード）は従来どおり配信可
// とし、既存動画を一斉に配信不可にしません。
//
// スキャナ未接続（scannerConfigured=false、Perception Point 適用保留中）
// の間は、未検査（pending）の動画も JP と同水準で配信可とします。
// 検査状態の記録自体は残すため、スキャナ接続時に pending の隔離
// （fail-closed）を有効化できます。接続後は clean の場合だけ配信可で、
// pending は配信不可に戻ります。感染（infected）と未知値は接続状態に
// かかわらず常に配信不可です。署名URLは期限なしで確定済みのため、
// 期限では判定しません。
func DeliverableForScanState(status ScanStatus, recorded, scannerConfigured bool) bool {
	if !recorded {
		return true
	}
	switch status {
	case ScanClean:
		return true
	case ScanPending:
		return !scannerConfigured
	default:
		return false
	}
}
