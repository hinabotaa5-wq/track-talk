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
// とし、既存動画を一斉に配信不可にしません。状態行がある動画は
// 検査OK（clean）の場合だけ配信可で、未完了・感染・未知値は
// 配信不可です（fail-closed）。署名URLは期限なしで確定済みのため、
// 期限では判定しません。
func DeliverableForScanState(status ScanStatus, recorded bool) bool {
	if !recorded {
		return true
	}
	return status == ScanClean
}
