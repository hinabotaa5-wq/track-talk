package competitions

import "fmt"

// 外部データの取り込み件数が通常範囲を大きく外れたら、保存する前に止める（#2195）。
// 取り込み元の障害・改変で中身が大量に消えたり、別物が大量に入ったりするのを防ぐ。
// 止めたときは前回のデータを残し、ジョブを失敗させて既存の失敗 Issue で運営者に知らせる。

// AllowCountChangeEnv が "1" のときは、前回件数との比較だけを外す（運営者が内容を確認したうえでの手動実行用）。
// 絶対上限は外さない。
const AllowCountChangeEnv = "IMPORT_ALLOW_COUNT_CHANGE"

// ImportCountRule は1種類の取り込みの通常範囲。
type ImportCountRule struct {
	// Label はログ・エラーに出す取り込みの名前。
	Label string
	// MinBaseline は前回件数との比較を始める前回件数の下限。これより少ないときは小さな増減で止めない。
	MinBaseline int
	// CheckDrop は前回の半分未満への減少で止めるか（取り込みで前回の行を消すものだけ true）。
	CheckDrop bool
	// Max は今回件数の絶対上限（0 は上限なし）。
	Max int
}

// CheckImportCount は、前回件数 previous と今回取得件数 fetched が通常範囲かを判定する。
// 減少は前回の半分未満、増加は前回の3倍超を異常とする。
func CheckImportCount(rule ImportCountRule, previous, fetched int, allowChange bool) error {
	if rule.Max > 0 && fetched > rule.Max {
		return fmt.Errorf("%s の取得件数が上限を超えたため取り込みを止めました（前回 %d 件、今回 %d 件、上限 %d 件）。前回のデータを残しています", rule.Label, previous, fetched, rule.Max)
	}
	if allowChange || previous < rule.MinBaseline {
		return nil
	}
	if rule.CheckDrop && fetched*2 < previous {
		return fmt.Errorf("%s の取得件数が前回の半分未満に減ったため取り込みを止めました（前回 %d 件、今回 %d 件）。前回のデータを残しています。取得元を確認し、正しければ件数変化を許可して手動実行してください", rule.Label, previous, fetched)
	}
	if fetched > previous*3 {
		return fmt.Errorf("%s の取得件数が前回の3倍を超えたため取り込みを止めました（前回 %d 件、今回 %d 件）。前回のデータを残しています。取得元を確認し、正しければ件数変化を許可して手動実行してください", rule.Label, previous, fetched)
	}
	return nil
}
